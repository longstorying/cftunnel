package cfapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
	"github.com/qingchencloud/cftunnel/internal/config"
)

func TestAccessIngressWireFormatAndConfirmation(t *testing.T) {
	const payload = `{"config":{"ingress":[
		{"hostname":"api.example.test","service":"http://127.0.0.1:8001",
		 "originRequest":{"access":{"required":true,"teamName":"my-team","audTag":["test-aud"]}}},
		{"hostname":"remote.example.test","service":"https://backend.example.test:8443",
		 "originRequest":{"httpHostHeader":"backend.example.test:8443","access":{"required":true,"teamName":"my-team","audTag":["remote-aud"]}}},
		{"hostname":"off.example.test","service":"http_status:404"},
		{"service":"http_status:404"}
	]}}`
	var want any
	if err := json.Unmarshal([]byte(payload), &want); err != nil {
		t.Fatal(err)
	}
	routes := []IngressRule{
		{Hostname: "api.example.test", Service: "http://127.0.0.1:8001",
			Access: &config.AccessConfig{TeamName: "my-team", AUD: "test-aud", AppID: "verified-test-app", PolicySHA256: strings.Repeat("a", 64)}},
		{Hostname: "remote.example.test", Service: "https://backend.example.test:8443",
			Access: &config.AccessConfig{TeamName: "my-team", AUD: "remote-aud", AppID: "remote-test-app", PolicySHA256: strings.Repeat("b", 64)}},
		{Hostname: "off.example.test", Service: "http_status:404"},
	}
	for _, tc := range []struct {
		name   string
		result string
		ok     bool
	}{
		{"confirmed", payload, true},
		{"reported failure", payload, false},
		{"no rules", "{}", false},
		{"wrong stop", strings.Replace(payload, "http_status:404", "http://127.0.0.1:8002", 1), false},
		{"wrong fallback", strings.ReplaceAll(payload, "http_status:404", "http_status:200"), false},
		{"extra rule", strings.Replace(payload, `"ingress":[`, `"ingress":[{"service":"http_status:404"},`, 1), false},
		{"not required", strings.Replace(payload, `"required":true`, `"required":false`, 1), false},
		{"wrong team", strings.Replace(payload, "my-team", "other-team", 1), false},
		{"extra audience", strings.Replace(payload, `"test-aud"`, `"test-aud","other"`, 1), false},
		{"wrong audience", strings.Replace(payload, "test-aud", "other", 1), false},
		{"path only", strings.Replace(payload, `"originRequest"`, `"path":"/api","originRequest"`, 1), false},
		{"wrong host", strings.Replace(payload, "api.example.test", "other.example.test", 1), false},
		{"wrong remote service", strings.Replace(payload, "https://backend.example.test:8443", "http://backend.example.test:8443", 1), false},
		{"wrong remote Host port", strings.Replace(payload, `"httpHostHeader":"backend.example.test:8443"`, `"httpHostHeader":"backend.example.test"`, 1), false},
		{"missing remote Host", strings.Replace(payload, `"httpHostHeader":"backend.example.test:8443",`, "", 1), false},
		{"remote TLS disabled", strings.Replace(payload, `"httpHostHeader"`, `"noTLSVerify":true,"httpHostHeader"`, 1), false},
		{"remote TLS name changed", strings.Replace(payload, `"httpHostHeader"`, `"originServerName":"unrelated.test","httpHostHeader"`, 1), false},
		{"global TLS disabled", strings.Replace(payload, `"ingress":`, `"originRequest":{"noTLSVerify":true},"ingress":`, 1), false},
		{"global Host", strings.Replace(payload, `"ingress":`, `"originRequest":{"httpHostHeader":"other.example.test"},"ingress":`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "PUT" || r.URL.Path != "/accounts/account/cfd_tunnel/tunnel/configurations" {
					t.Errorf("unexpected endpoint: %s %s", r.Method, r.URL.Path)
				}
				var got any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("unexpected request body: %#v (%v)", got, err)
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"success":%t,"result":%s}`, tc.name != "reported failure", tc.result)
			}))
			defer srv.Close()
			client := &Client{
				api:       cf.NewClient(option.WithBaseURL(srv.URL+"/"), option.WithAPIToken("test")),
				accountID: "account",
			}
			err := client.PushIngressConfig(t.Context(), "tunnel", routes)
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected sync result: %v", err)
			}
		})
	}
}

func TestRejectUnprotectedIngressBeforeAPICall(t *testing.T) {
	// No SDK configured: bad input must be rejected locally.
	client := &Client{}
	for _, r := range []IngressRule{
		{Hostname: "open.example.test", Service: "http://127.0.0.1:8000"},
		{Hostname: "open.example.test", Service: "https://backend.example.test:8443"},
		{Hostname: "api.example.test", Service: "http://0.0.0.0:8000", Access: &config.AccessConfig{TeamName: "team", AUD: "aud", AppID: "verified-test-app", PolicySHA256: strings.Repeat("a", 64)}},
		{Hostname: "*.example.test", Service: "http_status:404"},
		{Hostname: "api.example.test", Service: "http_status:200"},
	} {
		if err := client.PushIngressConfig(t.Context(), "tunnel", []IngressRule{r}); err == nil {
			t.Fatal("unexpected success")
		}
	}
}
