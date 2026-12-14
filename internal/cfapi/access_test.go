package cfapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	cf "github.com/cloudflare/cloudflare-go/v6"
	"github.com/cloudflare/cloudflare-go/v6/option"
	"github.com/qingchencloud/cftunnel/internal/config"
)

const (
	accessHost    = "api.example.test"
	accessEmail   = "dev@example.test"
	accessOrg     = `{"auth_domain":"my-team.cloudflareaccess.com"}`
	accessAppJSON = `{"id":"app-1","aud":"aud-1","type":"self_hosted","domain":"api.example.test","destinations":[{"type":"public","uri":"api.example.test"}],"policies":[{"decision":"allow","include":[{"email":{"email":"dev@example.test"}}]}]}`
)

func newAccessTestClient(t *testing.T, handle func(http.ResponseWriter, *http.Request, string)) *Client {
	t.Helper()
	const prefix = "/accounts/account/access/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" || !strings.HasPrefix(r.URL.Path, prefix) {
			t.Errorf("unexpected authorization or path: %q", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		handle(w, r, r.Method+" "+strings.TrimPrefix(r.URL.Path, prefix))
	}))
	t.Cleanup(srv.Close)
	return &Client{accountID: "account", api: cf.NewClient(option.WithBaseURL(srv.URL+"/"), option.WithAPIToken("fake-token"))}
}

func replyAccess(w http.ResponseWriter, result string) {
	fmt.Fprintf(w, `{"success":true,"result":%s}`, result)
}

func TestNormalizeAccessEmails(t *testing.T) {
	got, err := NormalizeAccessEmails([]string{"  Zoe+1@Example.Test ", "A@example.test", "a@example.test"})
	if err != nil || !slices.Equal(got, []string{"a@example.test", "zoe+1@example.test"}) {
		t.Fatalf("normalized: %v, %v", got, err)
	}
	for _, input := range [][]string{nil, {""}, {"*@example.test"}, {"dev@example.*"}, {"Test <dev@example.test>"}, {"dev@example.test,hello@example.test"}, {"dev@test"}, {"dev@other.test", ""}, {"a..b@example.test"}, {"a@127.0.0.1"}, {"a\r\nBcc:evil@example.test"}} {
		if _, err := NormalizeAccessEmails(input); err == nil {
			t.Errorf("accepted %#v", input)
		}
	}
}

func TestEnsureAccessCreateAndRetry(t *testing.T) {
	var requests atomic.Int32
	c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
		n := requests.Add(1)
		want := []string{"GET organizations", "GET apps", "POST apps", "GET apps/app-1", "GET organizations", "GET apps", "GET apps/app-1"}
		if int(n) > len(want) || key != want[n-1] {
			t.Errorf("unexpected request %d: %s", n, key)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch key {
		case "GET organizations":
			replyAccess(w, accessOrg)
		case "GET apps":
			if r.URL.Query().Get("page") != "1" || r.URL.Query().Get("per_page") != "100" {
				t.Errorf("bad page query: %s", r.URL.RawQuery)
			}
			if n == 2 {
				replyAccess(w, "[]")
			} else {
				replyAccess(w, "["+accessAppJSON+"]")
			}
		case "POST apps":
			var got struct {
				accessApp
				Name     string `json:"name"`
				Policies []struct {
					accessPolicy
					Name       string `json:"name"`
					Precedence int    `json:"precedence"`
				} `json:"policies"`
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("invalid JSON: %v", err)
			}
			if _, ok := got.coverage(accessHost); !ok || len(got.Destinations) != 1 || got.Domain != accessHost || got.Name == "" ||
				len(got.Policies) != 1 || got.Policies[0].Name == "" || got.Policies[0].Precedence != 1 || !got.Policies[0].matches([]string{accessEmail}) {
				t.Errorf("unexpected app + policy: %+v", got)
			}
			replyAccess(w, `{"id":"app-1","aud":"aud-1"}`)
		case "GET apps/app-1":
			replyAccess(w, accessAppJSON)
		}
	})
	for range 2 {
		got, err := c.EnsureAccess(t.Context(), accessHost, []string{accessEmail, "Dev@example.test"})
		if err != nil || got.TeamName != "my-team" || got.AUD != "aud-1" || got.AppID != "app-1" || got.PolicySHA256 != accessPolicyHash([]string{accessEmail}) {
			t.Fatalf("got %+v, err: %v", got, err)
		}
	}
	if requests.Load() != 7 {
		t.Fatalf("unexpected request count %d", requests.Load())
	}
}

