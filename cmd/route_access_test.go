package cmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/cloudflare/cloudflare-go/v6/zones"
	"github.com/qingchencloud/cftunnel/internal/cfapi"
	"github.com/qingchencloud/cftunnel/internal/config"
	"github.com/spf13/cobra"
)

func TestAccessOnlyFlags(t *testing.T) {
	for _, path := range []string{"add", "wizard", "route access", "quick", "preset"} {
		c, _, err := rootCmd.Find(strings.Fields(path))
		if err != nil {
			t.Fatal(err)
		}
		for _, old := range []string{"auth", "bearer", "bearer-file", "access-team", "access-aud", "replace-local"} {
			if c.Flags().Lookup(old) != nil {
				t.Errorf("%s exposes unsupported --%s", path, old)
			}
		}
		if path == "quick" || path == "preset" {
			if err := startQuickRelay(c, "8080"); err == nil || !strings.Contains(err.Error(), "Access") {
				t.Errorf("%s did not reject a public Quick tunnel: %v", path, err)
			}
			continue
		}
		if (path == "add" || path == "wizard") && (c.Flags().Lookup("origin") == nil || !strings.Contains(c.Example, "--origin")) {
			t.Errorf("%s missing --origin or example", path)
		}
		if c.Flags().Lookup("allow-email") == nil {
			t.Errorf("%s missing Access allowlist", path)
		}
	}
	if initCmd.Flags().Lookup("token") != nil || initCmd.Flags().Lookup("token-file") == nil {
		t.Fatal("API token should not be passed in argv")
	}
	c := newRouteAccessCmd()
	if _, err := accessEmails(c); err == nil {
		t.Fatal("an empty allowlist was accepted")
	}
	if err := c.ParseFlags([]string{"--allow-email", "Bob@example.test", "--allow-email", "alice@example.test"}); err != nil {
		t.Fatal(err)
	}
	if emails, err := accessEmails(c); err != nil || !slices.Equal(emails, []string{"alice@example.test", "bob@example.test"}) {
		t.Fatalf("wrong allowlist %v: %v", emails, err)
	}
}

func TestAddOriginAndPortArgs(t *testing.T) {
	for _, tc := range []struct {
		args string
		ok   bool
	}{
		{"wiki 8080", true},
		{"wiki --origin https://backend.example.test", true},
		{"wiki --origin https://backend.example.test 8080", false},
		{"wiki", false},
		{"--origin http://backend", false},
		{"wiki 8080 8081", false},
	} {
		c := &cobra.Command{Use: "add"}
		c.Flags().String("origin", "", "")
		if err := c.ParseFlags(strings.Fields(tc.args)); err != nil {
			t.Fatal(err)
		}
		if err := addCmd.Args(c, c.Flags().Args()); (err == nil) != tc.ok {
			t.Errorf("add %q: %v", tc.args, err)
		}
	}
}

func TestWizardRouteInput(t *testing.T) {
	for _, tc := range []struct {
		args string
		ok   bool
	}{
		{"--domain WIKI.example.test --port 8080 --allow-email jane@example.test", true},
		{"--domain wiki.example.test --origin HTTPS://Backend.example.test:8443/ --allow-email jane@example.test", true},
		{"--domain wiki.example.test --origin https://wiki.example.test --allow-email jane@example.test", false},
		{"--domain wiki.example.test --origin https://backend --port 8080 --allow-email jane@example.test", false},
		{"--domain wiki.example.test --origin= --allow-email jane@example.test", false},
		{"--domain wiki.example.test --allow-email jane@example.test", false},
		{"--domain wiki.example.test --origin https://backend", false},
		{"--domain *.example.test --port 8080 --allow-email jane@example.test", false},
		{"--domain wiki.example.test --port 8080", false},
		{"--domain wiki.example.test --port 0 --allow-email jane@example.test", false},
		{"--domain wiki.example.test --port 8080 --allow-email *@example.test", false},
	} {
		c := &cobra.Command{Use: "wizard"}
		for _, flag := range []string{"domain", "port", "origin", "name"} {
			c.Flags().String(flag, "", "")
		}
		bindAccessFlags(c)
		if err := c.ParseFlags(strings.Fields(tc.args)); err != nil {
			t.Fatal(err)
		}
		route, allowed, err := wizardRoute(c)
		if (err == nil) != tc.ok {
			t.Fatalf("wizard accepted/rejected %q unexpectedly: %v", tc.args, err)
		}
		wantService := "http://127.0.0.1:8080"
		if c.Flags().Changed("origin") {
			wantService = "https://backend.example.test:8443"
		}
		if tc.ok && (route.Name != "wiki" || route.Hostname != "wiki.example.test" ||
			route.Service != wantService || !slices.Equal(allowed, []string{"jane@example.test"})) {
			t.Fatal("unexpected wizard route or allowlist")
		}
	}
}

