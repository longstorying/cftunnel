package cmd

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
	"github.com/spf13/cobra"
)

func init() {
	route := &cobra.Command{Use: "route", Short: "单独启停 Cloud 路由或配置 Cloudflare Access"}
	route.AddCommand(
		newRouteAccessCmd(),
		&cobra.Command{
			Use: "start <名称>", Aliases: []string{"enable", "up"},
			Short: "启用现有路由（不会启动整个隧道）", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return changeRoute(cmd.Context(), args[0], true)
			},
		},
		&cobra.Command{
			Use: "stop <名称>", Aliases: []string{"disable", "down"},
			Short: "停用现有路由，保留 DNS 和鉴权配置", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return changeRoute(cmd.Context(), args[0], false)
			},
		},
	)
	rootCmd.AddCommand(route)
}

func routeState(enabled bool) string {
	if enabled {
		return "已启用"
	}
	return "已停用"
}

func authMode(r config.RouteConfig) string {
	if r.ValidateAccess() != nil {
		return "unconfigured"
	}
	return "access"
}

// Cloudflare 更新替换整个 ingress；读、改、推送期间避免其他 CLI 覆盖改动。
func beginCloudEdit() (*config.Config, config.AuthConfig, func(), error) {
	lock, err := daemon.AcquireRouteLock()
	if err != nil {
		return nil, config.AuthConfig{}, nil, err
	}
	cfg, credentials, err := config.LoadForCloudEdit()
	if err != nil {
		_ = lock.Close()
		return nil, config.AuthConfig{}, nil, err
	}
	return cfg, credentials, sync.OnceFunc(func() { _ = lock.Close() }), nil
}

func changeRoute(ctx context.Context, name string, enabled bool) error {
	cfg, credentials, unlock, err := beginCloudEdit()
	if err != nil {
		return err
	}
	defer unlock()
	if cfg.Tunnel.ID == "" {
		return fmt.Errorf("尚未配置 Cloud 隧道")
	}
	if err := requireCloudCredentials(credentials); err != nil {
		return err
	}
	client := cfapi.New(credentials.APIToken, credentials.AccountID)
	if err := setRouteEnabled(ctx, client, cfg, name, enabled, cfg.Save); err != nil {
		return err
	}
	fmt.Printf("Cloud 路由 %s %s，DNS 和其他路由保持不变\n", name, routeState(enabled))
	return nil
}

// 停用先写本地意图再推送。若远端响应丢失，下次任何同步都必须继续发布 404。
// 启用则先确认远端 Access 校验；失败时恢复 404，而不是把状态默认为已启用。
func setRouteEnabled(ctx context.Context, client verifiedIngressClient, cfg *config.Config, name string, enabled bool, save func() error) error {
	route := cfg.FindRoute(name)
	if route == nil {
		return fmt.Errorf("Cloud 路由 %s 不存在", name)
	}
	previous := route.Disabled
	route.Disabled = !enabled
	rules, err := ingressRules(cfg.Routes)
	if err != nil {
		route.Disabled = previous
		return err
	}
	if !enabled {
		if !previous {
			if err := save(); err != nil {
				route.Disabled = previous
				return fmt.Errorf("无法保存停用状态，未修改远端: %w", err)
			}
		}
		if err := client.PushIngressConfig(ctx, cfg.Tunnel.ID, rules); err != nil {
			return fmt.Errorf("本地已标记停用，但远端 404 未确认，路由仍可能可访问；请重试停用: %w", err)
		}
		return nil
	}

	// 即使已经启用，也只读核对当前应用和邮箱策略后再重新同步。
	// 不让其他路由的策略变化阻塞这条路由的单独启停。
	if err := client.VerifyAccess(ctx, route.Hostname, route.Access); err != nil {
		route.Disabled = previous
		return fmt.Errorf("无法确认路由 %s 当前的 Access 应用和策略，未推送入口配置: %w", name, err)
	}
	err = client.PushIngressConfig(ctx, cfg.Tunnel.ID, rules)
	if !previous {
		if err != nil {
			return fmt.Errorf("启用状态同步未确认，请重试: %w", err)
		}
		return nil
	}
	if err == nil {
		err = save()
	}
	if err == nil {
		return nil
	}
	route.Disabled = true
	rollback, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if undo := pushIngress(client, rollback, cfg); undo != nil {
		return fmt.Errorf("启用失败: %w；远端回滚也失败: %v，路由仍可能可访问，请立即重试停用", err, undo)
	}
	return fmt.Errorf("启用失败，已恢复远端 404: %w", err)
}