func TestEnsureAccessRejectsOverlapOnLaterPage(t *testing.T) {
	for _, app := range []string{
		`{"id":"app-2","type":"self_hosted","domain":"*.example.test"}`,
		`{"id":"app-2","type":"self_hosted","domain":"api.example.test/admin"}`,
		`{"id":"app-2","type":"self_hosted","destinations":[{"type":"public","uri":"api.example.test","overrides":[{"behavior":"public","path_pattern":"/public/*"}]}]}`,
		`{"id":"app-2","type":"self_hosted","domain":"other.example.test","self_hosted_domains":["api.example.test"]}`,
		`{"id":"app-2","type":"self_hosted","destinations":[{"type":"public","uri":"api.example.test"}]}`,
	} {
		t.Run(app, func(t *testing.T) {
			var pages atomic.Int32
			c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
				switch key {
				case "GET organizations":
					replyAccess(w, accessOrg)
				case "GET apps":
					page := pages.Add(1)
					if page > 2 || fmt.Sprint(page) != r.URL.Query().Get("page") {
						t.Errorf("unexpected page %s", r.URL.RawQuery)
						w.WriteHeader(400)
						return
					}
					item := accessAppJSON
					if page == 2 {
						item = app
					}
					fmt.Fprintf(w, `{"success":true,"result_info":{"page":%d,"per_page":1,"total_pages":2,"total_count":2},"result":[%s]}`, page, item)
				default:
					t.Errorf("must not create, update or reuse overlapping app: %s", key)
					w.WriteHeader(400)
				}
			})
			if _, err := c.EnsureAccess(t.Context(), accessHost, []string{accessEmail}); err == nil || pages.Load() != 2 {
				t.Errorf("overlap not detected on second page: %v", err)
			}
		})
	}
}

func TestEnsureAccessRejectsUnsafeReadback(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{`"id":"app-1"`, `"id":"other"`},
		{`"aud":"aud-1"`, `"aud":"other"`},
		{`"type":"self_hosted"`, `"type":"saas"`},
		{`"domain":"api.example.test"`, `"domain":"api.example.test/path"`},
		{`"uri":"api.example.test"`, `"uri":"another.example.test"`},
		{`"uri":"api.example.test"`, `"uri":"api.example.test","overrides":[{"behavior":"public","path_pattern":"/public/*"}]`},
		{`"policies":`, `"options_preflight_bypass":true,"policies":`},
		{`"policies":`, `"missing":`},
		{`"policies":[`, `"policies":[{"decision":"bypass"},`},
		{`"allow"`, `"bypass"`},
		{`"include":`, `"require":[{"everyone":{}}],"include":`},
		{`"include":[`, `"include":[{"everyone":{}},`},
		{`"include":[{`, `"include":[{"everyone":{},`},
		{accessEmail, "other@example.test"},
	} {
		t.Run(tc.to, func(t *testing.T) {
			c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
				switch key {
				case "GET organizations":
					replyAccess(w, accessOrg)
				case "GET apps":
					replyAccess(w, "["+accessAppJSON+"]")
				case "GET apps/app-1":
					replyAccess(w, strings.Replace(accessAppJSON, tc.from, tc.to, 1))
				default:
					t.Errorf("must not mutate existing app: %s", key)
					w.WriteHeader(400)
				}
			})
			if _, err := c.EnsureAccess(t.Context(), accessHost, []string{accessEmail}); err == nil {
				t.Error("unsafe readback accepted")
			}
		})
	}
}

func TestEnsureAccessFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		key, body string
		status    int
	}{
		{"GET organizations", `{"success":true,"result":{"auth_domain":"x.cloudflareaccess.com.attacker.test"}}`, 200},
		{"GET organizations", `{"success":false,"errors":[{"message":"fake-token"}]}`, 403},
		{"GET apps", `{"success":false,"result":[]}`, 200},
		{"GET apps", `{"success":true,"result":null}`, 200},
		{"GET apps", `{"success":true,"result_info":{"page":1,"total_pages":2},"result":[]}`, 200},
		{"POST apps", `{"success":false,"errors":[{"message":"fake-token"}]}`, 503},
		{"POST apps", `{"success":true,"result":{"id":"app-1"}}`, 200},
		{"POST apps", `{"success":true,"result":{"id":"../apps","aud":"aud-1"}}`, 200},
	} {
		t.Run(tc.key+tc.body, func(t *testing.T) {
			var attempts atomic.Int32
			c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
				if key == tc.key {
					attempts.Add(1)
					w.WriteHeader(tc.status)
					fmt.Fprint(w, tc.body)
					return
				}
				if attempts.Load() > 0 {
					t.Errorf("request after failure: %s", key)
					w.WriteHeader(400)
					return
				}
				switch key {
				case "GET organizations":
					replyAccess(w, accessOrg)
				case "GET apps":
					replyAccess(w, "[]")
				default:
					t.Errorf("unexpected request: %s", key)
					w.WriteHeader(400)
				}
			})
			_, err := c.EnsureAccess(t.Context(), accessHost, []string{accessEmail})
			if err == nil || strings.Contains(err.Error(), "fake-token") || attempts.Load() != 1 {
				t.Fatalf("expected a single failure without echoing server body: %v, calls %d", err, attempts.Load())
			}
		})
	}
}

func TestEnsureAccessValidatesBeforeCallingCloudflare(t *testing.T) {
	c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
		t.Errorf("unexpected API request: %s", key)
		w.WriteHeader(400)
	})
	if _, err := c.EnsureAccess(t.Context(), "*.example.test", []string{accessEmail}); err == nil {
		t.Error("accepted wildcard")
	}
	if _, err := c.EnsureAccess(t.Context(), accessHost, nil); err == nil {
		t.Error("accepted no email")
	}
}

func TestVerifyAccessPinsAndReadsOnly(t *testing.T) {
	for _, tc := range []struct {
		name     string
		org      string
		apps     string
		response string
		wantOK   bool
	}{
		{"match", accessOrg, "[" + accessAppJSON + "]", accessAppJSON, true},
		{"app missing", accessOrg, "[]", "", false},
		{"app replaced", accessOrg, "[" + strings.Replace(accessAppJSON, "app-1", "app-2", 1) + "]", "", false},
		{"org changed", strings.Replace(accessOrg, "my-team", "another", 1), "[" + accessAppJSON + "]", "", false},
		{"aud changed", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, "aud-1", "aud-2", 1), false},
		{"email changed", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, accessEmail, "new@example.test", 1), false},
		{"extra email", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, `"include":[`, `"include":[{"email":{"email":"other@example.test"}},`, 1), false},
		{"bypass", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, `"allow"`, `"bypass"`, 1), false},
		{"shared", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, `"decision":`, `"reusable":true,"decision":`, 1), false},
		{"multiple apps", accessOrg, "[" + accessAppJSON + "]", strings.Replace(accessAppJSON, `"decision":`, `"app_count":2,"decision":`, 1), false},
		{"other hostname", accessOrg, "[" + accessAppJSON + "]", strings.ReplaceAll(accessAppJSON, accessHost, "other.example.test"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newAccessTestClient(t, func(w http.ResponseWriter, r *http.Request, key string) {
				switch key {
				case "GET organizations":
					replyAccess(w, tc.org)
				case "GET apps":
					replyAccess(w, tc.apps)
				case "GET apps/app-1":
					replyAccess(w, tc.response)
				default:
					t.Errorf("unexpected verification request: %s", key)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			expected := &config.AccessConfig{TeamName: "my-team", AppID: "app-1", AUD: "aud-1", PolicySHA256: accessPolicyHash([]string{accessEmail})}
			before := *expected
			if err := c.VerifyAccess(t.Context(), accessHost, expected); (err == nil) != tc.wantOK {
				t.Fatalf("unexpected verification result: %v", err)
			}
			if *expected != before {
				t.Fatal("verification changed the expected binding")
			}
		})
	}
}

func TestAccessPolicyCanonicalDigest(t *testing.T) {
	a, err := NormalizeAccessEmails([]string{"ALICE@example.test", "bob@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NormalizeAccessEmails([]string{"bob@example.test", "alice@example.test", "Bob@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if accessPolicyHash(a) != accessPolicyHash(b) || accessPolicyHash(a) == accessPolicyHash(a[:1]) {
		t.Fatal("unexpected canonical policy digest")
	}
}

func TestVerifyInvalidBindingNeverContactsAPI(t *testing.T) {
	c := &Client{}
	for _, bad := range []*config.AccessConfig{nil, {TeamName: "my-team", AUD: "aud-1"}} {
		if err := c.VerifyAccess(t.Context(), accessHost, bad); err == nil {
			t.Fatal("incomplete binding accepted")
		}
	}
}
