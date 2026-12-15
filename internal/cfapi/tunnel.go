package cfapi

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"time"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
	"github.com/cloudflare/cloudflare-go/v6/shared"
	"github.com/cloudflare/cloudflare-go/v6/zero_trust"
	"github.com/qingchencloud/cftunnel/internal/config"
)

// CreateTunnel 创建 Cloudflare Tunnel
func (c *Client) CreateTunnel(ctx context.Context, name string) (*shared.CloudflareTunnel, error) {
	tunnel, err := c.api.ZeroTrust.Tunnels.Cloudflared.New(ctx, zero_trust.TunnelCloudflaredNewParams{
		AccountID: cf.F(c.accountID),
		Name:      cf.F(name),
		ConfigSrc: cf.F(zero_trust.TunnelCloudflaredNewParamsConfigSrcCloudflare),
	})
	if err != nil {
		return nil, fmt.Errorf("创建隧道失败: %w", err)
	}
	return tunnel, nil
}

// DeleteTunnel 删除隧道
func (c *Client) DeleteTunnel(ctx context.Context, tunnelID string) error {
	if !ingressID.MatchString(c.accountID) || !ingressID.MatchString(tunnelID) {
		return fmt.Errorf("账户或隧道 ID 无效")
	}
	path := "accounts/" + c.accountID + "/cfd_tunnel/" + tunnelID
	// Never retry a destructive request automatically. If its result is
	// ambiguous, only an explicit matching tombstone can confirm deletion.
	for _, method := range []string{http.MethodDelete, http.MethodGet} {
		var response zero_trust.TunnelCloudflaredDeleteResponseEnvelope
		err := c.api.Execute(ctx, method, path, nil, &response,
			option.WithMaxRetries(0), option.WithRequestTimeout(20*time.Second))
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tunnel := response.Result
		if err == nil && bool(response.Success) && len(response.Errors) == 0 &&
			tunnel.ID == tunnelID && (tunnel.AccountTag == "" || tunnel.AccountTag == c.accountID) && !tunnel.DeletedAt.IsZero() {
			return nil
		}
	}
	return fmt.Errorf("Cloudflare 未确认删除隧道 %s，请检查账户权限及是否仍有连接器在线", tunnelID)
}

// ListTunnels 列出所有隧道
func (c *Client) ListTunnels(ctx context.Context) ([]shared.CloudflareTunnel, error) {
	pager := c.api.ZeroTrust.Tunnels.Cloudflared.ListAutoPaging(ctx, zero_trust.TunnelCloudflaredListParams{
		AccountID: cf.F(c.accountID),
	})
	var result []shared.CloudflareTunnel
	for pager.Next() {
		result = append(result, pager.Current())
	}
	if err := pager.Err(); err != nil {
		return nil, fmt.Errorf("列出隧道失败: %w", err)
	}
	return result, nil
}

