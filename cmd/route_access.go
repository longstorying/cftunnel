package cmd

import (
	"context"
	"fmt"
	"slices"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

// The CLI sends the allowlist to Access. It never accepts or checks end-user
// credentials. Team name and AUD come from verified Cloudflare responses.
type accessRouteClient interface {
	verifiedIngressClient
	EnsureAccess(context.Context, string, []string) (*config.AccessConfig, error)
}

func bindAccessFlags(cmd *cobra.Command) {
	cmd.Flags().StringSlice("allow-email", nil, "Cloudflare Access 允许登录的完整邮箱；多个邮箱可重复指定（使用组织已有登录方式）")
}

func accessEmails(cmd *cobra.Command) ([]string, error) {
	emails, err := cmd.Flags().GetStringSlice("allow-email")
	if err != nil {
		return nil, err
	}
	return cfapi.NormalizeAccessEmails(emails)
}

func newRouteAccessCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "access <名称> --allow-email <邮箱>",
		Short: "为单条 Cloud 路由创建或核对 Access 应用与邮箱白名单，再同步隧道",
		Long: "使用指定邮箱创建或核对整站 Access 应用及策略，自动获取团队名与 AUD。\n" +
			"使用组织已有登录方式，不会自动启用邮件验证码；不覆盖冲突的应用或策略。\n" +
			"不会修改 DNS 或路由启停状态。若暂时无法确认同步结果，可用同一命令重试。",
		Example: "  cftunnel route access wiki --allow-email alice@example.com --allow-email bob@example.com",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			emails, err := accessEmails(cmd)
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
			if err := syncRouteAccess(cmd.Context(), client, cfg, args[0], emails, cfg.Save); err != nil {
				return err
			}
			fmt.Printf("Cloud 路由 %s 已同步 Cloudflare Access（%s）\n", args[0], routeState(!cfg.FindRoute(args[0]).Disabled))
			return nil
		},
	}
	bindAccessFlags(c)
	_ = c.MarkFlagRequired("allow-email")
	return c
}

func syncRouteAccess(ctx context.Context, client accessRouteClient, cfg *config.Config, name string, emails []string, save func() error) error {
	if cfg.Tunnel.ID == "" {
		return fmt.Errorf("请先执行 cftunnel create <隧道名称>")
	}
	idx := slices.IndexFunc(cfg.Routes, func(r config.RouteConfig) bool { return r.Name == name })
	if idx < 0 {
		return fmt.Errorf("Cloud 路由 %s 不存在", name)
	}
	route := &cfg.Routes[idx]
	if err := route.ValidateOrigin(); err != nil {
		return err
	}
	// Validate all sibling routes before issuing any Access changes.
	check := slices.Clone(cfg.Routes)
	check[idx].Disabled = true
	if _, err := ingressRules(check); err != nil {
		return err
	}
	if err := verifyActiveAccess(ctx, client, check); err != nil {
		return err
	}
	access, err := client.EnsureAccess(ctx, route.Hostname, emails)
	if err != nil {
		return fmt.Errorf("未确认 Cloudflare Access 应用和策略，未推送隧道路由: %w", err)
	}
	next := *route
	next.Access = access
	if err := next.ValidateAccess(); err != nil {
		return err
	}
	check[idx] = next
	if _, err := ingressRules(check); err != nil {
		return err
	}

	// Persist only verified Access metadata. Never roll back a persisted binding
	// merely because a remote PUT timed out: the user can safely re-sync it.
	if route.Access == nil || *route.Access != *access {
		old := route.Access
		route.Access = access
		if err := save(); err != nil {
			route.Access = old
			return fmt.Errorf("Access 应用已核对，但保存配置失败，未推送隧道路由: %w", err)
		}
	}
	if err := pushIngress(client, ctx, cfg); err != nil {
		return fmt.Errorf("远端同步未确认，请重试同一命令；当前不能据此判断线上保护状态: %w", err)
	}
	return nil
}
