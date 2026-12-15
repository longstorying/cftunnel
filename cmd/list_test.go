package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/qingchencloud/cftunnel/internal/daemon"
)

func TestListLocalRuntime(t *testing.T) {
	cfg := routeFixture()
	cfg.Routes[1].Disabled = true
	cfg.Routes[2].Access = nil
	for _, tc := range []struct {
		name, tunnelID, wantState, wantLabel, wantNoAccess string
		alive                                              bool
		wantPID                                            int
	}{
		{"matching managed process", cfg.Tunnel.ID, "running", "运行中", "unknown", true, 321},
		{"tunnel stopped", "", "stopped", "未运行", "stopped", false, 0},
		{"stale process record", cfg.Tunnel.ID, "stopped", "未运行", "stopped", false, 0},
		{"different tunnel", "another-tunnel", "unknown", "状态未知", "unknown", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := daemon.CloudState{TunnelID: tc.tunnelID, SupervisorPID: 320, CloudflaredPID: 321}
			list := buildRouteList(cfg, rt, tc.alive, false)
			if list.PID != tc.wantPID || list.State != tc.wantState || list.Running != (tc.wantState == "running") {
				t.Fatalf("unexpected local connector: %+v", list)
			}
			if len(list.Routes) != 3 || !list.Routes[0].Enabled || list.Routes[0].Running != list.Running || list.Routes[0].State != tc.wantState {
				t.Fatalf("unexpected active route: %+v", list.Routes)
			}
			if r := list.Routes[1]; r.Enabled || r.Running || r.State != "disabled" {
				t.Fatalf("disabled route reported as on: %+v", r)
			}
			if r := list.Routes[2]; !r.Enabled || r.Running || r.State != tc.wantNoAccess {
				t.Fatalf("missing Access metadata: want state %q, got %+v", tc.wantNoAccess, r)
			}
			var buf bytes.Buffer
			if err := writeRouteList(&buf, list, false); err != nil {
				t.Fatal(err)
			}
			for _, value := range []string{"本地配置", "运行状态", "已启用", "已停用", tc.wantLabel, "非远端确认"} {
				if !strings.Contains(buf.String(), value) {
					t.Fatalf("missing %q: %s", value, &buf)
				}
			}
			if strings.Contains(buf.String(), "PID: 321") != list.Running {
				t.Fatalf("only show PID of matching live connector: %s", &buf)
			}
		})
	}
}

func TestListJSONAndCredentialIsolation(t *testing.T) {
	cfg := routeFixture()
	cfg.Auth.APIToken = "private-api-token"
	cfg.Tunnel.Token = "connector-token"
	cfg.Routes[1].Disabled = true
	cfg.Routes[2].Service = "https://name:secret-pass@example.test"
	cfg.Relay = config.RelayConfig{
		Token: "relay-secret",
		Rules: []config.RelayRule{{Name: "media", Proto: "tcp", LocalPort: 9000, RemotePort: 9500}},
	}
	list := buildRouteList(cfg, daemon.CloudState{}, false, true)
	for _, asJSON := range []bool{false, true} {
		var buf bytes.Buffer
		if err := writeRouteList(&buf, list, asJSON); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{cfg.Auth.APIToken, cfg.Tunnel.Token, cfg.Relay.Token, cfg.Routes[0].Access.AUD, cfg.Routes[0].Access.PolicySHA256, "secret-pass"} {
			if strings.Contains(buf.String(), secret) {
				t.Fatal("private configuration leaked")
			}
		}
		if !strings.Contains(buf.String(), "media") || !strings.Contains(buf.String(), "9500") {
			t.Fatalf("missing Relay rule: %s", &buf)
		}
		if asJSON {
			var got routeList
			if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Scope != "local" || got.Running || len(got.Routes) != 3 || got.Routes[0].Name != "wiki" || !got.Routes[0].Enabled || got.Routes[0].Running || got.Routes[1].State != "disabled" || got.Relay == nil || !got.Relay.Running {
				t.Fatalf("unexpected JSON: %s", &buf)
			}
		}
	}
}

