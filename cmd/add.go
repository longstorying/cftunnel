package cmd

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cloudflare/cloudflare-go/v6/zones"
	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	addCmd.Flags().String("domain", "", "精确域名，如 wiki.example.com（不能是通配符或路径）")
	addCmd.Flags().String("origin", "", originHelp)
	bindAccessFlags(addCmd)
	_ = addCmd.MarkFlagRequired("domain")
	_ = addCmd.MarkFlagRequired("allow-email")
	rootCmd.AddCommand(addCmd)
}

const originHelp = "受信任的 HTTP(S) 源站，如 https://backend.example.net、http://10.0.0.8:8080 或 https://[2001:db8::8]:8443"

var addCmd = &cobra.Command{
	Use:   "add <名称> [端口] --domain <域名> --allow-email <邮箱>",
	Short: "通过 Cloudflare Access 保护 HTTP(S) 源站，再添加命名路由和 DNS",
	Long:  "使用已有 Zero Trust 组织和登录方式。先创建或核对 Access 应用和允许登录的邮箱，再配置隧道 JWT 校验及 DNS。\n端口简写为 http://127.0.0.1:<端口>，改用 --origin 可指定域名或 IP；二者不能同时使用。\n请仅使用受信任的源站，跨主机优先 HTTPS；Access 不保护其他直连入口。",
	Example: "  cftunnel add wiki 8080 --domain wiki.example.com --allow-email alice@example.com\n" +
		"  cftunnel add api --origin https://backend.example.net:8443 --domain api.example.com --allow-email alice@example.com",
	Args: func(cmd *cobra.Command, args []string) error {
		if err := cobra.RangeArgs(1, 2)(cmd, args); err != nil {
			return err
		}
		if (len(args) == 2) == cmd.Flags().Changed("origin") {
			return fmt.Errorf("请提供本地端口或 --origin 源站地址，二选一")
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		emails, err := accessEmails(cmd)
		if err != nil {
			return err
		}
		domain, _ := cmd.Flags().GetString("domain")
		var route config.RouteConfig
		if cmd.Flags().Changed("origin") {
			origin, _ := cmd.Flags().GetString("origin")
			route, err = newOriginRoute(args[0], domain, origin)
		} else {
			route, err = newCloudRoute(args[0], domain, args[1])
		}
		if err != nil {
			return err
		}
		cfg, credentials, unlock, err := beginCloudEdit()
		if err != nil {
			return err
		}
		defer unlock()
		if err := requireCloudCredentials(credentials); err != nil {
			return err
		}
		client := cfapi.New(credentials.APIToken, credentials.AccountID)
		if err := addAccessRoute(cmd.Context(), client, cfg, route, emails, cfg.Save); err != nil {
			return err
		}
		fmt.Printf("已添加 Access 路由: %s → %s (%s)；如未启动隧道，请执行 cftunnel up\n", route.Hostname, route.Service, route.Name)
		return nil
	},
}

func newCloudRoute(name, domain, port string) (config.RouteConfig, error) {
	port = strings.TrimSpace(port)
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 || port != strconv.FormatUint(p, 10) {
		return config.RouteConfig{}, fmt.Errorf("端口必须是 1-65535 的十进制整数；指定其他源站请用 --origin")
	}
	return newOriginRoute(name, domain, "http://127.0.0.1:"+port)
}

func newOriginRoute(name, domain, raw string) (config.RouteConfig, error) {
	name = strings.TrimSpace(name)
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if name == "" || strings.HasPrefix(name, "-") || strings.IndexFunc(name, unicode.IsControl) != -1 {
		return config.RouteConfig{}, fmt.Errorf("路由名称无效")
	}
	origin, err := config.ParseHTTPOrigin(raw)
	if err != nil {
		return config.RouteConfig{}, err
	}
	route := config.RouteConfig{Name: name, Hostname: domain, Service: origin.Service}
	return route, route.ValidateOrigin()
}

type addRouteClient interface {
	accessRouteClient
	AccountID() string
	ListZones(context.Context) ([]zones.Zone, error)
	FindDNSRecord(context.Context, string, string) (string, error)
	CreateCNAME(context.Context, string, string, string) (string, error)
	DeleteOwnedCNAME(context.Context, string, string, string, string) error
}

// Use the most specific zone for the selected account, not the first suffix
// returned to a token which may be able to access several accounts.
func findZoneForDomain(client addRouteClient, ctx context.Context, domain string) (*cfapi.ZoneInfo, error) {
	zoneList, err := client.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	var best *zones.Zone
	for i := range zoneList {
		z := &zoneList[i]
		if z.Account.ID != client.AccountID() || z.Name == "" || (domain != z.Name && !strings.HasSuffix(domain, "."+z.Name)) {
			continue
		}
		if best == nil || len(z.Name) > len(best.Name) {
			best = z
		}
	}
	if best == nil || best.ID == "" || best.Paused || best.Status != "active" {
		return nil, fmt.Errorf("当前账户中未找到与 %s 对应且正常启用的 Cloudflare Zone", domain)
	}
	return &cfapi.ZoneInfo{ID: best.ID, Name: best.Name}, nil
}

// Both wizard and add follow the same order. A new hostname must never
// receive DNS before its Access policy and protected ingress are confirmed.
func addAccessRoute(ctx context.Context, client addRouteClient, cfg *config.Config, route config.RouteConfig, emails []string, save func() error) error {
	if cfg.Tunnel.ID == "" {
		return fmt.Errorf("请先创建隧道: cftunnel create <名称>")
	}
	if err := route.ValidateOrigin(); err != nil {
		return err
	}
	if origin, err := config.ParseHTTPOrigin(route.Service); err == nil && origin.HostHeader != "" && strings.HasPrefix(origin.Service, "http://") {
		fmt.Println("提示：连接器到该源站使用明文 HTTP；仅限可信网络，建议改用 HTTPS。")
	}
	pending := route
	pending.Disabled = true
	if _, err := ingressRules(append(slices.Clone(cfg.Routes), pending)); err != nil {
		return err
	}
	zone, err := findZoneForDomain(client, ctx, route.Hostname)
	if err != nil {
		return err
	}
	existing, err := client.FindDNSRecord(ctx, zone.ID, route.Hostname)
	if err != nil {
		return err
	}
	if existing != "" {
		return fmt.Errorf("%s 已有 DNS 记录，已拒绝覆盖；请使用未占用的域名", route.Hostname)
	}
	if err := verifyActiveAccess(ctx, client, cfg.Routes); err != nil {
		return err
	}
	route.Access, err = client.EnsureAccess(ctx, route.Hostname, emails)
	if err != nil {
		return fmt.Errorf("未确认 Access 应用和策略，隧道路由和 DNS 未修改: %w", err)
	}
	if err := route.ValidateAccess(); err != nil {
		return err
	}
	// Validate before calling reserveProtectedHost, so rollback only runs
	// after a remote write was actually attempted.
	if _, err := ingressRules(append(slices.Clone(cfg.Routes), route)); err != nil {
		return err
	}
	if err := reserveProtectedHost(client, ctx, cfg, route); err != nil {
		return cleanupFailedAdd(ctx, client, cfg, route, false, err)
	}

	route.ZoneID = zone.ID
	route.DNSRecordID, err = client.CreateCNAME(ctx, zone.ID, route.Hostname, cfg.Tunnel.ID+".cfargotunnel.com")
	if err != nil || route.DNSRecordID == "" {
		if err == nil {
			err = fmt.Errorf("Cloudflare 未返回 DNS 记录 ID")
		}
		return cleanupFailedAdd(ctx, client, cfg, route, false, fmt.Errorf("DNS 创建未确认，请核对是否有残留记录: %w", err))
	}
	prior := cfg.Routes
	cfg.Routes = append(cfg.Routes, route)
	if err := save(); err != nil {
		cfg.Routes = prior
		return cleanupFailedAdd(ctx, client, cfg, route, true, fmt.Errorf("保存路由失败: %w", err))
	}
	return nil
}

// Only delete a record we positively know was created by this invocation.
// Never delete an Access application or policy: it can still protect traffic.
func cleanupFailedAdd(ctx context.Context, client addRouteClient, cfg *config.Config, route config.RouteConfig, created bool, cause error) error {
	undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if err := pushIngress(client, undo, cfg); err != nil {
		cause = fmt.Errorf("%w；恢复原隧道路由未确认: %v", cause, err)
	}
	if created {
		if err := client.DeleteOwnedCNAME(undo, route.ZoneID, route.DNSRecordID, route.Hostname, cfg.Tunnel.ID+".cfargotunnel.com"); err != nil {
			cause = fmt.Errorf("%w；清理新 DNS 记录未确认: %v", cause, err)
		}
	}
	return fmt.Errorf("%w；Access 应用及策略已保留", cause)
}
