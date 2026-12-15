package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAccessValidation(t *testing.T) {
	r := RouteConfig{Hostname: "api.example.test", Access: &AccessConfig{TeamName: "team-1", AUD: strings.Repeat("0a", 32), AppID: "app-1", PolicySHA256: strings.Repeat("1a", 32)}}
	for _, svc := range []string{"http://127.0.0.1:1", "http://[::1]:65535", "http://localhost:123", "https://127.0.0.1:80", "http://127.0.0.1", "https://backend.example.test", "http://10.0.0.1:8080", "https://[2001:db8::1]:8443"} {
		r.Service = svc
		if err := r.ValidateAccess(); err != nil {
			t.Errorf("%s: %v", svc, err)
		}
	}
	for _, svc := range []string{
		"http://127.0.0.1:0", "http://127.0.0.1:65536", "http://127.0.0.1:0123",
		"http://api.example.test:123", "http://[::]:123", "http://0.0.0.0:123",
		"http://127.0.0.1:8000/query", "http://127.0.0.1:8000?x", "http://127.0.0.1:8000#fragment",
		"http://u@127.0.0.1:80", "http_status:200",
	} {
		r.Service = svc
		if err := r.ValidateAccess(); err == nil {
			t.Errorf("accepted unsafe service %s", svc)
		}
	}
	for _, host := range []string{"localhost", "127.0.0.1", "::1", "api.Example.test", "*.example.test",
		"api.example.test.", "api.example.test/path", "api.example.test:80", ".example.test", strings.Repeat("x", 64) + ".test"} {
		if err := ValidateAccessHostname(host); err == nil {
			t.Errorf("accepted invalid hostname %s", host)
		}
	}
	for _, a := range []AccessConfig{
		{TeamName: "team", AUD: ""}, {TeamName: "team", AUD: "two,auds"},
		{TeamName: "team", AUD: strings.Repeat("a", 65)}, {TeamName: "team.foo", AUD: "a"},
		{TeamName: "", AUD: "a"}, {TeamName: "-team", AUD: "a"},
	} {
		a.AppID, a.PolicySHA256 = "app-1", strings.Repeat("a", 64)
		if err := a.Validate(); err == nil {
			t.Errorf("unexpectedly valid: %+v", a)
		}
	}
}

func TestAccessRequiresVerifiedBinding(t *testing.T) {
	for _, tc := range []struct{ id, digest string }{
		{"", strings.Repeat("a", 64)}, {"../app", strings.Repeat("a", 64)}, {"app-1", ""},
		{"app-1", strings.Repeat("a", 63)}, {"app-1", strings.Repeat("g", 64)},
	} {
		a := AccessConfig{TeamName: "team", AUD: "aud-1", AppID: tc.id, PolicySHA256: tc.digest}
		if a.Validate() == nil {
			t.Fatalf("unverified binding accepted: %+v", a)
		}
	}
}

func useTestConfig(t *testing.T) {
	t.Helper()
	old := Dir()
	dirPath = t.TempDir()
	t.Cleanup(func() { dirPath = old })
}

func TestConfigRejectsOldAuthAndUnknownFields(t *testing.T) {
	useTestConfig(t)
	for _, raw := range []string{
		"routes:\n- name: old\n  auth:\n    password: fixture-secret\n",
		"routes:\n- name: old\n  auth:\n    bearer_sha256: fixture-secret\n",
		"routes:\n- name: x\n  access:\n    audience_typo: fixture-secret\n",
		"version: fixture-secret\n", "version: 2\n---\nroutes: []\n",
	} {
		if err := os.WriteFile(Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatalf("unsafe decode result: %v", err)
		}
	}
}

func TestConfigOnlyPersistsExplicitEdits(t *testing.T) {
	useTestConfig(t)
	t.Setenv("CFTUNNEL_API_TOKEN", "cloud-environment-only")
	t.Setenv("CFTUNNEL_ACCOUNT_ID", "account-environment-only")
	t.Setenv("CFTUNNEL_RELAY_TOKEN", "relay-environment-only")
	t.Setenv("CFTUNNEL_RELAY_SERVER", "server-environment-only")
	initial := &Config{Auth: AuthConfig{APIToken: "disk-token", AccountID: "disk-id"}}
	if err := initial.Save(); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Relay.Server = "explicit-server"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(Path())
	if err != nil || strings.Contains(string(data), "environment-only") {
		t.Fatal("unexpected temporary credentials persisted")
	}
	if !strings.Contains(string(data), "disk-token") || !strings.Contains(string(data), "explicit-server") {
		t.Fatal("explicit edits lost")
	}
	if cfg.Auth.APIToken != "cloud-environment-only" {
		t.Fatal("save mutated in-memory credentials")
	}
}

func TestPrivateConfigFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses ACLs, not POSIX modes")
	}
	useTestConfig(t)
	if err := defaultConfig().Save(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(Path()); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("configuration must be created mode 0600")
	}
	if err := os.Chmod(Path(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("must refuse permissive configuration")
	}
	original := filepath.Join(Dir(), "original")
	if err := os.Rename(Path(), original); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("must refuse symlinked config")
	}
}