func TestListWithoutRoutes(t *testing.T) {
	cfg := &config.Config{}
	var buf bytes.Buffer
	list := buildRouteList(cfg, daemon.CloudState{}, false, false)
	if err := writeRouteList(&buf, list, true); err != nil || !strings.Contains(buf.String(), `"routes": []`) {
		t.Fatalf("expected empty route array: %v, %s", err, &buf)
	}
	cfg.Tunnel.ID = "tunnel"
	list = buildRouteList(cfg, daemon.CloudState{TunnelID: "tunnel", SupervisorPID: 1, CloudflaredPID: 2}, true, false)
	buf.Reset()
	if err := writeRouteList(&buf, list, false); err != nil || !strings.Contains(buf.String(), "运行中") || !strings.Contains(buf.String(), "暂无 Cloud 路由") {
		t.Fatalf("expected process state even without routes: %v, %s", err, &buf)
	}
}

func TestListLegacyStopped(t *testing.T) {
	cfg := &config.Config{
		Tunnel: config.TunnelConfig{ID: "legacy"},
		Routes: []config.RouteConfig{
			{Name: "swagger", Hostname: "swagger.example.com", Service: "http://localhost:8091"},
			{Name: "doc", Hostname: "doc.example.com", Service: "http://localhost:8092"},
			{Name: "idea-mcp1", Hostname: "ideamcp1.example.com", Service: "http://localhost:8093"},
		},
	}
	list := buildRouteList(cfg, daemon.CloudState{}, false, false)
	var buf bytes.Buffer
	if err := writeRouteList(&buf, list, false); err != nil {
		t.Fatal(err)
	}
	// Each column starts at the same terminal cell, not the same rune index.
	const want = "Cloud 本机连接器：未运行\n" +
		"名称       域名                  源站                   鉴权          本地配置  运行状态\n" +
		"swagger    swagger.example.com   http://localhost:8091  unconfigured  已启用    未运行\n" +
		"doc        doc.example.com       http://localhost:8092  unconfigured  已启用    未运行\n" +
		"idea-mcp1  ideamcp1.example.com  http://localhost:8093  unconfigured  已启用    未运行\n"
	if !strings.HasPrefix(buf.String(), want) {
		t.Fatalf("unexpected table:\n%s\nwant prefix:\n%s", &buf, want)
	}
	buf.Reset()
	if err := writeRouteList(&buf, list, true); err != nil {
		t.Fatal(err)
	}
	var got routeList
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "stopped" || got.Running || len(got.Routes) != 3 {
		t.Fatalf("unexpected JSON: %s", &buf)
	}
	for _, r := range got.Routes {
		if !r.Enabled || r.Auth || r.AuthMode != "unconfigured" || r.State != "stopped" || r.Running {
			t.Fatalf("stopped legacy route: %+v", r)
		}
	}
}

func TestListRelayCellWidths(t *testing.T) {
	out := routeList{Relay: &listedRelay{Rules: []RuleStatus{
		{Name: "文档A", Proto: "http", LocalPort: 8080, Domain: "docs.example.com"},
		{Name: "e\u0301", Proto: "tcp", LocalPort: 80, RemotePort: 9000},
		{Name: "👩‍💻", Proto: "udp", LocalPort: 9001, RemotePort: 9002},
		{Name: "a\tb\nc", Proto: "tcp", LocalPort: 42, RemotePort: 4242},
	}}}
	var buf bytes.Buffer
	if err := writeRouteList(&buf, out, false); err != nil {
		t.Fatal(err)
	}
	const want = "Relay 本机进程：未运行\n" +
		"名称   协议  本地端口  远程端口  域名\n" +
		"文档A  http  8080      -         docs.example.com\n" +
		"e\u0301      tcp   80        9000      -\n" +
		"👩‍💻     udp   9001      9002      -\n" +
		"a?b?c  tcp   42        4242      -\n"
	if buf.String() != want {
		t.Fatalf("unexpected Relay table:\n%s\nwant:\n%s", &buf, want)
	}
}

func TestTerminalText(t *testing.T) {
	if got := terminalText("文档 A\x1b[2J\n\r\t\u202e\u2028\u2029"); got != "文档 A?[2J??????" {
		t.Fatalf("unsafe terminal rendering: %q", got)
	}
}
