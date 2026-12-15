package config

import (
	"strings"
	"testing"
)

func TestParseHTTPOrigin(t *testing.T) {
	for _, tc := range []struct{ input, service, host string }{
		{"HTTPS://BACKEND.Example.test:8443/", "https://backend.example.test:8443", "backend.example.test:8443"},
		{"https://backend.example.test", "https://backend.example.test", "backend.example.test"},
		{"http://10.20.0.8:3000", "http://10.20.0.8:3000", "10.20.0.8:3000"},
		{"https://192.0.2.55", "https://192.0.2.55", "192.0.2.55"},
		{"https://[2001:0db8::8]:8443", "https://[2001:db8::8]:8443", "[2001:db8::8]:8443"},
		{"http://[fd00::8]", "http://[fd00::8]", "[fd00::8]"},
		{"http://intranet:80", "http://intranet:80", "intranet:80"},
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", ""},
		{"https://[::1]", "https://[::1]", ""},
		{"http://LOCALHOST", "http://localhost", ""},
	} {
		origin, err := ParseHTTPOrigin(tc.input)
		if err != nil || origin.Service != tc.service || origin.HostHeader != tc.host {
			t.Errorf("%s: %+v (%v)", tc.input, origin, err)
		}
		if again, err := ParseHTTPOrigin(origin.Service); err != nil || again != origin {
			t.Errorf("canonical service not stable: %+v (%v)", again, err)
		}
	}
}

func TestRejectAmbiguousHTTPOrigin(t *testing.T) {
	for _, raw := range []string{
		"", "example.test", "//example.test", "ssh://host:22", "http://", "http://:80",
		"http://user:fixture-secret@host", "http://host?token=fixture-secret", "http://host#",
		"http://host?", "http://host/x", "http://host//", "http://host/%2f", "http://host\\example.test",
		"http://host:0", "http://host:65536", "http://host:0001", "http://host:", "http://host:-1",
		" http://host", "http://host\n", "http://-name", "http://name-", "http://foo..bar",
		"http://*.test", "http://例子.test", "http://" + strings.Repeat("a", 64) + ".test",
		"http://[host]", "http://[192.0.2.8]", "http://2001:db8::8", "http://[fe80::1%25eth0]",
		"http://0.0.0.0", "http://[::]", "http://255.255.255.255", "http://224.0.0.1",
		"http://[ff02::1]", "http://[::ffff:0.0.0.0]", "http://[::ffff:255.255.255.255]",
		"http://127.1", "http://0177.0.0.1", "http://2130706433", "http://0x7f.0.0.1", "http://1.2.3.256",
	} {
		if _, err := ParseHTTPOrigin(raw); err == nil || strings.Contains(err.Error(), "fixture-secret") {
			t.Errorf("accepted invalid source or leaked credentials: %q (%v)", raw, err)
		}
	}
}

func TestRejectUnsafeRouteOrigin(t *testing.T) {
	for _, service := range []string{"https://api.example.test:8443", "https://backend.EXAMPLE.test", "https://backend.example.test/"} {
		r := RouteConfig{Hostname: "api.example.test", Service: service}
		if r.ValidateOrigin() == nil {
			t.Errorf("accepted looping or noncanonical origin in stored configuration: %s", service)
		}
	}
}
