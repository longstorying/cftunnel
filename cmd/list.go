package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"

	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/qingchencloud/cftunnel/internal/relay"
	"github.com/rivo/uniseg"
	"github.com/spf13/cobra"
)

func init() {
	listCmd.Flags().Bool("json", false, "以 JSON 输出本机进程和路由状态")
	rootCmd.AddCommand(listCmd)
}

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "列出路由配置和本机运行状态",
	Long: "显示本机隧道进程、路由启停配置及 Relay 规则。\n" +
		"运行中表示配置已启用且本机对应连接器进程在运行，不代表源站或公网可用。\n" +
		"未运行表示对应连接器已停止，即使鉴权未配置（unconfigured）也会显示未运行。\n" +
		"状态未知表示无法匹配本机隧道，或连接器运行但路由配置不完整。\n" +
		"已停用是本地目标状态；若同步失败，远端可能仍可访问。此命令不发起网络探测。",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		runtime, alive := daemon.CloudRuntime()
		out := buildRouteList(cfg, runtime, alive, len(cfg.Relay.Rules) > 0 && relay.Running())
		asJSON, err := cmd.Flags().GetBool("json")
		if err != nil {
			return err
		}
		return writeRouteList(cmd.OutOrStdout(), out, asJSON)
	},
}

// Only expose non-secret display fields. In particular, never serialize the
// configuration, its credentials or the Access policy fingerprint.
type routeList struct {
	Scope      string        `json:"scope"`
	TunnelName string        `json:"tunnel_name,omitempty"`
	TunnelID   string        `json:"tunnel_id,omitempty"`
	Running    bool          `json:"running"`
	PID        int           `json:"pid,omitempty"`
	State      string        `json:"state"`
	Routes     []listedRoute `json:"routes"`
	Relay      *listedRelay  `json:"relay,omitempty"`
}

type listedRelay struct {
	Running bool         `json:"running"`
	Rules   []RuleStatus `json:"rules"`
}

type listedRoute struct {
	RouteStatus
	Running bool   `json:"running"`
	State   string `json:"state"`
}

func buildRouteList(cfg *config.Config, rt daemon.CloudState, alive, relayAlive bool) routeList {
	out := buildCloudList(cfg, rt, alive)
	out.Relay = buildRelayList(cfg.Relay.Rules, relayAlive)
	return out
}

func buildRelayList(rules []config.RelayRule, running bool) *listedRelay {
	if len(rules) == 0 {
		return nil
	}
	out := &listedRelay{Running: running, Rules: make([]RuleStatus, 0, len(rules))}
	for _, r := range rules {
		out.Rules = append(out.Rules, RuleStatus{
			Name: r.Name, Proto: r.Proto, LocalPort: r.LocalPort, RemotePort: r.RemotePort, Domain: r.Domain,
		})
	}
	return out
}

func buildCloudList(cfg *config.Config, rt daemon.CloudState, alive bool) routeList {
	out := routeList{
		Scope: "local", TunnelID: cfg.Tunnel.ID, TunnelName: cfg.Tunnel.Name,
		State: "stopped", Routes: make([]listedRoute, 0, len(cfg.Routes)),
	}
	// CloudRuntime checks the managed lock and both PIDs. A different
	// tunnel's live connector is not evidence that these routes are served.
	if alive && rt.TunnelID == cfg.Tunnel.ID && cfg.Tunnel.ID != "" && rt.CloudflaredPID > 0 {
		out.Running, out.State, out.PID = true, "running", rt.CloudflaredPID
	} else if alive || cfg.Tunnel.ID == "" {
		out.State = "unknown"
	}
	for _, r := range cfg.Routes {
		mode, service := authMode(r), r.Service
		if r.ValidateOrigin() != nil {
			service = "(无效的源站配置)"
		}
		state := out.State
		switch {
		case r.Disabled:
			state = "disabled"
		case out.Running && mode != "access":
			// Missing metadata rules out claiming "running", not "stopped".
			state = "unknown"
		}
		out.Routes = append(out.Routes, listedRoute{
			RouteStatus: RouteStatus{
				Name: r.Name, Hostname: r.Hostname, Service: service,
				Auth: mode == "access", AuthMode: mode, Enabled: !r.Disabled,
			},
			Running: state == "running", State: state,
		})
	}
	return out
}

func localStateLabel(state string) string {
	switch state {
	case "running":
		return "运行中"
	case "stopped":
		return "未运行"
	case "disabled":
		return "已停用"
	default:
		return "状态未知"
	}
}

func writeRouteList(w io.Writer, out routeList, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	}
	hasCloud := out.TunnelID != "" || len(out.Routes) > 0
	if !hasCloud && out.Relay == nil {
		_, err := fmt.Fprintln(w, "暂无路由或规则")
		return err
	}
	t := bufio.NewWriter(w)
	if hasCloud {
		fmt.Fprintf(t, "Cloud 本机连接器：%s", localStateLabel(out.State))
		if out.Running {
			fmt.Fprintf(t, " (PID: %d)", out.PID)
		}
		fmt.Fprintln(t)
		if len(out.Routes) == 0 {
			fmt.Fprintln(t, "暂无 Cloud 路由")
		} else {
			rows := [][]string{{"名称", "域名", "源站", "鉴权", "本地配置", "运行状态"}}
			for _, r := range out.Routes {
				rows = append(rows, []string{r.Name, r.Hostname, r.Service,
					r.AuthMode, routeState(r.Enabled), localStateLabel(r.State)})
			}
			writeListTable(t, rows)
			fmt.Fprintln(t, "按本机配置和进程判断，非远端确认；同步失败时已停用路由仍可能可访问。")
		}
	}
	if out.Relay != nil {
		if hasCloud {
			fmt.Fprintln(t)
		}
		label := "未运行"
		if out.Relay.Running {
			label = "运行中"
		}
		fmt.Fprintf(t, "Relay 本机进程：%s\n", label)
		writeRelayTable(t, out.Relay.Rules)
	}
	return t.Flush()
}

func writeRelayTable(w *bufio.Writer, rules []RuleStatus) {
	rows := [][]string{{"名称", "协议", "本地端口", "远程端口", "域名"}}
	for _, r := range rules {
		remote, domain := "-", "-"
		if r.RemotePort > 0 {
			remote = strconv.Itoa(r.RemotePort)
		}
		if r.Domain != "" {
			domain = r.Domain
		}
		rows = append(rows, []string{r.Name, r.Proto, strconv.Itoa(r.LocalPort), remote, domain})
	}
	writeListTable(w, rows)
}

// writeListTable pads by terminal cells, not bytes or runes. rows starts with
// the header and is private to the renderer; JSON retains the original values.
func writeListTable(w *bufio.Writer, rows [][]string) {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			row[i] = terminalText(cell)
			widths[i] = max(widths[i], uniseg.StringWidth(row[i]))
		}
	}
	for _, row := range rows {
		for i, cell := range row {
			w.WriteString(cell)
			if i < len(row)-1 {
				w.WriteString(strings.Repeat(" ", widths[i]-uniseg.StringWidth(cell)+2))
			}
		}
		w.WriteByte('\n')
	}
}

func terminalText(cell string) string {
	// A control character in a name must not split a row or move the cursor.
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return '?'
		}
		return r
	}, cell)
}
