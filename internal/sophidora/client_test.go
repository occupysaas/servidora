package sophidora

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestConfigValidate(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name string
		in   Config
		want string
	}{
		{"empty", Config{}, ""},
		{"https", Config{URL: "https://wiki.example.com/", Token: "sophidora_abc"}, "https://wiki.example.com"},
		{"localhost http", Config{URL: "http://127.0.0.1:8081", Token: "sophidora_abc", Email: "bot@example.com", DefaultSpace: "KB"}, "http://127.0.0.1:8081"},
		{"ipv6 loopback", Config{URL: "http://[::1]:8081", Token: "sophidora_abc"}, "http://[::1]:8081"},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.in.Validate()
			if err != nil {
				t.Fatalf("Validate(%+v) = %v", tc.in, err)
			}
			if got.URL != tc.want {
				t.Errorf("URL = %q, want %q", got.URL, tc.want)
			}
		})
	}

	invalid := []struct {
		name string
		in   Config
		want string
	}{
		{"token without url", Config{Token: "secret-tok"}, "SERVIDORA_SOPHIDORA_URL"},
		{"space without url", Config{DefaultSpace: "KB"}, "SERVIDORA_SOPHIDORA_URL"},
		{"url without token", Config{URL: "https://wiki.example.com"}, "SERVIDORA_SOPHIDORA_TOKEN"},
		{"plain http remote", Config{URL: "http://wiki.example.com", Token: "secret-tok"}, "https"},
		{"url with path", Config{URL: "https://wiki.example.com/wiki", Token: "secret-tok"}, "without a path"},
		{"url with userinfo", Config{URL: "https://u:p@wiki.example.com", Token: "secret-tok"}, "SERVIDORA_SOPHIDORA_URL"},
		{"url with query", Config{URL: "https://wiki.example.com?a=1", Token: "secret-tok"}, "SERVIDORA_SOPHIDORA_URL"},
		{"bad email", Config{URL: "https://wiki.example.com", Token: "secret-tok", Email: "not-an-email"}, "SERVIDORA_SOPHIDORA_EMAIL"},
		{"token newline", Config{URL: "https://wiki.example.com", Token: "secret\ntok"}, "SERVIDORA_SOPHIDORA_TOKEN"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := tc.in.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want error containing %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "secret-tok") {
				t.Fatalf("error leaked secret: %v", err)
			}
		})
	}
}

func TestCheckDialAddrSSRFGuards(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ip            string
		allowLoopback bool
		wantErr       bool
	}{
		{"169.254.169.254", false, true},
		{"169.254.169.254", true, true},
		{"fe80::1", true, true},
		{"0.0.0.0", true, true},
		{"::", false, true},
		{"224.0.0.1", true, true},
		{"127.0.0.1", false, true},
		{"::1", false, true},
		{"127.0.0.1", true, false},
		{"::1", true, false},
		{"10.0.0.5", false, false},
		{"198.51.100.10", false, false},
	}
	for _, tc := range cases {
		ip := netip.MustParseAddr(tc.ip)
		err := checkDialAddr(ip, tc.allowLoopback)
		if (err != nil) != tc.wantErr {
			t.Errorf("checkDialAddr(%s, allowLoopback=%v) err = %v, wantErr=%v", tc.ip, tc.allowLoopback, err, tc.wantErr)
		}
	}
}

