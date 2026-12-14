package cfapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
)

const (
	dnsHost    = "wiki.example.test"
	dnsTarget  = "tunnel-1.cfargotunnel.com"
	dnsPath    = "/zones/zone-1/dns_records"
	recordJSON = `{"id":"record-1","name":"wiki.example.test","type":"CNAME","content":"tunnel-1.cfargotunnel.com","proxied":true}`
)

func testDNSClient(t *testing.T, fn http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-only" || !strings.HasPrefix(r.URL.Path, dnsPath) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fn(w, r)
	}))
	t.Cleanup(srv.Close)
	return &Client{accountID: "account", api: cf.NewClient(option.WithBaseURL(srv.URL+"/"), option.WithAPIToken("synthetic-only"))}
}

func TestCreateAndDeleteRequireOwnedCNAME(t *testing.T) {
	for _, item := range []struct {
		name, record string
		ok           bool
	}{
		{"owned", recordJSON, true},
		{"wrong type", strings.Replace(recordJSON, "CNAME", "TXT", 1), false},
		{"wrong target", strings.Replace(recordJSON, "tunnel-1", "tunnel-2", 1), false},
		{"wrong host", strings.Replace(recordJSON, "wiki.example.test", "api.example.test", 1), false},
		{"not proxied", strings.Replace(recordJSON, "true", "false", 1), false},
		{"no id", strings.Replace(recordJSON, "record-1", "", 1), false},
		{"no result", "null", false},
	} {
		t.Run(item.name, func(t *testing.T) {
			var deletes atomic.Int32
			client := testDNSClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "POST " + dnsPath:
					var body dnsRecord
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Type != "CNAME" || body.Name != dnsHost || body.Content != dnsTarget || !body.Proxied {
						t.Errorf("invalid request body: %+v", body)
					}
					replyAccess(w, item.record)
				case "GET " + dnsPath + "/record-1":
					replyAccess(w, item.record)
				case "DELETE " + dnsPath + "/record-1":
					deletes.Add(1)
					fmt.Fprint(w, `{"result":{"id":"record-1"}}`)
				default:
					t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			id, err := client.CreateCNAME(t.Context(), "zone-1", dnsHost, dnsTarget)
			if (err == nil) != item.ok || (id == "record-1") != item.ok {
				t.Fatalf("unexpected DNS create result: %q, %v", id, err)
			}
			err = client.DeleteOwnedCNAME(t.Context(), "zone-1", "record-1", dnsHost, dnsTarget)
			if (err == nil) != item.ok || (deletes.Load() == 1) != item.ok {
				t.Fatalf("unexpected DNS delete result: %v (%d deletes)", err, deletes.Load())
			}
		})
	}
}

func TestDNSConflictingAndMissingRecords(t *testing.T) {
	for _, item := range []struct {
		name, response string
		valid, absent  bool
	}{
		{"missing", `{"success":true,"result":[]}`, true, true},
		{"occupied", `{"success":true,"result":[` + recordJSON + `]}`, true, false},
		{"incomplete", `{"success":true,"result":null}`, false, false},
		{"malformed", `{"success":true,"result":[{}]}`, false, false},
		{"contradictory", `{"success":true,"result":[],"result_info":{"total_count":1}}`, false, false},
		{"rejected", `{"success":false,"result":[]}`, false, false},
	} {
		t.Run(item.name, func(t *testing.T) {
			client := testDNSClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("must not delete on missing/unknown record: %s", r.Method)
					w.WriteHeader(400)
					return
				}
				if r.URL.Path == dnsPath+"/record-1" {
					w.WriteHeader(http.StatusNotFound)
					fmt.Fprint(w, `{"success":false}`)
					return
				}
				if r.URL.Path != dnsPath || r.URL.Query().Get("name.exact") != dnsHost {
					t.Errorf("unexpected record query %s", r.URL)
					w.WriteHeader(400)
					return
				}
				fmt.Fprint(w, item.response)
			})
			id, err := client.FindDNSRecord(t.Context(), "zone-1", dnsHost)
			if (err == nil) != item.valid || (item.valid && (id == "") != item.absent) {
				t.Fatalf("unexpected DNS lookup result: %q, %v", id, err)
			}
			err = client.DeleteOwnedCNAME(t.Context(), "zone-1", "record-1", dnsHost, dnsTarget)
			if (err == nil) != item.absent {
				t.Fatalf("unexpected delete retry result: %v", err)
			}
		})
	}
}

func TestDNSRejectsUnconfirmedOperations(t *testing.T) {
	var posts atomic.Int32
	client := testDNSClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			posts.Add(1)
			fmt.Fprintf(w, `{"success":false,"errors":[{"message":"synthetic-only"}],"result":%s}`, recordJSON)
		case http.MethodGet:
			replyAccess(w, recordJSON)
		case http.MethodDelete:
			replyAccess(w, `{"id":"unrelated"}`)
		default:
			t.Errorf("unexpected method: %s", r.Method)
			w.WriteHeader(400)
		}
	})
	id, err := client.CreateCNAME(t.Context(), "zone-1", dnsHost, dnsTarget)
	if err == nil || id != "" || posts.Load() != 1 || strings.Contains(err.Error(), "synthetic-only") {
		t.Fatalf("bad create error: %q, %v", id, err)
	}
	if err := client.DeleteOwnedCNAME(t.Context(), "zone-1", "record-1", dnsHost, dnsTarget); err == nil {
		t.Fatal("accepted unconfirmed delete")
	}
}
