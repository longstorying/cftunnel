package daemon

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/qingchencloud/cftunnel/internal/config"
)

const diagnoseTimeout = 5 * time.Second

// DiagnoseResult 诊断总结果
type DiagnoseResult struct {
	Cloudflared CloudflaredCheck `json:"cloudflared"`
	API         APICheck         `json:"api"`
	Routes      []RouteDiagnose  `json:"routes"`
	Total       int              `json:"total"`
	Passed      int              `json:"passed"`
	Failed      int              `json:"failed"`
	Skipped     int              `json:"skipped,omitempty"`
}

// CloudflaredCheck cloudflared 二进制和进程检测
type CloudflaredCheck struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path,omitempty"`
	Version   string `json:"version,omitempty"`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
}

// APICheck Cloudflare API 连通性
type APICheck struct {
	Reachable bool   `json:"reachable"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Err       string `json:"err,omitempty"`
}

// RouteDiagnose 单条路由诊断
type RouteDiagnose struct {
	Name         string `json:"name"`
	Hostname     string `json:"hostname"`
	Service      string `json:"service"`
	LocalOK      bool   `json:"local_ok"`
	LocalSkipped bool   `json:"local_skipped,omitempty"`
	LocalErr     string `json:"local_err,omitempty"`
	DNSOK        bool   `json:"dns_ok"`
	DNSErr       string `json:"dns_err,omitempty"`
	HTTPOK       bool   `json:"http_ok"`
	HTTPErr      string `json:"http_err,omitempty"`
}

// Diagnose 执行 Cloud 模式链路诊断
func Diagnose(routes []RouteInput) DiagnoseResult {
	var result DiagnoseResult

	// 检测 cloudflared
	result.Cloudflared = checkCloudflared()

	// 检测 Cloudflare API
	result.API = checkAPI()

	// 并行检测路由
	result.Routes = make([]RouteDiagnose, len(routes))
	var wg sync.WaitGroup
	for i, r := range routes {
		wg.Add(1)
		go func(idx int, route RouteInput) {
			defer wg.Done()
			result.Routes[idx] = diagnoseRoute(route)
		}(i, r)
	}
	wg.Wait()

	// 统计
	result.Total = len(result.Routes)
	for _, r := range result.Routes {
		switch {
		case !r.DNSOK || !r.LocalOK && !r.LocalSkipped:
			result.Failed++
		case r.LocalSkipped:
			result.Skipped++
		default:
			result.Passed++
		}
	}
	return result
}

// RouteInput 诊断输入
type RouteInput struct {
	Name     string
	Hostname string
	Service  string
}

func checkCloudflared() CloudflaredCheck {
	var c CloudflaredCheck
	path, err := EnsureCloudflared()
	if err != nil {
		return c
	}
	c.Installed = true
	c.Path = path

	// 获取版本
	probe := exec.Command(path, "version")
	probe.Env = cloudflaredEnv(os.Environ(), "")
	out, err := probe.CombinedOutput()
	if err == nil {
		c.Version = strings.TrimSpace(string(out))
	}

	c.Running = Running()
	if c.Running {
		c.PID = PID()
	}
	return c
}

func checkAPI() APICheck {
	var a APICheck
	client := &http.Client{Timeout: diagnoseTimeout}
	start := time.Now()
	resp, err := client.Get("https://api.cloudflare.com/client/v4/user/tokens/verify")
	if err != nil {
		a.Err = "无法连接"
		return a
	}
	defer resp.Body.Close()
	a.Reachable = true
	a.LatencyMS = time.Since(start).Milliseconds()
	return a
}

func diagnoseRoute(r RouteInput) RouteDiagnose {
	d := RouteDiagnose{
		Name:     r.Name,
		Hostname: r.Hostname,
		Service:  r.Service,
	}

	// Only check literal loopback addresses. Do not turn diagnose into an
	// arbitrary remote probe, or infer service health from a local port.
	address, err := localOriginAddress(r.Service)
	switch {
	case err != nil:
		d.LocalErr = "源站地址无效"
		d.Service = "(无效的源站配置)"
	case address == "":
		d.LocalSkipped = true
	default:
		conn, err := net.DialTimeout("tcp", address, diagnoseTimeout)
		if err != nil {
			d.LocalErr = "不可达"
		} else {
			_ = conn.Close()
			d.LocalOK = true
		}
	}

	// 检测 DNS
	if r.Hostname != "" {
		_, err := net.LookupHost(r.Hostname)
		if err == nil {
			d.DNSOK = true
		} else {
			d.DNSErr = "解析失败"
		}
	}

	// 检测 HTTPS 可达性
	if r.Hostname != "" && d.DNSOK {
		client := &http.Client{Timeout: diagnoseTimeout}
		resp, err := client.Get("https://" + r.Hostname)
		if err == nil {
			resp.Body.Close()
			d.HTTPOK = true
		} else {
			d.HTTPErr = "不可达"
		}
	}

	return d
}

// localOriginAddress returns "" for a remote origin (including DNS names).
func localOriginAddress(raw string) (string, error) {
	origin, err := config.ParseHTTPOrigin(raw)
	if err != nil {
		return "", err
	}
	if ip := net.ParseIP(origin.Name); ip == nil || !ip.IsLoopback() {
		return "", nil
	}
	u, err := url.Parse(origin.Service)
	if err != nil {
		return "", err
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(origin.Name, port), nil
}
