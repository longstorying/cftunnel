package cfapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
	"github.com/qingchencloud/cftunnel/internal/config"
)

var (
	accessID       = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
	emailLocalPart = regexp.MustCompile(`^[a-zA-Z0-9._%+-]{1,64}$`)
)

// NormalizeAccessEmails 只接受具体邮箱，不接受通配符、显示名称或整个域名。
func NormalizeAccessEmails(emails []string) ([]string, error) {
	if len(emails) == 0 {
		return nil, errors.New("Access 至少需要一个明确允许的邮箱")
	}
	normalized := make([]string, 0, len(emails))
	for _, raw := range emails {
		email := strings.TrimSpace(raw)
		local, domain, ok := strings.Cut(email, "@")
		addr, err := mail.ParseAddress(email)
		if !ok || len(email) > 254 || err != nil || addr.Address != email ||
			!emailLocalPart.MatchString(local) || config.ValidateAccessHostname(strings.ToLower(domain)) != nil {
			return nil, errors.New("Access 只接受完整邮箱地址，不支持通配符、显示名称或域名策略")
		}
		normalized = append(normalized, strings.ToLower(email))
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

type accessPage struct {
	Page       int `json:"page"`
	PerPage    int `json:"per_page"`
	TotalPages int `json:"total_pages"`
	TotalCount int `json:"total_count"`
}

// 使用已有 SDK 的认证和传输层。不要将含请求数据的原始错误体写进日志；
// 尤其不能在 POST 超时后自动重试，用户重新执行时会先核对已有应用。
func (c *Client) accessRequest(ctx context.Context, method, endpoint string, body, result any) (accessPage, error) {
	var response struct {
		Success bool              `json:"success"`
		Errors  []json.RawMessage `json:"errors"`
		Result  json.RawMessage   `json:"result"`
		Info    accessPage        `json:"result_info"`
	}
	err := c.api.Execute(ctx, method, "accounts/"+c.accountID+"/access/"+endpoint, body, &response,
		option.WithMaxRetries(0), option.WithRequestTimeout(20*time.Second))
	if err != nil {
		var apiErr *cf.Error
		if errors.As(err, &apiErr) {
			return accessPage{}, fmt.Errorf("Cloudflare Access API 返回 HTTP %d", apiErr.StatusCode)
		}
		if ctx.Err() != nil {
			return accessPage{}, ctx.Err()
		}
		return accessPage{}, errors.New("Cloudflare Access API 请求失败，请检查网络及 API 配置")
	}
	if !response.Success || len(response.Errors) > 0 ||
		string(response.Result) == "null" || json.Unmarshal(response.Result, result) != nil {
		return accessPage{}, errors.New("Cloudflare Access API 未返回成功且完整的结果")
	}
	return response.Info, nil
}

type accessApp struct {
	ID                string   `json:"id"`
	AUD               string   `json:"aud"`
	Type              string   `json:"type"`
	Domain            string   `json:"domain"`
	SelfHostedDomains []string `json:"self_hosted_domains"`
	Destinations      []struct {
		Type      string            `json:"type"`
		URI       string            `json:"uri"`
		Overrides []json.RawMessage `json:"overrides"`
	} `json:"destinations"`
	PreflightBypass bool `json:"options_preflight_bypass"`
}

// 检查一个应用的所有目的地。不能用一个覆盖多个域名的 AUD 来保护单条路由。
// 同一主机上的路径、通配符或另一条应用规则都需要管理员先明确处理。
func (app accessApp) coverage(host string) (overlap, exact bool) {
	domains := slices.Clone(app.SelfHostedDomains)
	if app.Domain != "" {
		domains = append(domains, app.Domain)
	}
	exact = app.Type == "self_hosted" && !app.PreflightBypass
	for _, dest := range app.Destinations {
		// public 目的地上的路径例外可绕过边缘授权；此处要求整个域名均受保护。
		if dest.Type != "public" || len(dest.Overrides) != 0 {
			exact = false
		}
		if dest.URI != "" {
			domains = append(domains, dest.URI)
		} else {
			exact = false
		}
	}
	for _, d := range domains {
		d = strings.ToLower(d)
		name, _, _ := strings.Cut(d, "/")
		name, _, _ = strings.Cut(name, ":")
		match, _ := path.Match(strings.TrimSuffix(name, "."), host)
		overlap = overlap || match
		exact = exact && d == host
	}
	return overlap, overlap && exact
}

// findAccessApp 跨页查找，包括域名只出现在次要目的地的应用；不依赖精确域名搜索。
func (c *Client) findAccessApp(ctx context.Context, host string) (accessApp, error) {
	var found accessApp
	total := 0
	for page := 1; page <= 1000; page++ {
		var apps []accessApp
		info, err := c.accessRequest(ctx, http.MethodGet, fmt.Sprintf("apps?page=%d&per_page=100", page), nil, &apps)
		if err != nil {
			return accessApp{}, fmt.Errorf("列出 Access 应用失败: %w", err)
		}
		if apps == nil || info.Page != 0 && info.Page != page {
			return accessApp{}, errors.New("无法确认 Access 应用分页")
		}
		for _, app := range apps {
			overlaps, exact := app.coverage(host)
			if !overlaps {
				continue
			}
			if !exact || found.ID != "" || !accessID.MatchString(app.ID) {
				return accessApp{}, fmt.Errorf("%s 的 Access 应用范围重叠或不安全，未覆盖现有配置", host)
			}
			found = app
		}
		total += len(apps)
		if info.TotalPages > 0 {
			if page >= info.TotalPages && (info.TotalCount == 0 || total == info.TotalCount) {
				return found, nil
			}
		} else if info.TotalCount > 0 {
			if total == info.TotalCount {
				return found, nil
			}
		} else if len(apps) < 100 && (info.PerPage == 0 || len(apps) < info.PerPage) {
			return found, nil
		}
		if len(apps) == 0 || info.TotalCount > 0 && total > info.TotalCount {
			break
		}
	}
	return accessApp{}, errors.New("无法完整核对 Access 应用列表")
}

type accessPolicy struct {
	// 应用 GET 并不总是返回这些字段；若明确指示可复用或多应用共享，拒绝接管。
	Reusable   bool                         `json:"reusable"`
	IsReusable bool                         `json:"is_reusable"`
	AppCount   int                          `json:"app_count"`
	Decision   string                       `json:"decision"`
	Include    []map[string]json.RawMessage `json:"include"`
	Exclude    []json.RawMessage            `json:"exclude"`
	Require    []json.RawMessage            `json:"require"`
}

// 只接受单个 Allow 中的逐一邮箱选择器；多条规则是 OR，不忽略额外的授权。
func (p accessPolicy) allowedEmails() ([]string, error) {
	if p.Reusable || p.IsReusable || p.AppCount > 1 || p.AppCount < 0 ||
		p.Decision != "allow" || len(p.Include) == 0 || len(p.Exclude) != 0 || len(p.Require) != 0 {
		return nil, errors.New("Access 策略并非应用专属的邮箱允许策略")
	}
	var got []string
	for _, rule := range p.Include {
		var selector map[string]string
		if len(rule) != 1 || json.Unmarshal(rule["email"], &selector) != nil || len(selector) != 1 {
			return nil, errors.New("Access 应用含不支持的选择器")
		}
		got = append(got, selector["email"])
	}
	normalized, err := NormalizeAccessEmails(got)
	if err != nil || len(got) != len(normalized) {
		return nil, errors.New("Access 应用邮箱策略无效或重复")
	}
	return normalized, nil
}

func (p accessPolicy) matches(emails []string) bool {
	actual, err := p.allowedEmails()
	return err == nil && slices.Equal(actual, emails)
}

// 邮箱列表经上述严格核验、规范化和排序后再计算摘要；此值仅用于管理面漂移检查。
func accessPolicyHash(normalized []string) string {
	digest := sha256.Sum256([]byte("cftunnel:allow-email:v1\x00" + strings.Join(normalized, "\x00")))
	return hex.EncodeToString(digest[:])
}

func newAccessApp(host string, emails []string) map[string]any {
	selectors := make([]map[string]any, 0, len(emails))
	for _, email := range emails {
		selectors = append(selectors, map[string]any{"email": map[string]string{"email": email}})
	}
	// 将应用专属的策略随应用一次创建，不建立可被其他应用引用的共享策略。
	return map[string]any{
		"name": "cftunnel: " + host, "type": "self_hosted", "domain": host,
		"destinations":     []map[string]string{{"type": "public", "uri": host}},
		"session_duration": "24h", "http_only_cookie_attribute": true,
		"policies": []map[string]any{{
			"name": "cftunnel: allowed emails", "decision": "allow", "precedence": 1, "include": selectors,
		}},
	}
}

// EnsureAccess 只创建新应用或复用完全匹配的应用，不修改组织、身份提供商或已有策略。
// 必须在发布 DNS / ingress 前调用。失败时保留已创建的保护，避免回滚导致公开访问。
func (c *Client) EnsureAccess(ctx context.Context, hostname string, emails []string) (*config.AccessConfig, error) {
	normalized, err := NormalizeAccessEmails(emails)
	if err != nil {
		return nil, err
	}
	return c.accessBinding(ctx, hostname, normalized, nil)
}

// VerifyAccess 只读核对组织、域名和已绑定的应用/授权范围；失败时不创建或改写任何资源。
func (c *Client) VerifyAccess(ctx context.Context, hostname string, expected *config.AccessConfig) error {
	if expected == nil {
		return errors.New("缺少 Cloudflare Access 绑定")
	}
	if err := expected.Validate(); err != nil {
		return err
	}
	_, err := c.accessBinding(ctx, hostname, nil, expected)
	return err
}

func (c *Client) accessBinding(ctx context.Context, hostname string, emails []string, expected *config.AccessConfig) (*config.AccessConfig, error) {
	if !accessID.MatchString(c.accountID) {
		return nil, errors.New("Cloudflare 账户 ID 无效")
	}
	if err := config.ValidateAccessHostname(hostname); err != nil {
		return nil, err
	}
	var org struct {
		AuthDomain string `json:"auth_domain"`
	}
	if _, err := c.accessRequest(ctx, http.MethodGet, "organizations", nil, &org); err != nil {
		return nil, fmt.Errorf("读取 Zero Trust 组织失败，请检查组织是否已开通及令牌的组织读取权限: %w", err)
	}
	team, ok := strings.CutSuffix(org.AuthDomain, ".cloudflareaccess.com")
	if !ok || config.ValidateAccessTeam(team) != nil {
		return nil, errors.New("Zero Trust 组织未返回有效的团队域名")
	}
	if expected != nil && expected.TeamName != team {
		return nil, errors.New("Zero Trust 组织与已绑定的团队不符")
	}
	app, err := c.findAccessApp(ctx, hostname)
	if err != nil {
		return nil, err
	}
	if expected != nil && (app.ID != expected.AppID || (app.AUD != "" && app.AUD != expected.AUD)) {
		return nil, errors.New("已绑定的 Access 应用缺失或标识不符，请重新核对")
	}
	if app.ID == "" {
		if expected != nil || len(emails) == 0 {
			return nil, errors.New("未找到经过确认的 Access 应用")
		}
		if _, err := c.accessRequest(ctx, http.MethodPost, "apps", newAccessApp(hostname, emails), &app); err != nil {
			return nil, fmt.Errorf("创建 Access 应用未确认，请检查 Access 应用及策略写权限并用相同参数重试: %w", err)
		}
		if !accessID.MatchString(app.ID) || app.AUD == "" {
			return nil, errors.New("创建 Access 应用未返回有效的 ID 和 AUD，未同步路由")
		}
	}
	var current struct {
		accessApp
		Policies []accessPolicy `json:"policies"`
	}
	if _, err := c.accessRequest(ctx, http.MethodGet, "apps/"+app.ID, nil, &current); err != nil {
		return nil, fmt.Errorf("回读 Access 应用失败，未同步路由: %w", err)
	}
	_, exact := current.coverage(hostname)
	if !exact || current.ID != app.ID || (app.AUD != "" && app.AUD != current.AUD) {
		return nil, errors.New("Access 应用域名、ID 或 AUD 未通过核验，未同步路由")
	}
	if len(current.Policies) != 1 {
		return nil, errors.New("Access 应用须恰好有一条允许邮箱的策略")
	}
	actual, err := current.Policies[0].allowedEmails()
	if err != nil {
		return nil, err
	}
	access := &config.AccessConfig{TeamName: team, AUD: current.AUD, AppID: current.ID, PolicySHA256: accessPolicyHash(actual)}
	if err := access.Validate(); err != nil {
		return nil, err
	}
	if (expected != nil && *expected != *access) || (expected == nil && !slices.Equal(actual, emails)) {
		return nil, errors.New("Access 应用或邮箱授权范围与期望不符；未覆盖已有策略，未同步路由")
	}
	return access, nil
}
