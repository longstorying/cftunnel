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
		name, tunnelID, wantState, wantLabel string
		alive                                bool
		wantPID                              int
	}{
		{"matching managed process", cfg.Tunnel.ID, "running", "运行中", true, 321},
		{"tunnel stopped", "", "stopped", "未运行", false, 0},
		{"stale process record", cfg.Tunnel.ID, "stopped", "未运行", false, 0},
		{"different tunnel", "another-tunnel", "unknown", "状态未知", true, 0},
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
			if r := list.Routes[2]; !r.Enabled || r.Running || r.State != "unknown" {
				t.Fatalf("missing Access metadata must not be shown as running: %+v", r)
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
