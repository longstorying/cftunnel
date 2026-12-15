package cmd

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
)

type fakeIngress struct {
	pushes   [][]cfapi.IngressRule
	failAt   int
	verified []string
	denyHost string
}

func (f *fakeIngress) VerifyAccess(_ context.Context, host string, expected *config.AccessConfig) error {
	f.verified = append(f.verified, host)
	if expected == nil || f.denyHost == host {
		return errors.New("cannot confirm current policy")
	}
	return nil
}

func accessFixture(team, aud string) *config.AccessConfig {
	return &config.AccessConfig{TeamName: team, AUD: aud, AppID: "app-" + aud, PolicySHA256: strings.Repeat("a", 64)}
}

func (f *fakeIngress) PushIngressConfig(_ context.Context, tunnel string, rules []cfapi.IngressRule) error {
	if tunnel != "test-tunnel" {
		return errors.New("wrong tunnel")
	}
	f.pushes = append(f.pushes, rules)
	if len(f.pushes) == f.failAt {
		return errors.New("sync unavailable")
	}
	return nil
}

func routeFixture() *config.Config {
	return &config.Config{
		Tunnel: config.TunnelConfig{ID: "test-tunnel"},
		Routes: []config.RouteConfig{
			{Name: "wiki", Hostname: "app.example.test", Service: "http://127.0.0.1:8000",
				Access: accessFixture("team", "wiki-aud")},
			{Name: "private", Hostname: "api.example.test", Service: "http://127.0.0.1:8001",
				ZoneID: "zone", DNSRecordID: "record", Access: accessFixture("team", "private-aud")},
			{Name: "other", Hostname: "mail.example.test", Service: "http://[::1]:8002",
				Access: accessFixture("team", "other-aud")},
		},
	}
}

func TestSingleRouteToggle(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{}
	saves := 0
	save := func() error { saves++; return nil }
	for i, enabled := range []bool{false, false, true, true} {
		if err := setRouteEnabled(t.Context(), client, cfg, "private", enabled, save); err != nil {
			t.Fatal(err)
		}
		want := routeFixture()
		want.Routes[1].Disabled = !enabled
		if !reflect.DeepEqual(cfg, want) {
			t.Fatal("the toggle modified something other than the selected route's state")
		}
		var rules []cfapi.IngressRule
		for _, r := range want.Routes {
			rule := cfapi.IngressRule{Hostname: r.Hostname, Service: r.Service, Access: r.Access}
			if r.Disabled {
				rule.Service, rule.Access = "http_status:404", nil
			}
			rules = append(rules, rule)
		}
		if !reflect.DeepEqual(client.pushes[i], rules) {
			t.Fatalf("wrong cloud ingress: %+v", client.pushes[i])
		}
	}
	if saves != 2 {
		t.Fatalf("saved %d times; expected two state changes", saves)
	}
}

func TestFailedDisableNeverRestoresEnabledState(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{failAt: 1}
	saves := 0
	save := func() error { saves++; return nil }
	err := setRouteEnabled(t.Context(), client, cfg, "private", false, save)
	if err == nil || !strings.Contains(err.Error(), "未确认") || !cfg.Routes[1].Disabled || saves != 1 {
		t.Fatalf("failed stop lost the desired state: %v", err)
	}
	if err := setRouteEnabled(t.Context(), client, cfg, "private", false, save); err != nil {
		t.Fatal(err)
	}
	if len(client.pushes) != 2 || saves != 1 {
		t.Fatal("repeating stop must retry the 404 and not rewrite local state")
	}
	for _, rules := range client.pushes {
		if rules[1].Service != "http_status:404" || rules[1].Access != nil {
			t.Fatal("failed stop must never reactivate the route")
		}
	}
}

func TestToggleErrors(t *testing.T) {
	for _, tt := range []struct {
		name, target          string
		enable                bool
		failAt, pushes, saves int
		message               string
	}{
		{"unknown", "missing", false, 0, 0, 0, "不存在"},
		{"stop persistence", "private", false, 0, 0, 1, "未修改远端"},
		{"start remote", "private", true, 1, 2, 0, "已恢复远端 404"},
		{"start persistence", "private", true, 0, 2, 1, "已恢复远端 404"},
		{"start rollback", "private", true, 2, 2, 1, "远端回滚也失败"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, client := routeFixture(), &fakeIngress{failAt: tt.failAt}
			cfg.Routes[1].Disabled = tt.enable
			saves := 0
			err := setRouteEnabled(t.Context(), client, cfg, tt.target, tt.enable, func() error {
				saves++
				return errors.New("save failed")
			})
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Fatalf("unexpected error: %v", err)
			}
			want := routeFixture()
			want.Routes[1].Disabled = tt.enable
			if !reflect.DeepEqual(cfg, want) || len(client.pushes) != tt.pushes || saves != tt.saves {
				t.Fatal("unexpected mutation after error")
			}
			if tt.pushes == 2 && client.pushes[1][1].Service != "http_status:404" {
				t.Fatal("rollback must restore the disabled 404")
			}
		})
	}
}

