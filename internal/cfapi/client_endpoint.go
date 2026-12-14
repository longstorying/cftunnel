//go:build !cftunnel_test_api

package cfapi

// The SDK's ambient Base URL must not divert management credentials.
func cloudAPIBase() string { return "https://api.cloudflare.com/client/v4/" }