func TestPrivateAPITokenInput(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "token")
	for _, s := range []string{"", "\n", "first\nsecond", strings.Repeat("x", 4097), "fixture-token\n"} {
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readAPITokenFile(file)
		if s == "fixture-token\n" {
			if err != nil || got != "fixture-token" {
				t.Fatal("private token rejected")
			}
		} else if err == nil || got != "" {
			t.Fatal("invalid token accepted")
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(file, 0644); err != nil {
			t.Fatal(err)
		}
		if _, err := readAPITokenFile(file); err == nil {
			t.Fatal("accepted readable-by-others token")
		}
		if err := os.Chmod(file, 0600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "token-link")
		if err := os.Symlink(file, link); err != nil {
			t.Fatal(err)
		}
		if _, err := readAPITokenFile(link); err == nil {
			t.Fatal("accepted symlinked token")
		}
	}
}

type fakeAddAPI struct {
	events []string
	rules  []cfapi.IngressRule
	failAt string
	aud    string
}

func (f *fakeAddAPI) AccountID() string { return "account" }

func (f *fakeAddAPI) ListZones(_ context.Context) ([]zones.Zone, error) {
	account := zones.ZoneAccount{ID: "account"}
	list := []zones.Zone{
		{ID: "parent", Account: account, Name: "example.test", Status: "active"},
		{ID: "different-account", Account: zones.ZoneAccount{ID: "wrong"}, Name: "app.ops.example.test", Status: "active"},
		{ID: "matched", Account: account, Name: "ops.example.test", Status: "active", Paused: f.failAt == "zone"},
	}
	return list, nil
}

func (f *fakeAddAPI) FindDNSRecord(_ context.Context, zoneID, _ string) (string, error) {
	if zoneID != "matched" {
		return "", errors.New("wrong account or zone")
	}
	if f.failAt == "existing" {
		return "not-ours", nil
	}
	return "", nil
}

func (f *fakeAddAPI) EnsureAccess(_ context.Context, _ string, _ []string) (*config.AccessConfig, error) {
	f.events = append(f.events, "access")
	if f.failAt == "access" {
		return nil, errors.New("policy conflict")
	}
	return accessFixture("demo", f.aud), nil
}

func (f *fakeAddAPI) VerifyAccess(_ context.Context, host string, expected *config.AccessConfig) error {
	f.events = append(f.events, "verify:"+host)
	if f.failAt == "verify" || expected == nil {
		return errors.New("policy drift")
	}
	return nil
}

func (f *fakeAddAPI) PushIngressConfig(_ context.Context, _ string, rules []cfapi.IngressRule) error {
	f.events = append(f.events, "ingress")
	f.rules = rules
	if f.failAt == "ingress" && len(rules) > 0 {
		return errors.New("missing required Access")
	}
	return nil
}

func (f *fakeAddAPI) CreateCNAME(_ context.Context, _, host, target string) (string, error) {
	f.events = append(f.events, "dns")
	if len(f.rules) != 1 || f.rules[0].Hostname != host || f.rules[0].Access == nil ||
		f.rules[0].Access.AUD != f.aud || target != "tunnel.cfargotunnel.com" {
		return "", errors.New("DNS before confirmed protected ingress")
	}
	if f.failAt == "dns" {
		return "", errors.New("conflict")
	}
	return "created", nil
}

func (f *fakeAddAPI) DeleteOwnedCNAME(_ context.Context, zone, id, host, target string) error {
	if host != "app.ops.example.test" || target != "tunnel.cfargotunnel.com" {
		return errors.New("wrong rollback target")
	}
	f.events = append(f.events, "delete:"+zone+":"+id)
	return nil
}

