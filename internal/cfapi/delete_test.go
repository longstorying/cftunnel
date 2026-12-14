package cfapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
)

func TestDeleteTunnelRequiresPositiveConfirmation(t *testing.T) {
	const removed = `{"success":true,"errors":[],"result":{"id":"tunnel","account_tag":"account","deleted_at":"2026-01-02T03:04:05Z"}}`
	const pending = `{"success":true,"errors":[],"result":{"id":"tunnel","deleted_at":null}}`
	for _, tc := range []struct {
		name, first, followup string
		wantOK                bool
	}{
		{"deleted", removed, "", true},
		{"prior ambiguous response", pending, removed, true},
		{"still active", pending, pending, false},
		{"unexpected tunnel", `{"success":true,"result":{"id":"other","deleted_at":"2026-01-02T03:04:05Z"}}`, pending, false},
		{"wrong account", `{"success":true,"result":{"id":"tunnel","account_tag":"different","deleted_at":"2026-01-02T03:04:05Z"}}`, pending, false},
		{"error envelope", `{"success":false,"result":{"id":"tunnel","deleted_at":"2026-01-02T03:04:05Z"}}`, pending, false},
		{"ambiguous missing", `{"success":true,"result":null}`, `{"success":false,"result":null}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/accounts/account/cfd_tunnel/tunnel" {
					t.Errorf("unexpected path %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case http.MethodDelete:
					deletes.Add(1)
					fmt.Fprint(w, tc.first)
				case http.MethodGet:
					gets.Add(1)
					fmt.Fprint(w, tc.followup)
				default:
					t.Errorf("unexpected operation %s", r.Method)
				}
			}))
			defer server.Close()
			client := &Client{accountID: "account", api: cf.NewClient(option.WithBaseURL(server.URL+"/"), option.WithAPIToken("synthetic"))}
			err := client.DeleteTunnel(t.Context(), "tunnel")
			if (err == nil) != tc.wantOK || deletes.Load() != 1 || (gets.Load() == 1) != (tc.followup != "") {
				t.Fatalf("unexpected result: %v; delete=%d get=%d", err, deletes.Load(), gets.Load())
			}
		})
	}
}
