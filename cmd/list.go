package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/qingchencloud/cftunnel/internal/relay"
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
		case mode != "access":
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
	if len(cfg.Relay.Rules) > 0 {
		out.Relay = &listedRelay{Running: relayAlive}
		for _, r := range cfg.Relay.Rules {
			out.Relay.Rules = append(out.Relay.Rules, RuleStatus{
				Name: r.Name, Proto: r.Proto, LocalPort: r.LocalPort, RemotePort: r.RemotePort, Domain: r.Domain,
			})
		}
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
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	if hasCloud {
		fmt.Fprintf(t, "Cloud 本机连接器：%s", localStateLabel(out.State))
		if out.Running {
			fmt.Fprintf(t, " (PID: %d)", out.PID)
		}
		fmt.Fprintln(t)
		if len(out.Routes) == 0 {
			fmt.Fprintln(t, "暂无 Cloud 路由")
		} else {
			fmt.Fprintln(t, "名称\t域名\t源站\t鉴权\t本地配置\t运行状态")
			for _, r := range out.Routes {
				fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Hostname, r.Service,
					r.AuthMode, routeState(r.Enabled), localStateLabel(r.State))
			}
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
		fmt.Fprintln(t, "名称\t协议\t本地端口\t远程端口\t域名")
		for _, r := range out.Relay.Rules {
			remote, domain := "-", "-"
			if r.RemotePort > 0 {
				remote = fmt.Sprintf("%d", r.RemotePort)
			}
			if r.Domain != "" {
				domain = r.Domain
			}
			fmt.Fprintf(t, "%s\t%s\t%d\t%s\t%s\n", r.Name, r.Proto, r.LocalPort, remote, domain)
		}
	}
	return t.Flush()
}