func TestAddAccessRouteOrdering(t *testing.T) {
	for _, tc := range []struct{ failAt, events string }{
		{"zone", ""},
		{"existing", ""},
		{"access", "access"},
		{"ingress", "access ingress ingress"},
		{"dns", "access ingress dns ingress"},
		{"save", "access ingress dns save ingress delete:matched:created"},
		{"", "access ingress dns save"},
	} {
		t.Run("fail-"+tc.failAt, func(t *testing.T) {
			f := &fakeAddAPI{failAt: tc.failAt, aud: "wiki-aud"}
			cfg := &config.Config{Tunnel: config.TunnelConfig{ID: "tunnel"}}
			r, err := newOriginRoute("wiki", "app.ops.example.test", "https://backend.example.test:8443")
			if err != nil {
				t.Fatal(err)
			}
			save := func() error {
				f.events = append(f.events, "save")
				if tc.failAt == "save" {
					return errors.New("disk full")
				}
				return nil
			}
			err = addAccessRoute(t.Context(), f, cfg, r, []string{"dev@example.test"}, save)
			if (err == nil) != (tc.failAt == "") || strings.Join(f.events, " ") != tc.events {
				t.Fatalf("unexpected events: %v, err: %v", f.events, err)
			}
			if tc.failAt != "" && len(cfg.Routes) != 0 {
				t.Fatal("failed add modified local state")
			}
			if tc.failAt == "" && (len(cfg.Routes) != 1 || cfg.Routes[0].Access.AUD != "wiki-aud" || cfg.Routes[0].DNSRecordID != "created" ||
				cfg.Routes[0].Service != r.Service || len(f.rules) != 1 || f.rules[0].Service != r.Service) {
				t.Fatal("new route missing verified binding")
			}
		})
	}
}

func TestSyncAccessAndRetry(t *testing.T) {
	f := &fakeAddAPI{aud: "wiki-aud", failAt: "ingress"}
	a := *accessFixture("demo", "sibling-aud")
	sibling := config.RouteConfig{Name: "api", Hostname: "api.example.test", Service: "http://127.0.0.1:8001", Access: &a}
	cfg := &config.Config{
		Tunnel: config.TunnelConfig{ID: "tunnel"},
		Routes: []config.RouteConfig{
			{Name: "wiki", Hostname: "wiki.example.test", Service: "http://127.0.0.1:8000", Disabled: true},
			sibling,
		},
	}
	saves := 0
	sync := func() error {
		return syncRouteAccess(t.Context(), f, cfg, "wiki", []string{"dev@example.test"}, func() error {
			saves++
			return nil
		})
	}
	if err := sync(); err == nil || !strings.Contains(err.Error(), "未确认") || cfg.Routes[0].Access.AUD != "wiki-aud" {
		t.Fatal("unconfirmed push should not discard verified binding")
	}
	f.failAt = ""
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if saves != 1 || !cfg.Routes[0].Disabled || f.rules[0].Service != "http_status:404" || f.rules[0].Access != nil ||
		!reflect.DeepEqual(cfg.Routes[1], sibling) || f.rules[1].Access.AUD != "sibling-aud" {
		t.Fatal("retry changed disabled state or unrelated route")
	}
	cfg.Routes[0].Disabled = false
	f.aud = a.AUD
	if err := sync(); err == nil || saves != 1 || cfg.Routes[0].Access.AUD != "wiki-aud" {
		t.Fatal("reused sibling AUD should not have been saved")
	}
}

func TestAddRejectsUnconfirmedActiveSiblingBeforePublishing(t *testing.T) {
	cfg := routeFixture()
	cfg.Tunnel.ID = "tunnel"
	cfg.Routes[0].Disabled = true
	f := &fakeAddAPI{failAt: "verify", aud: "new-aud"}
	r, err := newCloudRoute("new", "app.ops.example.test", "8080")
	if err != nil {
		t.Fatal(err)
	}
	err = addAccessRoute(t.Context(), f, cfg, r, []string{"dev@example.test"}, func() error {
		t.Fatal("rejected add must not save")
		return nil
	})
	if err == nil || !slices.Equal(f.events, []string{"verify:api.example.test"}) {
		t.Fatalf("unexpected add preflight: %v, %v", f.events, err)
	}
}
