//go:build cftunnel_test_api

package cfapi

import (
	"net"
	"net/url"
	"os"
	"strconv"
)

// Enables synthetic CLI tests only. Release builds use client_endpoint.go.
func cloudAPIBase() string {
	const disabled = "http://127.0.0.1:1/"
	u, err := url.Parse(os.Getenv("CLOUDFLARE_BASE_URL"))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Path != "/" ||
		u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return disabled
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host != "127.0.0.1" {
		return disabled
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return disabled
	}
	return u.String()
}