func TestDisabledRouteWithoutAccessCannotBeEnabled(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{}
	cfg.Routes[1].Access, cfg.Routes[1].Disabled = nil, true
	rules, err := ingressRules(cfg.Routes)
	if err != nil || rules[1].Service != "http_status:404" || rules[1].Access != nil {
		t.Fatalf("disabled route must never be exposed: %v", err)
	}
	if err := setRouteEnabled(t.Context(), client, cfg, "private", true, func() error { t.Fatal("unexpected save"); return nil }); err == nil ||
		!cfg.Routes[1].Disabled || len(client.pushes) != 0 {
		t.Fatal("must reject enabling without Access")
	}
}

func TestInvalidIngressNotPublished(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*config.RouteConfig)
	}{
		{"duplicate name", func(r *config.RouteConfig) { r.Name = "other" }},
		{"duplicate host", func(r *config.RouteConfig) { r.Hostname = "app.example.test" }},
		{"invalid team", func(r *config.RouteConfig) { r.Access.TeamName = "team.cloudflareaccess.com" }},
		{"invalid app", func(r *config.RouteConfig) { r.Access.AUD = "" }},
		{"shared audience", func(r *config.RouteConfig) { r.Access.AUD = "wiki-aud" }},
		{"shared app ID", func(r *config.RouteConfig) { r.Access.AppID = "app-wiki-aud" }},
		{"policy absent", func(r *config.RouteConfig) { r.Access.PolicySHA256 = "" }},
		{"auth absent", func(r *config.RouteConfig) { r.Access = nil }},
		{"wildcard", func(r *config.RouteConfig) { r.Hostname = "*.example.test" }},
		{"unsupported protocol", func(r *config.RouteConfig) { r.Service = "tcp://10.0.0.1:1234" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, client := routeFixture(), &fakeIngress{}
			tc.change(&cfg.Routes[1])
			if err := pushIngress(client, t.Context(), cfg); err == nil || len(client.pushes) != 0 {
				t.Fatalf("invalid config wasn't refused: %v", err)
			}
		})
	}
}

func TestReserveProtectedHostBeforeDNS(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{}
	pending := cfg.Routes[1]
	cfg.Routes = cfg.Routes[:1]
	if err := reserveProtectedHost(client, t.Context(), cfg, pending); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Routes) != 1 || len(client.pushes) != 1 || !reflect.DeepEqual(client.pushes[0][1].Access, pending.Access) {
		t.Fatal("protected host must have verified ingress before DNS changes")
	}
	client.failAt = 2
	if err := reserveProtectedHost(client, t.Context(), cfg, pending); err == nil {
		t.Fatal("ingress error should prevent the subsequent DNS edit")
	}
	pending.Access = nil
	if err := reserveProtectedHost(client, t.Context(), cfg, pending); err == nil || len(client.pushes) != 2 {
		t.Fatal("must not reserve an unprotected host")
	}
}

func TestAccessPreflightOnEnableAndStartup(t *testing.T) {
	cfg := routeFixture()
	private := &cfg.Routes[1]
	private.Disabled = true
	client := &fakeIngress{denyHost: private.Hostname}
	neverSave := func() error { t.Fatal("unexpected save"); return nil }

	// Startup checks only active routes, and a policy mismatch never publishes a PUT.
	if err := pushVerifiedStartup(t.Context(), client, cfg); err != nil {
		t.Fatal(err)
	}
	want := []string{cfg.Routes[0].Hostname, cfg.Routes[2].Hostname}
	if !reflect.DeepEqual(client.verified, want) || len(client.pushes) != 1 {
		t.Fatalf("startup verified %v and pushed %d times", client.verified, len(client.pushes))
	}
	client.verified = nil
	if err := setRouteEnabled(t.Context(), client, cfg, private.Name, true, neverSave); err == nil || !private.Disabled {
		t.Fatal("an unconfirmed Access application must not be enabled")
	}
	if !reflect.DeepEqual(client.verified, []string{private.Hostname}) || len(client.pushes) != 1 {
		t.Fatal("enabling a single route should only verify that route, without writing on failure")
	}

	private.Disabled = false
	if err := pushVerifiedStartup(t.Context(), client, cfg); err == nil || len(client.pushes) != 1 {
		t.Fatal("startup published despite unconfirmed Access application")
	}
	client.verified = nil
	if err := setRouteEnabled(t.Context(), client, cfg, private.Name, false, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(client.verified) != 0 || len(client.pushes) != 2 || client.pushes[1][1].Service != "http_status:404" {
		t.Fatal("stop should not depend on the Access policy API")
	}
}
