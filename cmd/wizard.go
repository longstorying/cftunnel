package cmd

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/qingchencloud/cftunnel/internal/service"
	"github.com/spf13/cobra"
)

func init() {
	wizardCmd.Flags().String("tunnel", "", "新建隧道的名称；如已有隧道将复用，不能改名")
	wizardCmd.Flags().String("domain", "", "精确域名，如 wiki.example.com")
	wizardCmd.Flags().String("port", "", "本地 127.0.0.1 上的 HTTP 端口")
	wizardCmd.Flags().String("origin", "", originHelp)
	wizardCmd.MarkFlagsMutuallyExclusive("port", "origin")
	wizardCmd.Flags().String("name", "", "路由名称（默认使用域名前缀）")
	bindAccessFlags(wizardCmd)
	rootCmd.AddCommand(wizardCmd)
}

var wizardCmd = &cobra.Command{
	Use:   "wizard",
	Short: "引导创建隧道、配置 Access 和 DNS 并启动",
	Long: "为命名域名建立 Cloudflare Access 保护。无参数时交互输入。\n" +
		"指定路由参数时，须提供 --domain、--allow-email 和 --port 或 --origin（二选一）。\n" +
		"使用组织现有登录方式，不自动启用邮件验证码；已有 DNS 或冲突策略不会被覆盖。\n" + cloudSetupHelp,
	Example: "  cftunnel wizard\n  cftunnel wizard --tunnel office --domain wiki.example.com --port 8080 --allow-email alice@example.com\n" +
		"  cftunnel wizard --tunnel office --domain api.example.com --origin https://backend.example.net:8443 --allow-email alice@example.com",
	Args: cobra.NoArgs,
	RunE: runWizard,
}

func wizardRoute(cmd *cobra.Command) (config.RouteConfig, []string, error) {
	domain, _ := cmd.Flags().GetString("domain")
	port, _ := cmd.Flags().GetString("port")
	origin, _ := cmd.Flags().GetString("origin")
	useOrigin := cmd.Flags().Changed("origin")
	name, _ := cmd.Flags().GetString("name")
	var emails []string
	var err error
	if useOrigin || cmd.Flags().Changed("domain") || cmd.Flags().Changed("port") || cmd.Flags().Changed("name") || cmd.Flags().Changed("allow-email") {
		if useOrigin == cmd.Flags().Changed("port") {
			return config.RouteConfig{}, nil, fmt.Errorf("请提供 --port 本地端口或 --origin 源站地址，二选一")
		}
		emails, err = accessEmails(cmd)
		if err != nil {
			return config.RouteConfig{}, nil, err
		}
	} else {
		var allowed string
		if err := huh.NewForm(huh.NewGroup(
			huh.NewInput().Title("精确域名").Value(&domain).Placeholder("wiki.example.com"),
			huh.NewInput().Title("本地端口或受信任的 HTTP(S) 源站").Value(&port).Placeholder("8080 或 https://backend.example.net"),
			huh.NewInput().Title("路由名称（默认使用域名前缀）").Value(&name),
			huh.NewInput().Title("Access 登录邮箱（多个邮箱用英文逗号分隔）").Value(&allowed),
		)).Run(); err != nil {
			return config.RouteConfig{}, nil, err
		}
		if strings.Contains(port, "://") {
			useOrigin, origin = true, port
		}
		emails, err = cfapi.NormalizeAccessEmails(strings.Split(allowed, ","))
		if err != nil {
			return config.RouteConfig{}, nil, err
		}
	}
	if strings.TrimSpace(name) == "" {
		name, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(domain)), ".")
	}
	if useOrigin {
		route, err := newOriginRoute(name, domain, origin)
		return route, emails, err
	}
	route, err := newCloudRoute(name, domain, port)
	return route, emails, err
}

func runWizard(cmd *cobra.Command, _ []string) error {
	// Collect and validate all publication parameters before creating a tunnel.
	route, emails, err := wizardRoute(cmd)
	if err != nil {
		return err
	}
	cfg, credentials, unlock, err := beginCloudEdit()
	if err != nil {
		return err
	}
	defer unlock()

	tunnelName, _ := cmd.Flags().GetString("tunnel")
	tunnelName = strings.TrimSpace(tunnelName)
	if cfg.Tunnel.ID != "" && tunnelName != "" && cfg.Tunnel.Name != tunnelName {
		return fmt.Errorf("已配置隧道 %s，不能改绑为 %s", cfg.Tunnel.Name, tunnelName)
	}
	if cfg.Tunnel.ID == "" && tunnelName == "" {
		if err := huh.NewInput().Title("新建隧道的名称").Value(&tunnelName).Run(); err != nil {
			return err
		}
	}
	if credentials.APIToken == "" || credentials.AccountID == "" {
		fmt.Println(cloudSetupHelp)
	}
	if err := promptCloudCredentials(cfg, &credentials); err != nil {
		return err
	}
	client := cfapi.New(credentials.APIToken, credentials.AccountID)
	if cfg.Tunnel.ID == "" {
		if err := createCloudTunnel(cmd.Context(), client, cfg, tunnelName); err != nil {
			return err
		}
	}
	if err := addAccessRoute(cmd.Context(), client, cfg, route, emails, cfg.Save); err != nil {
		return err
	}
	unlock()
	if !daemon.Running() && !service.New().Running() {
		if err := launchCloudRunner(cfg); err != nil {
			return fmt.Errorf("Access 路由已保存，但隧道启动失败；请执行 cftunnel up 重试: %w", err)
		}
	}
	fmt.Printf("Access 路由已配置: https://%s → %s；请验证登录和拒绝访问，并用 cftunnel status 检查状态。\n", route.Hostname, route.Service)
	return nil
}
