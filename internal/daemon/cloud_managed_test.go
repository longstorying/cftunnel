package daemon

import (
	"slices"
	"testing"
)

func TestCloudflaredEnv(t *testing.T) {
	env := cloudflaredEnv([]string{
		"HOME=/home/user", "PATH=/bin", "TUNNEL_TOKEN=untrusted", "TUNNEL_TOKEN_FILE=other",
		"Cloudflare_API_TOKEN=secret", "CF_API_KEY=secret", "CFTUNNEL_RELAY_TOKEN=secret",
		"CLOUDFLARE_BASE_URL=alternative", "CFTUNNEL_API_TOKEN=secret",
	}, "connector")
	if !slices.Equal(env, []string{"HOME=/home/user", "PATH=/bin", "TUNNEL_TOKEN=connector"}) {
		t.Fatal("unexpected cloudflared credentials/arguments")
	}
}
