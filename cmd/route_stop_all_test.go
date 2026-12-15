package cmd

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/config"
)

func TestStopRouteCommandArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		ok   bool
	}{
		{"single route", []string{"wiki"}, true},
		{"all routes", []string{"--all"}, true},
		{"all and a route", []string{"wiki", "--all"}, false},
		{"negated all and a route", []string{"wiki", "--all=false"}, false},
		{"no selection", nil, false},
		{"no selection explicitly", []string{"--all=false"}, false},
		{"two names", []string{"wiki", "other"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newStopRouteCommand()
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			if err := cmd.ValidateArgs(cmd.Flags().Args()); (err == nil) != tc.ok {
				t.Fatalf("unexpected argument validation result: %v", err)
			}
		})
	}
}

func TestStopAllLegacyRoutesPersistsThenRetriesOnly404(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{failAt: 1}
	for i := range cfg.Routes {
		cfg.Routes[i].Name = []string{"swagger", "doc", "idea-mcp1"}[i]
		cfg.Routes[i].Service = []string{"http://localhost:8091", "http://localhost:8092", "http://localhost:8093"}[i]
		cfg.Routes[i].Access = nil
	}
	want := *cfg
	want.Routes = slices.Clone(cfg.Routes)
	for i := range want.Routes {
		want.Routes[i].Disabled = true
	}
	saves := 0
	save := func() error {
		saves++
		if len(client.pushes) != 0 || !reflect.DeepEqual(cfg, &want) {
			t.Fatal("must save every stop intention before publishing, without other changes")
		}
		return nil
	}

	if err := setRouteEnabled(t.Context(), client, cfg, "swagger", false, save); err == nil {
		t.Fatal("single stop must not publish unprotected siblings")
	}
	if err := setAllRoutesDisabled(t.Context(), client, cfg, save); err == nil ||
		!strings.Contains(err.Error(), "远端 404 未确认") || !reflect.DeepEqual(cfg, &want) {
		t.Fatalf("failed remote stop lost the persisted stop intention or emitted no warning: %v", err)
	}
	if err := setAllRoutesDisabled(t.Context(), client, cfg, save); err != nil {
		t.Fatal(err)
	}
	if len(client.pushes) != 2 || len(client.verified) != 0 || saves != 1 {
		t.Fatal("retry must push exactly once more, without rewriting config or consulting Access API")
	}
	for _, rules := range client.pushes {
		if len(rules) != len(cfg.Routes) {
			t.Fatal("must publish an exact 404 for every route")
		}
		for i, r := range rules {
			if r.Hostname != cfg.Routes[i].Hostname || r.Service != "http_status:404" || r.Access != nil {
				t.Fatalf("bulk stop tried to route traffic to an origin: %+v", r)
			}
		}
	}
}

func TestStopAllRoutesPreservesBindings(t *testing.T) {
	cfg, client := routeFixture(), &fakeIngress{}
	cfg.Routes[1].Disabled = true
	expected := *cfg
	expected.Routes = slices.Clone(cfg.Routes)
	for i := range expected.Routes {
		expected.Routes[i].Disabled = true
	}
	if err := setAllRoutesDisabled(t.Context(), client, cfg, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, &expected) || len(client.verified) != 0 || len(client.pushes) != 1 {
		t.Fatal("must preserve all Access and DNS bindings and publish once without a policy lookup")
	}
}

func TestStopAllRoutesDoesNotPublishInvalidOrUnsavedIntentions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		change    func(*config.Config)
		wantSaves int
	}{
		{"no tunnel", func(c *config.Config) { c.Tunnel.ID = "" }, 0},
		{"no routes", func(c *config.Config) { c.Routes = nil }, 0},
		{"wildcard host", func(c *config.Config) { c.Routes[0].Hostname = "*.example.test" }, 0},
		{"duplicate host", func(c *config.Config) { c.Routes[0].Hostname = c.Routes[1].Hostname }, 0},
		{"save fails", func(c *config.Config) {}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, client := routeFixture(), &fakeIngress{}
			tc.change(cfg)
			before := *cfg
			before.Routes = slices.Clone(cfg.Routes)
			saves := 0
			err := setAllRoutesDisabled(t.Context(), client, cfg, func() error {
				saves++
				return errors.New("save failed")
			})
			if err == nil || saves != tc.wantSaves || len(client.pushes) != 0 || !reflect.DeepEqual(cfg, &before) {
				t.Fatalf("want no mutation or publication, got %v, save attempts %d", err, saves)
			}
		})
	}
}
