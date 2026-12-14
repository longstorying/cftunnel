package config

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// AccessConfig 只引用 Cloudflare 的应用。用户登录和授权策略都由 Access 管理。
type AccessConfig struct {
	TeamName string `yaml:"team_name"`
	AUD      string `yaml:"aud"`
	AppID    string `yaml:"app_id"`
	// 固定已确认的 Access 授权范围，不在本机保存邮箱列表或校验访客凭证。
	PolicySHA256 string `yaml:"policy_sha256"`
}

var (
	dnsLabel     = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	audTag       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	policyDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
	// 只接受规范的回环地址；不允许用户名、路径、查询、片段或解析 DNS。
	originURL = regexp.MustCompile(`^http://(127\.0\.0\.1|\[::1\]):([1-9][0-9]{0,4})$`)
)

func ValidateAccessTeam(team string) error {
	if !dnsLabel.MatchString(team) {
		return fmt.Errorf("Access 团队名应为 1-63 位小写字母、数字或中间连字符，请勿包含 .cloudflareaccess.com")
	}
	return nil
}

func (a AccessConfig) Validate() error {
	if err := ValidateAccessTeam(a.TeamName); err != nil {
		return err
	}
	if !audTag.MatchString(a.AUD) {
		return fmt.Errorf("缺少有效的 Access 应用 AUD")
	}
	if !audTag.MatchString(a.AppID) || !policyDigest.MatchString(a.PolicySHA256) {
		return fmt.Errorf("缺少有效的 Access 应用 ID 或邮箱策略指纹，请先执行 cftunnel route access 核对策略")
	}
	return nil
}

func ValidateAccessHostname(host string) error {
	if !strings.Contains(host, ".") || len(host) > 253 || net.ParseIP(host) != nil {
		return fmt.Errorf("Cloudflare Access 需要完整、精确的域名")
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return fmt.Errorf("Cloudflare Access 需要精确的小写域名，不支持通配符、端口、路径和末尾的点")
		}
	}
	return nil
}

func (r RouteConfig) ValidateOrigin() error {
	if err := ValidateAccessHostname(r.Hostname); err != nil {
		return err
	}
	m := originURL.FindStringSubmatch(r.Service)
	if m == nil {
		return fmt.Errorf("源服务仅支持 http://127.0.0.1:端口 或 http://[::1]:端口")
	}
	if _, err := strconv.ParseUint(m[2], 10, 16); err != nil {
		return fmt.Errorf("源服务端口必须为 1-65535")
	}
	return nil
}

// ValidateAccess 对手工编辑的配置执行与命令行相同的检查。
func (r RouteConfig) ValidateAccess() error {
	if err := r.ValidateOrigin(); err != nil {
		return err
	}
	if r.Access == nil {
		return fmt.Errorf("缺少 Cloudflare Access 配置；请先通过 cftunnel route access 配置访问策略")
	}
	return r.Access.Validate()
}
