// Command runclients boots an ephemeral Servidora server over loopback HTTPS,
// provisions test accounts, API tokens, custom/extended tables, and access
// rules, then runs unmodified open-source ServiceNow clients via pytest.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/occupysaas/servidora/internal/auth"
	"github.com/occupysaas/servidora/internal/server"
	"github.com/occupysaas/servidora/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "runclients: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	baseDSN := os.Getenv("SERVIDORA_TEST_DATABASE_URL")
	if baseDSN == "" {
		baseDSN = os.Getenv("SERVIDORA_DATABASE_URL")
	}
	if baseDSN == "" {
		return fmt.Errorf("set SERVIDORA_TEST_DATABASE_URL or SERVIDORA_DATABASE_URL")
	}

	db, cleanupDB, err := createTempDatabase(ctx, baseDSN)
	if err != nil {
		return err
	}
	defer cleanupDB()

	// Create admin and non-admin users.
	adminPass := randomHex(16)
	userPass := randomHex(16)
	if _, err := auth.AddUser(ctx, db, auth.User{Email: "ada@example.com", Name: "Ada Admin", Administrator: true}, adminPass); err != nil {
		return fmt.Errorf("add admin: %w", err)
	}
	if _, err := auth.AddUser(ctx, db, auth.User{Email: "mei@example.com", Name: "Mei User", Administrator: false}, userPass); err != nil {
		return fmt.Errorf("add user: %w", err)
	}

	stubApp := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><div id=\"app\"></div>")}}
	var srvURL string
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	defer ts.Close()
	srvURL = ts.URL

	handler, err := server.New(server.Config{
		App: stubApp,
		DB:  db,
		URL: srvURL,
	})
	if err != nil {
		return fmt.Errorf("server.New: %w", err)
	}
	ts.Config.Handler = handler

	// Write the server's ephemeral TLS certificate as a PEM bundle so unmodified
	// Python clients (requests/PySNC/pysnow) verify real TLS cleanly.
	tmpDir, err := os.MkdirTemp("", "servidora-clients-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	caPath := filepath.Join(tmpDir, "ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		return err
	}

	// Provision API tokens and custom/extended schema using session cookies.
	adminClient, err := signedInClient(ts, "ada@example.com", adminPass)
	if err != nil {
		return err
	}
	userClient, err := signedInClient(ts, "mei@example.com", userPass)
	if err != nil {
		return err
	}

	adminTok, err := mintToken(adminClient, srvURL, "compat-admin")
	if err != nil {
		return err
	}
	userTok, err := mintToken(userClient, srvURL, "compat-user")
	if err != nil {
		return err
	}

	if err := setupSchema(adminClient, srvURL); err != nil {
		return err
	}

	parsed, err := url.Parse(srvURL)
	if err != nil {
		return err
	}

	pytestBin := os.Getenv("PYTEST")
	if pytestBin == "" {
		pytestBin = "pytest"
	}
	cmd := exec.CommandContext(ctx, pytestBin, "-v", "compat/clients")
	cmd.Env = append(os.Environ(),
		"SERVIDORA_URL="+srvURL,
		"SERVIDORA_HOST="+parsed.Host,
		"REQUESTS_CA_BUNDLE="+caPath,
		"SSL_CERT_FILE="+caPath,
		"ADMIN_EMAIL=ada@example.com",
		"ADMIN_TOKEN="+adminTok,
		"USER_EMAIL=mei@example.com",
		"USER_TOKEN="+userTok,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func createTempDatabase(ctx context.Context, baseDSN string) (*pgxpool.Pool, func(), error) {
	adminPool, err := pgxpool.New(ctx, baseDSN)
	if err != nil {
		return nil, nil, fmt.Errorf("connect base db: %w", err)
	}
	dbName := "servidora_clients_" + randomHex(6)
	if _, err := adminPool.Exec(ctx, "CREATE DATABASE "+dbName); err != nil {
		adminPool.Close()
		return nil, nil, fmt.Errorf("create temp db: %w", err)
	}

	u, err := url.Parse(baseDSN)
	if err != nil {
		adminPool.Close()
		return nil, nil, err
	}
	u.Path = "/" + dbName

	pool, err := store.Open(ctx, u.String())
	if err != nil {
		_, _ = adminPool.Exec(ctx, "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)")
		adminPool.Close()
		return nil, nil, fmt.Errorf("open temp store: %w", err)
	}
	cleanup := func() {
		pool.Close()
		dropCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = adminPool.Exec(dropCtx, "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)")
		adminPool.Close()
	}
	return pool, cleanup, nil
}

func setupSchema(c *http.Client, baseURL string) error {
	if _, err := apiJSON(c, http.MethodPost, baseURL+"/api/servidora/1/tables", map[string]any{
		"name":  "x_device",
		"label": "Device",
		"fields": []map[string]any{
			{"name": "tag", "label": "Tag", "type": "text", "maxLength": 80, "mandatory": true},
			{"name": "retired", "label": "Retired", "type": "yes_no"},
		},
	}); err != nil {
		return fmt.Errorf("create x_device: %w", err)
	}
	if _, err := apiJSON(c, http.MethodPut, baseURL+"/api/servidora/1/tables/x_device/rules", map[string]any{
		"rules": []map[string]any{
			{"action": "read", "condition": "retired=false"},
		},
	}); err != nil {
		return fmt.Errorf("set x_device rules: %w", err)
	}
	if _, err := apiJSON(c, http.MethodPost, baseURL+"/api/servidora/1/tables", map[string]any{
		"name":         "x_outage",
		"label":        "Outage",
		"extends":      "task",
		"numberPrefix": "OUT",
		"fields": []map[string]any{
			{"name": "device", "label": "Device", "type": "reference", "table": "x_device"},
			{"name": "severity", "label": "Severity", "type": "choice", "choices": []map[string]any{
				{"value": "high", "label": "High", "active": true},
				{"value": "medium", "label": "Medium", "active": true},
				{"value": "low", "label": "Low", "active": true},
			}},
		},
	}); err != nil {
		return fmt.Errorf("create x_outage: %w", err)
	}
	return nil
}

func signedInClient(ts *httptest.Server, email, password string) (*http.Client, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{
		Transport: ts.Client().Transport,
		Jar:       jar,
		Timeout:   30 * time.Second,
	}
	if _, err := apiJSON(c, http.MethodPost, ts.URL+"/api/servidora/1/session", map[string]string{
		"email": email, "password": password,
	}); err != nil {
		return nil, fmt.Errorf("sign in %s: %w", email, err)
	}
	return c, nil
}

func mintToken(c *http.Client, baseURL, name string) (string, error) {
	out, err := apiJSON(c, http.MethodPost, baseURL+"/api/servidora/1/tokens", map[string]string{"name": name})
	if err != nil {
		return "", err
	}
	tok, _ := out["token"].(string)
	if tok == "" {
		return "", fmt.Errorf("empty token returned for %s", name)
	}
	return tok, nil
}

func apiJSON(c *http.Client, method, endpoint string, payload any) (map[string]any, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s -> HTTP %d: %s", method, endpoint, resp.StatusCode, string(raw))
	}
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
