package relay

import (
	"net"
	"testing"

	"github.com/qingchencloud/cftunnel/internal/config"
)

func TestCheckRuleLoopback(t *testing.T) {
	for _, tc := range []struct{ name, host, localIP string }{
		{"default", "127.0.0.1", ""},
		{"ipv4", "127.0.0.1", "127.0.0.1"},
		{"ipv6", "::1", "::1"},
		{"bracketed IPv6", "::1", "[::1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, err := net.Listen("tcp", net.JoinHostPort(tc.host, "0"))
			if err != nil {
				if tc.host == "::1" {
					t.Skipf("IPv6 loopback unavailable: %v", err)
				}
				t.Fatal(err)
			}
			defer local.Close()
			port := local.Addr().(*net.TCPAddr).Port
			rule := config.RelayRule{LocalIP: tc.localIP, LocalPort: port, RemotePort: port}
			got := checkRule(rule, net.JoinHostPort(tc.host, "7000"))
			if !got.LocalOK || !got.RemoteOK {
				t.Fatalf("loopback check failed: %+v", got)
			}
			for _, invalid := range []string{"malformed", ":7000", "localhost:"} {
				got = checkRule(rule, invalid)
				if !got.LocalOK || got.RemoteOK || got.RemoteErr != "中继服务器地址无效" {
					t.Fatalf("invalid relay address %q: %+v", invalid, got)
				}
			}
		})
	}
}