var ingressID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// PushIngressConfig 推送 ingress 配置到 Cloudflare 远端
func (c *Client) PushIngressConfig(ctx context.Context, tunnelID string, routes []IngressRule) error {
	// 添加 catch-all 规则
	ingress := make([]zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfigIngress, 0, len(routes)+1)
	for _, r := range routes {
		if err := config.ValidateAccessHostname(r.Hostname); err != nil {
			return err
		}
		// API 层再把关：除精确域名的 404，任何入口都必须指向经校验的 HTTP(S) 源站并要求 Access。
		if r.Service == "http_status:404" {
			if r.Access != nil {
				return fmt.Errorf("停用规则不应包含源服务配置")
			}
		} else if err := (config.RouteConfig{Hostname: r.Hostname, Service: r.Service, Access: r.Access}).ValidateAccess(); err != nil {
			return err
		}
		rule := zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfigIngress{
			Hostname: cf.F(r.Hostname),
			Service:  cf.F(r.Service),
		}
		if a := r.Access; a != nil {
			// 仅设置当前规则。Access 的授权策略在边缘执行，cloudflared 强制验证 JWT。
			origin, err := config.ParseHTTPOrigin(r.Service)
			if err != nil {
				return err
			}
			params := zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfigIngressOriginRequest{
				Access: cf.F(zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfigIngressOriginRequestAccess{
					Required: cf.F(true),
					TeamName: cf.F(a.TeamName),
					AUDTag:   cf.F([]string{a.AUD}),
				}),
			}
			// Remote virtual hosts expect their own authority; cloudflared
			// derives HTTPS certificate verification from the service URL.
			if origin.HostHeader != "" {
				params.HTTPHostHeader = cf.F(origin.HostHeader)
			}
			rule.OriginRequest = cf.F(params)
		}
		ingress = append(ingress, rule)
	}
	ingress = append(ingress, zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfigIngress{
		Service: cf.F("http_status:404"),
	})

	// SDK 的快捷 Update 方法只返回 result，不能区分附带旧配置的失败响应。
	// 直接通过同一个 SDK 请求完整响应，只有明确 success 才继续。
	if !ingressID.MatchString(c.accountID) || !ingressID.MatchString(tunnelID) {
		return fmt.Errorf("账户或隧道 ID 无效")
	}
	var response zero_trust.TunnelCloudflaredConfigurationUpdateResponseEnvelope
	params := zero_trust.TunnelCloudflaredConfigurationUpdateParams{
		AccountID: cf.F(c.accountID),
		Config: cf.F(zero_trust.TunnelCloudflaredConfigurationUpdateParamsConfig{
			Ingress: cf.F(ingress),
		}),
	}
	path := "accounts/" + c.accountID + "/cfd_tunnel/" + tunnelID + "/configurations"
	err := c.api.Execute(ctx, http.MethodPut, path, params, &response, option.WithRequestTimeout(20*time.Second))
	if err != nil {
		return fmt.Errorf("推送 ingress 配置失败: %w", err)
	}
	// 单独停用路由也不能只凭 HTTP 成功就报告已生效。验证所有规则、顺序、尾部兜底，
	// 确保服务或域名没有被替换，且没有额外的公开入口。
	if !response.Success || len(response.Errors) != 0 {
		return fmt.Errorf("Cloudflare 未返回成功的入口配置确认")
	}
	result := response.Result
	global := result.Config.OriginRequest
	if global.NoTLSVerify || global.MatchSnItoHost || global.OriginServerName != "" || global.CAPool != "" || global.HTTPHostHeader != "" {
		return fmt.Errorf("Cloudflare 返回了非预期的全局 Host 或 TLS 设置，未确认源站配置")
	}
	if len(result.Config.Ingress) != len(routes)+1 {
		return fmt.Errorf("Cloudflare 返回的入口规则数不符，请重试并核对远端配置")
	}
	all := result.Config.Ingress
	if last := all[len(routes)]; last.Hostname != "" || last.Path != "" || last.Service != "http_status:404" {
		return fmt.Errorf("Cloudflare 未确认末尾的 404 兜底规则")
	}
	for i, route := range routes {
		rule := all[i]
		if rule.Hostname != route.Hostname || rule.Service != route.Service || rule.Path != "" {
			return fmt.Errorf("Cloudflare 未确认 %s 的目标规则，请重试并核对远端配置", route.Hostname)
		}
		if a := route.Access; a != nil {
			opts := rule.OriginRequest
			// Reject a changed Host or any weakening/override of the normal
			// service hostname and TLS trust store, including global settings.
			if opts.HTTPHostHeader != ingress[i].OriginRequest.Value.HTTPHostHeader.Value ||
				opts.NoTLSVerify || opts.MatchSnItoHost || opts.OriginServerName != "" || opts.CAPool != "" {
				return fmt.Errorf("Cloudflare 未确认 %s 的源站 Host 或 TLS 设置", route.Hostname)
			}
			got := opts.Access
			if !got.Required || got.TeamName != a.TeamName || len(got.AUDTag) != 1 || got.AUDTag[0] != a.AUD {
				return fmt.Errorf("Cloudflare 返回的 %s 规则与所需 Access 配置不符，请核对远端配置", route.Hostname)
			}
		}
	}
	return nil
}

// IngressRule ingress 路由规则
type IngressRule struct {
	Hostname string
	Service  string
	Access   *config.AccessConfig
}

// GetTunnelToken 获取隧道运行 Token
func (c *Client) GetTunnelToken(ctx context.Context, tunnelID string) (string, error) {
	token, err := c.api.ZeroTrust.Tunnels.Cloudflared.Token.Get(ctx, tunnelID, zero_trust.TunnelCloudflaredTokenGetParams{
		AccountID: cf.F(c.accountID),
	})
	if err != nil {
		return "", fmt.Errorf("获取隧道 Token 失败: %w", err)
	}
	return *token, nil
}
