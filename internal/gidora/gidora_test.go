package gidora

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestValidateBaseURL(t *testing.T) {
	t.Parallel()
	good := map[string]string{
		"https://gidora.example.com":         "https://gidora.example.com",
		"https://gidora.example.com/":        "https://gidora.example.com",
		"https://gidora.example.com/tracker": "https://gidora.example.com/tracker",
		"http://gidora.internal:8080/":       "http://gidora.internal:8080",
	}
	for in, want := range good {
		got, err := ValidateBaseURL(in)
		if err != nil || got != want {
			t.Errorf("ValidateBaseURL(%q) = (%q, %v), want (%q, nil)", in, got, err, want)
		}
	}
	bad := []string{
		"",
		"ftp://gidora.example.com",
		"javascript:alert(1)",
		"https://user:pass@gidora.example.com",
		"https://gidora.example.com?a=1",
		"https://gidora.example.com#frag",
		"https://",
	}
	for _, in := range bad {
		if got, err := ValidateBaseURL(in); err == nil {
			t.Errorf("ValidateBaseURL(%q) = %q, want error", in, got)
		}
	}
}

func TestNetworksSSRFProtection(t *testing.T) {
	t.Parallel()
	var none Networks
	blocked := []string{
		"127.0.0.1", "::1",
		"10.0.0.5", "172.16.0.1", "192.168.1.10",
		"169.254.169.254", "fe80::1",
		"100.64.0.1", "100.100.100.200", "168.63.129.16",
		"fd00:ec2::254", "64:ff9b::a9fe:a9fe",
		"0.0.0.0", "198.51.100.1",
	}
	for _, s := range blocked {
		if none.Allows(netip.MustParseAddr(s)) {
			t.Errorf("empty Networks allowed %s", s)
		}
	}
	if !none.Allows(netip.MustParseAddr("93.184.216.34")) {
		t.Error("empty Networks refused public IPv4")
	}

	// Opening a broad CIDR still does NOT implicitly open cloud metadata.
	broad, err := ReadNetworks("0.0.0.0/0")
	if err != nil {
		t.Fatal(err)
	}
	if broad.Allows(netip.MustParseAddr("169.254.169.254")) {
		t.Error("0.0.0.0/0 implicitly opened AWS/GCP metadata IP")
	}
	if !broad.Allows(netip.MustParseAddr("10.0.0.5")) {
		t.Error("0.0.0.0/0 should allow 10.0.0.5")
	}
	if _, err := ReadNetworks("not-a-cidr"); err == nil {
		t.Error("expected error for invalid CIDR")
	}
}

func TestClientBlocksLoopbackAndRedirects(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer srv.Close()

	// Without loopback allowlist, dial-time Control rejects the connection.
	blockedClient, err := NewClient(srv.URL, "bot@example.com", "secret-token", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = blockedClient.Myself(t.Context())
	if !errors.Is(err, ErrAddressBlocked) {
		t.Fatalf("expected ErrAddressBlocked, got %v", err)
	}

	// With loopback allowed, redirects are still refused.
	loopback, err := ReadNetworks("127.0.0.0/8,::1/128")
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(srv.URL, "bot@example.com", "secret-token", loopback)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Myself(t.Context()); err == nil {
		t.Fatal("expected redirect refusal error, got nil")
	}
}

func TestPlainDocument(t *testing.T) {
	t.Parallel()
	raw := PlainDocument("First line\n\nSecond line", "Open INC0000001", "https://servidora.example.com/records/incident?open=incident/abc")
	var doc struct {
		Type    string `json:"type"`
		Version int    `json:"version"`
		Content []struct {
			Type    string `json:"type"`
			Content []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Marks []struct {
					Type  string            `json:"type"`
					Attrs map[string]string `json:"attrs"`
				} `json:"marks"`
			} `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Type != "doc" || doc.Version != 1 || len(doc.Content) != 3 {
		t.Fatalf("unexpected ADF structure: %s", raw)
	}
	if doc.Content[2].Content[0].Marks[0].Attrs["href"] != "https://servidora.example.com/records/incident?open=incident/abc" {
		t.Fatalf("missing link mark in ADF: %s", raw)
	}

	// Unsafe link schemes are omitted.
	unsafe := PlainDocument("Line", "Bad", "javascript:alert(1)")
	if strings.Contains(string(unsafe), "javascript:") {
		t.Fatalf("unsafe scheme leaked into ADF: %s", unsafe)
	}
}

func TestVerifySignature(t *testing.T) {
	t.Parallel()
	secret := "0123456789abcdef0123456789abcdef"
	body := []byte(`{"webhookEvent":"gidora:test"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	good := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifySignature(secret, body, good) {
		t.Fatal("valid signature was rejected")
	}
	if VerifySignature(secret, body, "sha256=0000000000000000000000000000000000000000000000000000000000000000") {
		t.Fatal("wrong signature was accepted")
	}
	if VerifySignature(secret, body, "") {
		t.Fatal("missing signature was accepted")
	}
	if VerifySignature("", body, good) {
		t.Fatal("empty secret accepted signature")
	}
}
