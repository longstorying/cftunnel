package cmd

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
)

type ingressClient interface {
	PushIngressConfig(context.Context, string, []cfapi.IngressRule) error
}

type verifiedIngressClient interface {
	ingressClient
	VerifyAccess(context.Context, string, *config.AccessConfig) error
}

// 发布前只读核对已启用的路由。此检查不创建或修改 Access 策略，
// 也不能用于停用/回滚：Access 管理接口不可用时仍应能推送 404。
func verifyActiveAccess(ctx context.Context, client verifiedIngressClient, routes []config.RouteConfig) error {
	for _, r := range routes {
		if r.Disabled {
			continue
		}
		if err := client.VerifyAccess(ctx, r.Hostname, r.Access); err != nil {
			return fmt.Errorf("无法确认路由 %s 当前的 Access 应用和策略，未推送入口配置: %w", r.Name, err)
		}
	}
	return nil
}

func pushVerifiedStartup(ctx context.Context, client verifiedIngressClient, cfg *config.Config) error {
	rules, err := ingressRules(cfg.Routes)
	if err != nil {
		return err
	}
	if err := verifyActiveAccess(ctx, client, cfg.Routes); err != nil {
		return err
	}
	return client.PushIngressConfig(ctx, cfg.Tunnel.ID, rules)
}

// DNS 指向隧道之前，先要求 Cloudflare 确认该域名的完整 Access 校验规则。
func reserveProtectedHost(client ingressClient, ctx context.Context, cfg *config.Config, route config.RouteConfig) error {
	if route.Disabled || route.Access == nil {
		return fmt.Errorf("未配置 Access，DNS 未修改")
	}
	candidate := *cfg
	candidate.Routes = append(slices.Clone(cfg.Routes), route)
	if err := pushIngress(client, ctx, &candidate); err != nil {
		return fmt.Errorf("预先同步 Access 规则失败，DNS 未修改: %w", err)
	}
	return nil
}

func pushIngress(client ingressClient, ctx context.Context, cfg *config.Config) error {
	rules, err := ingressRules(cfg.Routes)
	if err != nil {
		return err
	}
	return client.PushIngressConfig(ctx, cfg.Tunnel.ID, rules)
}

// 不支持无 Access 的活动路由。停用时以明确的 404 取代源地址；重新启用必经完整校验。
func ingressRules(routes []config.RouteConfig) ([]cfapi.IngressRule, error) {
	seenHosts := make(map[string]bool)
	seenNames := make(map[string]bool)
	seenApps := make(map[[2]string]bool)
	seenAudiences := make(map[[2]string]bool)
	rules := make([]cfapi.IngressRule, 0, len(routes))
	for _, r := range routes {
		if r.Name == "" || strings.TrimSpace(r.Name) != r.Name || strings.ContainsFunc(r.Name, unicode.IsControl) || seenNames[r.Name] {
			return nil, fmt.Errorf("路由名称无效或重复: %q", r.Name)
		}
		if err := config.ValidateAccessHostname(r.Hostname); err != nil {
			return nil, fmt.Errorf("路由 %s: %w", r.Name, err)
		}
		if seenHosts[r.Hostname] {
			return nil, fmt.Errorf("路由域名重复: %q", r.Hostname)
		}
		seenNames[r.Name], seenHosts[r.Hostname] = true, true
		rule := cfapi.IngressRule{Hostname: r.Hostname, Service: "http_status:404"}
		if !r.Disabled {
			if err := r.ValidateAccess(); err != nil {
				return nil, fmt.Errorf("路由 %s 无法启用: %w", r.Name, err)
			}
			app := [2]string{r.Access.TeamName, r.Access.AppID}
			audience := [2]string{r.Access.TeamName, r.Access.AUD}
			if seenApps[app] || seenAudiences[audience] {
				return nil, fmt.Errorf("路由 %s 复用了其他域名的 Access 应用，请为每个域名配置独立应用", r.Name)
			}
			seenApps[app], seenAudiences[audience] = true, true
			rule.Service, rule.Access = r.Service, r.Access
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
