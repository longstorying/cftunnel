//go:build !cftunnel_test_api

package cfapi

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudflare/cloudflare-go/v6/option"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (fn stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestProductionPinsCloudflareEndpointAndCredentials(t *testing.T) {
	t.Setenv("CLOUDFLARE_BASE_URL", "http://127.0.0.1:12345/")
	t.Setenv("CLOUDFLARE_API_TOKEN", "ambient-token")
	t.Setenv("CLOUDFLARE_API_KEY", "ambient-key")
	t.Setenv("CLOUDFLARE_EMAIL", "ambient@example.test")
	t.Setenv("CLOUDFLARE_API_USER_SERVICE_KEY", "ambient-service-key")
	api := New("chosen-fixture", "test-account")
	seen := false
	httpClient := &http.Client{Transport: stubTransport(func(req *http.Request) (*http.Response, error) {
		seen = true
		if req.URL.String() != "https://api.cloudflare.com/client/v4/example" {
			t.Errorf("production API address is %s", req.URL)
		}
		if req.Header.Get("Authorization") != "Bearer chosen-fixture" {
			t.Error("explicit API token not used")
		}
		for _, name := range []string{"X-Auth-Key", "X-Auth-Email", "X-Auth-User-Service-Key"} {
			if req.Header.Get(name) != "" {
				t.Errorf("inherited legacy credential header %s", name)
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader("{}")), Request: req}, nil
	})}
	var result map[string]any
	if err := api.API().Execute(t.Context(), http.MethodGet, "example", nil, &result, option.WithHTTPClient(httpClient)); err != nil {
		t.Fatal(err)
	}
	if !seen {
		t.Fatal("no request observed")
	}
}
