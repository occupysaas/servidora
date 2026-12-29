package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/occupysaas/servidora/internal/store/storetest"
)

func TestRunServesUntilCancelled(t *testing.T) {
	t.Setenv("SERVIDORA_ADDR", "127.0.0.1:0")
	t.Setenv("SERVIDORA_DATABASE_URL", storetest.URL(t))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	served := false
	err := run(ctx, func(address string) {
		// The listener is open already, so this waits until run serves.
		go func() {
			defer cancel()
			res, err := http.Get(address + "/healthz")
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = res.Body.Close() }()
			served = res.StatusCode == http.StatusOK
		}()
	})
	if err != nil {
		t.Fatalf("run = %v, want a clean stop", err)
	}
	if !served {
		t.Error("the server didn't answer")
	}
}

func TestRunRefusesBadSettings(t *testing.T) {
	tests := []struct{ name, addr, database, url, want string }{
		{"address", "not an address", "postgres://localhost/x", "", "listen"},
		{"no database", "127.0.0.1:0", "", "", "SERVIDORA_DATABASE_URL"},
		{"site with a path", "127.0.0.1:0", "postgres://localhost/x", "https://example.com/servidora", "SERVIDORA_URL"},
		{"site without a scheme", "127.0.0.1:0", "postgres://localhost/x", "example.com", "SERVIDORA_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SERVIDORA_ADDR", tt.addr)
			t.Setenv("SERVIDORA_DATABASE_URL", tt.database)
			t.Setenv("SERVIDORA_URL", tt.url)
			err := run(t.Context(), func(string) { t.Error("it started") })
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error about %s", err, tt.want)
			}
		})
	}
}

func TestUnencrypted(t *testing.T) {
	t.Parallel()
	for site, want := range map[string]bool{
		"": false, "https://servidora.example.com": false, "http://localhost:8080": false, "http://127.0.0.1:8080": false, "http://[::1]:8080": false,
		"http://servidora.example.com": true, "http://192.168.1.5:8080": true, "http://localhost.example.com": true,
	} {
		if got := unencrypted(site); got != want {
			t.Errorf("unencrypted(%q) = %v, want %v", site, got, want)
		}
	}
}

func TestRunRefusesIncompleteSettings(t *testing.T) {
	for name, tt := range map[string]struct{ variable, value, want string }{
		"provider":  {"SERVIDORA_OIDC_CLIENT_SECRET", "hidden", "SERVIDORA_OIDC_CLIENT_ID"},
		"sign out":  {"SERVIDORA_OIDC_SIGN_OUT", "perhaps", "SERVIDORA_OIDC_SIGN_OUT"},
		"mail":      {"SERVIDORA_SMTP_PASSWORD", "hidden", "SERVIDORA_SMTP_ADDR"},
		"a proxy":   {"SERVIDORA_PROXIES", "10.0.0.1", "SERVIDORA_PROXIES"},
		"sophidora": {"SERVIDORA_SOPHIDORA_TOKEN", "hidden", "SERVIDORA_SOPHIDORA_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SERVIDORA_ADDR", "127.0.0.1:0")
			t.Setenv("SERVIDORA_DATABASE_URL", storetest.URL(t))
			t.Setenv("SERVIDORA_URL", "https://servidora.example.com")
			t.Setenv(tt.variable, tt.value)
			err := run(t.Context(), func(string) { t.Error("it started") })
			if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), "hidden") {
				t.Errorf("run = %v, want an error about %s without the secret", err, tt.want)
			}
		})
	}
}

func TestAddUser(t *testing.T) {
	t.Setenv("SERVIDORA_DATABASE_URL", storetest.URL(t))
	add := func(password string, args ...string) error {
		file := filepath.Join(t.TempDir(), "password")
		if err := os.WriteFile(file, []byte(password+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = in.Close() }()
		return addUser(t.Context(), args, in, io.Discard)
	}
	if err := add("a long password", "-email", "ada@example.com", "-name", "Ada", "-admin"); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, password, email, display, want string }{
		{"same email in capitals", "a long password", "ADA@example.com", "Ada", "another account"},
		{"short password", "short", "b@example.com", "B", "at least 12"},
		{"bad email", "a long password", "Ada <a@example.com>", "B", "email address"},
		{"no name", "a long password", "b@example.com", " ", "name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := add(tt.password, "-email", tt.email, "-name", tt.display)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("addUser = %v, want an error about %q", err, tt.want)
			}
		})
	}
}
