package cmd

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/config"
)

type cleanupFixture struct {
	calls []string
	fail  string
	saved *config.Config
}

func (f *cleanupFixture) step(name string) error {
	f.calls = append(f.calls, name)
	if f.fail == name {
		return errors.New("synthetic failure")
	}
	return nil
}

func (f *cleanupFixture) stop(id string) error {
	if id != "test-tunnel" {
		return errors.New("wrong tunnel")
	}
	return f.step("stop")
}

func (f *cleanupFixture) DeleteOwnedCNAME(_ context.Context, zone, record, host, target string) error {
	if zone != "zone" || record != "record" || host != "wiki.example.test" || target != "test-tunnel.cfargotunnel.com" {
		return errors.New("unrelated DNS record")
	}
	return f.step("dns")
}

func (f *cleanupFixture) DeleteTunnel(_ context.Context, id string) error {
	if id != "test-tunnel" {
		return errors.New("wrong tunnel")
	}
	return f.step("tunnel")
}

func (f *cleanupFixture) save(cfg *config.Config) error {
	if err := f.step("save"); err != nil {
		return err
	}
	f.saved = cfg
	return nil
}

func removalConfig() *config.Config {
	return &config.Config{
		Version: 2,
		Auth:    config.AuthConfig{AccountID: "test-account", APIToken: "synthetic-management"},
		Tunnel:  config.TunnelConfig{ID: "test-tunnel", Token: "synthetic-connector"},
		Routes:  []config.RouteConfig{{Name: "wiki", Hostname: "wiki.example.test", ZoneID: "zone", DNSRecordID: "record"}},
		Relay:   config.RelayConfig{Server: "relay.example.test"},
	}
}

func TestRemovalPreservesStateOnUncertainty(t *testing.T) {
	steps := []string{"stop", "dns", "tunnel", "save"}
	for i, step := range steps {
		t.Run(step, func(t *testing.T) {
			cfg := removalConfig()
			f := &cleanupFixture{fail: step}
			err := removeCloudState(t.Context(), cfg, f, true, f.stop, f.save)
			if err == nil || f.saved != nil || !reflect.DeepEqual(cfg, removalConfig()) || !reflect.DeepEqual(f.calls, steps[:i+1]) {
				t.Fatalf("unexpected cleanup after %s failure: %v %v", step, err, f.calls)
			}
		})
	}
}

func TestRemovalScope(t *testing.T) {
	for _, reset := range []bool{false, true} {
		cfg := removalConfig()
		f := &cleanupFixture{}
		if err := removeCloudState(t.Context(), cfg, f, reset, f.stop, f.save); err != nil {
			t.Fatal(err)
		}
		if f.saved == nil || !reflect.DeepEqual(*f.saved, *cfg) || cfg.Tunnel.ID != "" || cfg.Tunnel.Token != "" || len(cfg.Routes) != 0 || cfg.Relay.Server != "relay.example.test" {
			t.Fatal("unexpected cleanup scope")
		}
		if (cfg.Auth == (config.AuthConfig{})) != reset {
			t.Fatal("only explicit reset may clear management settings")
		}
	}
}

func TestRemovalMissingMetadata(t *testing.T) {
	for _, missing := range []string{"tunnel", "record", "zone"} {
		cfg := removalConfig()
		switch missing {
		case "tunnel":
			cfg.Tunnel.ID = ""
		case "record":
			cfg.Routes[0].DNSRecordID = ""
		case "zone":
			cfg.Routes[0].ZoneID = ""
		}
		f := &cleanupFixture{}
		if err := removeCloudState(t.Context(), cfg, f, true, f.stop, f.save); err == nil || len(f.calls) > 0 {
			t.Fatalf("cleanup proceeded without %s metadata", missing)
		}
	}
}