func TestHTTPClientOperationsAndFallback(t *testing.T) {
	t.Parallel()
	var gotAuth string
	var gotCreate sophidoraCreatePage
	searchReturns404 := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/sophidora/1/search":
			if searchReturns404 {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"type":       "page",
						"id":         "42",
						"pageId":     "42",
						"title":      "VPN troubleshooting guide",
						"spaceId":    "1",
						"spaceName":  "IT Knowledge",
						"excerpt":    []map[string]any{{"text": "Restart ", "match": false}, {"text": "VPN", "match": true}},
						"modifiedAt": "2026-12-29T01:00:00Z",
					},
					{
						"type":   "attachment",
						"id":     "99",
						"pageId": "42",
						"title":  "vpn.log",
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/pages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": "10", "title": "Printer setup", "spaceId": "1", "_links": map[string]any{"webui": "/pages/10"}},
					{"id": "11", "title": "Corporate VPN reconnect steps", "spaceId": "1", "_links": map[string]any{"webui": "/pages/11"}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/pages/42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "42",
				"title":   "VPN troubleshooting guide",
				"spaceId": "1",
				"_links":  map[string]any{"webui": "/pages/42", "base": "https://evil.example.net"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/pages/redirect":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case r.Method == http.MethodGet && r.URL.Path == "/wiki/api/v2/spaces":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": "1", "key": "IT", "name": "IT Knowledge"},
					{"id": "2", "key": "OPS", "name": "Operations"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/wiki/api/v2/pages":
			if err := json.NewDecoder(r.Body).Decode(&gotCreate); err != nil {
				t.Errorf("decode create body: %v", err)
			}
			w.WriteHeader(http.StatusOK) // Sophidora returns 200 on create
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "77",
				"title":   gotCreate.Title,
				"spaceId": gotCreate.SpaceID,
				"_links":  map[string]any{"webui": "/pages/77"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client, err := NewClient(Config{URL: srv.URL, Token: "sophidora_secret123"})
	if err != nil {
		t.Fatal(err)
	}

	// Native search returns only page items and builds excerpt + safe URL.
	found, err := client.SearchPages(t.Context(), "VPN drops", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer sophidora_secret123" {
		t.Errorf("Authorization = %q, want Bearer token", gotAuth)
	}
	if len(found) != 1 || found[0].PageID != "42" || found[0].Excerpt != "Restart VPN" || found[0].URL != srv.URL+"/pages/42" {
		t.Fatalf("unexpected search results: %+v", found)
	}

	// Fallback to /wiki/api/v2/pages when /api/sophidora/1/search returns 404.
	searchReturns404 = true
	fallback, err := client.SearchPages(t.Context(), "VPN reconnect", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(fallback) != 1 || fallback[0].PageID != "11" {
		t.Fatalf("unexpected fallback suggestions: %+v", fallback)
	}

	// GetPage anchors _links.webui to configured baseURL, ignoring untrusted _links.base.
	page, err := client.GetPage(t.Context(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if page.URL != srv.URL+"/pages/42" {
		t.Errorf("page.URL = %q, want %q", page.URL, srv.URL+"/pages/42")
	}

	// Redirects are refused and never followed.
	if _, err := client.GetPage(t.Context(), "redirect"); err == nil {
		t.Fatal("expected error on redirect")
	}

	// Path traversal in pageID is rejected before making a request.
	if _, err := client.GetPage(t.Context(), "../spaces"); err == nil {
		t.Fatal("expected error for path traversal pageID")
	}

	// ListSpaces + CreatePage with Basic Auth when Email is set.
	basicClient, err := NewClient(Config{URL: srv.URL, Token: "sophidora_secret123", Email: "bot@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	spaces, err := basicClient.ListSpaces(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") {
		t.Errorf("Authorization = %q, want Basic", gotAuth)
	}
	if len(spaces) != 2 || spaces[0].Key != "IT" {
		t.Fatalf("unexpected spaces: %+v", spaces)
	}

	created, err := basicClient.CreatePage(t.Context(), CreatePageRequest{
		SpaceID:     "1",
		Title:       "Fixing VPN drops",
		StorageHTML: "<h2>Issue</h2><p>VPN disconnects</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "77" || created.URL != srv.URL+"/pages/77" {
		t.Fatalf("unexpected created page: %+v", created)
	}
	if gotCreate.Status != "current" || gotCreate.Body.Representation != "storage" {
		t.Fatalf("unexpected create payload: %+v", gotCreate)
	}
}

func TestDraftEscapingAndURLValidation(t *testing.T) {
	t.Parallel()
	draft := BuildDraft(IncidentSnapshot{
		ID:               "0123456789abcdef0123456789abcdef",
		Number:           "INC0000001",
		ShortDescription: "Crash on <script>alert(1)</script> & reboot",
		Description:      "Line 1\nLine 2\n\nSecond <paragraph>",
		Category:         "Network",
		Subcategory:      "VPN",
		State:            "6",
		CloseCode:        "Solved (permanently)",
		CloseNotes:       "Updated firmware >= 2.1",
	}, "https://servidora.example.com/records/incident?open=incident/0123456789abcdef0123456789abcdef", true)

	if strings.Contains(draft.StorageHTML, "<script>") {
		t.Fatalf("StorageHTML did not escape script tag: %s", draft.StorageHTML)
	}
	if !strings.Contains(draft.StorageHTML, "&lt;paragraph&gt;") || !strings.Contains(draft.StorageHTML, "Solved (permanently)") {
		t.Fatalf("StorageHTML missing expected escaped sections: %s", draft.StorageHTML)
	}
	if !strings.Contains(draft.StorageHTML, `href="https://servidora.example.com/records/incident?open=incident/0123456789abcdef0123456789abcdef"`) {
		t.Fatalf("StorageHTML missing incident back-link: %s", draft.StorageHTML)
	}

	for _, bad := range []string{"", "javascript:alert(1)", "data:text/html,hi", "ftp://example.com/a", "https://user:pass@example.com/p", "https://example.com/\nfoo"} {
		if _, err := ValidateLinkURL(bad); err == nil {
			t.Errorf("ValidateLinkURL(%q) = nil, want error", bad)
		}
	}
	if got, err := ValidateLinkURL("https://wiki.example.com/pages/42"); err != nil || got != "https://wiki.example.com/pages/42" {
		t.Errorf("ValidateLinkURL valid = %q, %v", got, err)
	}
	if _, err := ValidateSameOriginURL("https://evil.example.net/pages/42", "https://wiki.example.com"); err == nil {
		t.Error("ValidateSameOriginURL allowed cross-origin URL")
	}
}
