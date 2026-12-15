package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/daemon"
)

func TestCloudStatusMatchesList(t *testing.T) {
	cfg := routeFixture()
	cfg.Routes[0].Service = "https://user:secret-pass@internal.example.test"
	cfg.Routes[1].Disabled = true
	cfg.Routes[2].Access = nil
	for _, tc := range []struct {
		name, tunnelID, state string
		alive                 bool
		pid                   int
	}{
		{"same", cfg.Tunnel.ID, "running", true, 312},
		{"different", "another-tunnel", "unknown", true, 0},
		{"stopped", cfg.Tunnel.ID, "stopped", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := daemon.CloudState{TunnelID: tc.tunnelID, SupervisorPID: 311, CloudflaredPID: 312}
			cloud := cloudStatus(cfg, rt, tc.alive)
			if cloud.State != tc.state || cloud.Running != (tc.state == "running") || cloud.PID != tc.pid {
				t.Fatalf("wrong local connector status: %+v", cloud)
			}
			got := cloud.Routes
			if len(got) != 3 || got[0].Auth || got[1].Enabled || got[2].AuthMode != "unconfigured" {
				t.Fatalf("unexpected status rows: %+v", got)
			}
			for i, row := range buildRouteList(cfg, rt, tc.alive, false).Routes {
				if row.RouteStatus != got[i] {
					t.Errorf("route %d differs between list and status", i)
				}
			}
			data, err := json.Marshal(StatusOutput{Cloud: cloud})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "secret-pass") || strings.Contains(got[0].Service, "secret-pass") {
				t.Fatal("invalid origin leaked credentials")
			}
			if !strings.Contains(string(data), `"state":"`+tc.state+`"`) {
				t.Fatalf("status JSON missing state %s", tc.state)
			}
		})
	}
}
