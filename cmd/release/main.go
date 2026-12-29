// Command release builds deterministic Servidora release archives, renders
// release notes from CHANGELOG.md, and runs the Docker Compose upgrade and
// backup/restore verification suite.
//
// Workflow and verification design adapted from occupysaas/gidora (Apache-2.0,
// commit 013e2104d0b01e05f825035991cab9170701d41a).
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	semverRe     = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+(\.[0-9A-Za-z]+)*)?$`)
	relLinkRe    = regexp.MustCompile(`\]\(([^):]+)\)`)
	releasePairs = []struct{ goos, goarch string }{
		{"linux", "amd64"},
		{"linux", "arm64"},
		{"darwin", "amd64"},
		{"darwin", "arm64"},
		{"windows", "amd64"},
		{"windows", "arm64"},
	}
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: release <notes|archives|smoke-upgrade|check-tag> [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "check-tag":
		err = cmdCheckTag(os.Args[2:])
	case "notes":
		err = cmdNotes(os.Args[2:])
	case "archives":
		err = cmdArchives(os.Args[2:])
	case "smoke-upgrade":
		err = cmdSmokeUpgrade(os.Args[2:])
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "release %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
}

func cmdCheckTag(args []string) error {
	fs := flag.NewFlagSet("check-tag", flag.ContinueOnError)
	tag := fs.String("tag", "", "tag name such as v0.1.0 or v0.1.0-rc.1")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !ValidateTag(*tag) {
		return fmt.Errorf("tag %q must match vX.Y.Z or vX.Y.Z-rc.N", *tag)
	}
	return nil
}

// ValidateTag reports whether tag is a valid Servidora release or preview tag.
func ValidateTag(tag string) bool {
	return semverRe.MatchString(tag)
}

func cmdNotes(args []string) error {
	fs := flag.NewFlagSet("notes", flag.ContinueOnError)
	version := fs.String("version", "", "release version without leading v")
	repo := fs.String("repo", "occupysaas/servidora", "GitHub repository owner/name")
	digest := fs.String("digest", "sha256:unknown", "container image digest")
	changelog := fs.String("changelog", "CHANGELOG.md", "path to CHANGELOG.md")
	footer := fs.String("footer", ".github/release-docker.md", "path to Docker footer template")
	out := fs.String("out", "", "optional output file (defaults to stdout)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" {
		return errors.New("-version is required")
	}
	clBytes, err := os.ReadFile(*changelog)
	if err != nil {
		return err
	}
	footerBytes, err := os.ReadFile(*footer)
	if err != nil {
		return err
	}
	text, err := RenderReleaseNotes(*version, *repo, *digest, string(clBytes), string(footerBytes))
	if err != nil {
		return err
	}
	if *out != "" {
		return os.WriteFile(*out, []byte(text), 0o644)
	}
	_, err = io.WriteString(os.Stdout, text)
	return err
}

// RenderReleaseNotes extracts the "## <version>" section of changelog, rewrites
// relative Markdown links to GitHub blob links for v<version>, and appends the
// rendered footer template.
func RenderReleaseNotes(version, repo, digest, changelog, footer string) (string, error) {
	heading := "## " + version
	var section []string
	inSection := false
	sc := bufio.NewScanner(strings.NewReader(changelog))
	for sc.Scan() {
		line := sc.Text()
		if line == heading {
			inSection = true
			continue
		}
		if strings.HasPrefix(line, "## ") {
			inSection = false
		}
		if inSection {
			section = append(section, line)
		}
	}
	body := strings.TrimSpace(strings.Join(section, "\n"))
	if body == "" {
		return "", fmt.Errorf("CHANGELOG.md has no section %q", heading)
	}
	body = relLinkRe.ReplaceAllString(body, fmt.Sprintf("](https://github.com/%s/blob/v%s/$1)", repo, version))
	renderedFooter := strings.NewReplacer(
		"@DIGEST@", digest,
		"@REPOSITORY@", repo,
		"@VERSION@", version,
		"@TAG@", "v"+version,
	).Replace(footer)
	return body + "\n" + renderedFooter, nil
}

func cmdArchives(args []string) error {
	fs := flag.NewFlagSet("archives", flag.ContinueOnError)
	version := fs.String("version", "", "release version without leading v")
	outDir := fs.String("out", "", "empty or new output directory")
	skipWeb := fs.Bool("skip-web", false, "skip rebuilding web/dist (for tests)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *version == "" || *outDir == "" {
		return errors.New("-version and -out are required")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(*outDir)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty", *outDir)
	}

	commitTime, err := gitCommitTime()
	if err != nil {
		commitTime = time.Unix(0, 0).UTC()
	}

	if !*skipWeb {
		if err := runCmd("web", nil, "npm", "ci"); err != nil {
			return fmt.Errorf("npm ci: %w", err)
		}
		if err := runCmd("web", nil, "npm", "run", "build"); err != nil {
			return fmt.Errorf("npm run build: %w", err)
		}
	}

	hereOS, err := goEnv("GOOS")
	if err != nil {
		return err
	}
	hereArch, err := goEnv("GOARCH")
	if err != nil {
		return err
	}

	work, err := os.MkdirTemp("", "servidora-release-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	var sums []string
	for _, target := range releasePairs {
		name := fmt.Sprintf("servidora_%s_%s_%s", *version, target.goos, target.goarch)
		stage := filepath.Join(work, name)
		if err := os.MkdirAll(stage, 0o755); err != nil {
			return err
		}
		binName := "servidora"
		if target.goos == "windows" {
			binName = "servidora.exe"
		}
		binPath := filepath.Join(stage, binName)
		env := append(os.Environ(),
			"CGO_ENABLED=0",
			"GOOS="+target.goos,
			"GOARCH="+target.goarch,
		)
		if err := runCmd("", env, "go", "build", "-trimpath",
			"-ldflags", "-X main.version="+*version,
			"-o", binPath, "./cmd/servidora"); err != nil {
			return fmt.Errorf("build %s/%s: %w", target.goos, target.goarch, err)
		}
		if err := runCmd("", nil, "./scripts/notices.sh", stage); err != nil {
			return fmt.Errorf("notices %s: %w", name, err)
		}
		if target.goos == hereOS && target.goarch == hereArch {
			out, err := exec.Command(binPath, "version").Output()
			if err != nil {
				return fmt.Errorf("run native binary version: %w", err)
			}
			if got := strings.TrimSpace(string(out)); got != *version {
				return fmt.Errorf("native binary reported version %q, want %q", got, *version)
			}
		}

		archiveName := name + ".tar.gz"
		archivePath := filepath.Join(*outDir, archiveName)
		sum, err := writeDeterministicTarGz(archivePath, stage, name, commitTime)
		if err != nil {
			return fmt.Errorf("archive %s: %w", archiveName, err)
		}
		sums = append(sums, fmt.Sprintf("%s  %s", sum, archiveName))
	}

	sort.Strings(sums)
	return os.WriteFile(filepath.Join(*outDir, "SHA256SUMS"), []byte(strings.Join(sums, "\n")+"\n"), 0o644)
}

func writeDeterministicTarGz(destPath, srcDir, topName string, mtime time.Time) (string, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	gz.ModTime = time.Time{} // omit timestamp in gzip header for reproducibility
	tw := tar.NewWriter(gz)

	var relPaths []string
	if err := filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		relPaths = append(relPaths, rel)
		return nil
	}); err != nil {
		return "", err
	}
	sort.Strings(relPaths)

	for _, rel := range relPaths {
		full := filepath.Join(srcDir, rel)
		info, err := os.Stat(full)
		if err != nil {
			return "", err
		}
		tarName := topName
		if rel != "." {
			tarName = topName + "/" + filepath.ToSlash(rel)
		}
		mode := int64(0o644)
		if info.IsDir() {
			mode = 0o755
		} else if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		hdr := &tar.Header{
			Name:     tarName,
			Mode:     mode,
			Uid:      0,
			Gid:      0,
			Uname:    "",
			Gname:    "",
			Size:     0,
			ModTime:  mtime.UTC(),
			Typeflag: tar.TypeReg,
		}
		if info.IsDir() {
			hdr.Typeflag = tar.TypeDir
		} else {
			hdr.Size = info.Size()
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return "", err
		}
		if !info.IsDir() {
			f, err := os.Open(full)
			if err != nil {
				return "", err
			}
			_, copyErr := io.Copy(tw, f)
			_ = f.Close()
			if copyErr != nil {
				return "", copyErr
			}
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	data := buf.Bytes()
	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// ParseUpgradeVersions reads non-empty, non-comment versions from upgrade-from.txt.
func ParseUpgradeVersions(content string) []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func cmdSmokeUpgrade(args []string) error {
	fs := flag.NewFlagSet("smoke-upgrade", flag.ContinueOnError)
	from := fs.String("from", "self", `base version to upgrade from (e.g. "0.1.0", "self", or "all" for self + scripts/upgrade-from.txt)`)
	repo := fs.String("repo", "occupysaas/servidora", "GitHub repository for earlier compose files")
	port := fs.Int("port", 18491, "local port for Docker Compose smoke server")
	if err := fs.Parse(args); err != nil {
		return err
	}

	var versions []string
	if *from == "all" {
		versions = append(versions, "self")
		if b, err := os.ReadFile("scripts/upgrade-from.txt"); err == nil {
			versions = append(versions, ParseUpgradeVersions(string(b))...)
		}
	} else {
		versions = []string{*from}
	}

	for _, v := range versions {
		if err := runSingleUpgrade(v, *repo, *port); err != nil {
			return fmt.Errorf("upgrade from %s: %w", v, err)
		}
	}
	return nil
}

func runSingleUpgrade(from, repo string, port int) (retErr error) {
	site := fmt.Sprintf("http://127.0.0.1:%d", port)
	work, err := os.MkdirTemp("", "servidora-upgrade-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	baseEnv := append(os.Environ(),
		"COMPOSE_PROJECT_NAME=servidora-upgrade",
		"SERVIDORA_PORT="+strconv.Itoa(port),
	)
	composeArgs := []string{"compose"}
	defer func() {
		if retErr != nil {
			_ = runCmd("", baseEnv, "docker", append(composeArgs, "logs", "--tail", "60", "servidora", "db")...)
		}
		_ = runCmd("", baseEnv, "docker", "compose", "down", "--volumes")
		_ = exec.Command("docker", "image", "rm", "-f", "ghcr.io/occupysaas/servidora:upgrade-base", "ghcr.io/occupysaas/servidora:upgrade").Run()
	}()

	fmt.Printf("==> Starting base version: %s\n", from)
	var httpClient = &http.Client{Timeout: 30 * time.Second}
	var startEnv []string
	if from == "self" {
		startEnv = append(baseEnv, "SERVIDORA_VERSION=upgrade-base")
		if err := runCmd("", startEnv, "docker", "compose", "up", "-d", "--build"); err != nil {
			return err
		}
	} else {
		composePath := filepath.Join(work, "compose.from.yaml")
		url := fmt.Sprintf("https://raw.githubusercontent.com/%s/v%s/compose.yaml", repo, from)
		resp, err := httpClient.Get(url)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", url, err)
		}
		data, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode != http.StatusOK {
			return fmt.Errorf("fetch %s: HTTP %d", url, resp.StatusCode)
		}
		if err := os.WriteFile(composePath, data, 0o644); err != nil {
			return err
		}
		composeArgs = []string{"compose", "-f", composePath}
		startEnv = append(baseEnv, "SERVIDORA_VERSION="+from)
		if err := runCmd("", startEnv, "docker", append(composeArgs, "up", "-d", "--no-build")...); err != nil {
			return err
		}
	}

	if err := waitHealthy(site); err != nil {
		return err
	}

	fmt.Println("==> Creating admin and standard user accounts")
	adminPass := randomSecret()
	userPass := randomSecret()
	if err := runCmdStdin("", startEnv, adminPass+"\n", "docker", append(composeArgs, "run", "--rm", "-T", "servidora", "add-user", "-email", "admin@example.com", "-name", "Ada Admin", "-admin")...); err != nil {
		return err
	}
	if err := runCmdStdin("", startEnv, userPass+"\n", "docker", append(composeArgs, "run", "--rm", "-T", "servidora", "add-user", "-email", "user@example.com", "-name", "Sam User")...); err != nil {
		return err
	}

	adminClient, err := signedInClient(site, "admin@example.com", adminPass)
	if err != nil {
		return err
	}
	userClient, err := signedInClient(site, "user@example.com", userPass)
	if err != nil {
		return err
	}

	tokResp, err := apiJSON(adminClient, http.MethodPost, site+"/api/servidora/1/tokens", map[string]any{"name": "upgrade-smoke"})
	if err != nil {
		return fmt.Errorf("create api token: %w", err)
	}
	apiToken, _ := tokResp["token"].(string)
	if apiToken == "" {
		return errors.New("empty api token returned")
	}

	fmt.Println("==> Creating custom table, extended table, extra fields, and access rules")
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/servidora/1/tables", map[string]any{
		"name":  "x_asset",
		"label": "Asset",
		"fields": []map[string]any{
			{"name": "tag", "label": "Asset Tag", "type": "text", "maxLength": 40, "mandatory": true},
			{"name": "retired", "label": "Retired", "type": "yes_no"},
		},
	}); err != nil {
		return fmt.Errorf("create x_asset: %w", err)
	}
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/servidora/1/tables/x_asset/fields", map[string]any{
		"name": "cost", "label": "Cost", "type": "number", "decimals": 2,
	}); err != nil {
		return fmt.Errorf("add cost field: %w", err)
	}
	if _, err := apiJSON(adminClient, http.MethodPut, site+"/api/servidora/1/tables/x_asset/rules", map[string]any{
		"rules": []map[string]any{
			{"action": "read", "condition": "retired=false"},
		},
	}); err != nil {
		return fmt.Errorf("set x_asset rules: %w", err)
	}
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/servidora/1/tables", map[string]any{
		"name":         "x_request",
		"label":        "Custom Request",
		"extends":      "task",
		"numberPrefix": "REQ",
		"fields": []map[string]any{
			{"name": "asset", "label": "Asset", "type": "reference", "table": "x_asset"},
			{"name": "kind", "label": "Kind", "type": "choice", "choices": []map[string]any{
				{"value": "hardware", "label": "Hardware", "active": true},
				{"value": "access", "label": "Access", "active": true},
			}},
		},
	}); err != nil {
		return fmt.Errorf("create x_request: %w", err)
	}

	fmt.Println("==> Populating records across custom and extended tables")
	a1, err := apiJSON(adminClient, http.MethodPost, site+"/api/now/table/x_asset", map[string]any{
		"tag": "LT-001", "retired": false, "cost": "1899.50",
	})
	if err != nil {
		return err
	}
	assetID := nestedString(a1, "result", "sys_id")
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/now/table/x_asset", map[string]any{
		"tag": "LT-002", "retired": true, "cost": "450.00",
	}); err != nil {
		return err
	}
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/now/table/x_request", map[string]any{
		"short_description": "Upgrade laptop", "asset": assetID, "kind": "hardware",
	}); err != nil {
		return err
	}
	if _, err := apiJSON(adminClient, http.MethodPost, site+"/api/now/table/task", map[string]any{
		"short_description": "Base task before upgrade",
	}); err != nil {
		return err
	}

	before, err := captureSnapshot(site, adminClient, userClient)
	if err != nil {
		return fmt.Errorf("snapshot before: %w", err)
	}

	fmt.Println("==> Taking PostgreSQL custom-format backup")
	dumpPath := filepath.Join(work, "servidora.dump")
	dumpCmd := exec.Command("docker", append(composeArgs, "exec", "-T", "db", "pg_dump", "-U", "servidora", "-Fc", "servidora")...)
	dumpCmd.Env = startEnv
	dumpBytes, err := dumpCmd.Output()
	if err != nil || len(dumpBytes) == 0 {
		return fmt.Errorf("pg_dump failed: %w", err)
	}
	if err := os.WriteFile(dumpPath, dumpBytes, 0o600); err != nil {
		return err
	}

	fmt.Println("==> Upgrading server container to candidate build")
	upEnv := append(baseEnv, "SERVIDORA_VERSION=upgrade")
	if err := runCmd("", upEnv, "docker", "compose", "build", "--quiet", "servidora"); err != nil {
		return err
	}
	if err := runCmd("", startEnv, "docker", append(composeArgs, "stop", "servidora")...); err != nil {
		return err
	}
	composeArgs = []string{"compose"}
	if err := runCmd("", upEnv, "docker", "compose", "up", "-d", "--no-build"); err != nil {
		return err
	}
	if err := waitHealthy(site); err != nil {
		return err
	}

	fmt.Println("==> Verifying that everything in the API snapshot is still there after the upgrade")
	after, err := captureSnapshot(site, adminClient, userClient)
	if err != nil {
		return fmt.Errorf("snapshot after: %w", err)
	}
	for name, want := range before {
		if at := lost(want, after[name]); at != "" {
			return fmt.Errorf("snapshot %q differed after upgrade at %s", name, at)
		}
	}

	fmt.Println("==> Verifying pre-upgrade API token, access rules, and post-upgrade custom-table writes")
	req, err := http.NewRequest(http.MethodGet, site+"/api/now/table/x_request", nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth("admin@example.com", apiToken)
	resp, err := httpClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return fmt.Errorf("api token check failed: err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// Verify non-admin access rule (retired=false) still filters retired asset after upgrade.
	userAssets, err := apiJSON(userClient, http.MethodGet, site+"/api/now/table/x_asset", nil)
	if err != nil {
		return fmt.Errorf("post-upgrade non-admin read x_asset: %w", err)
	}
	if list, _ := userAssets["result"].([]any); len(list) != 1 {
		return fmt.Errorf("expected 1 visible x_asset for non-admin after upgrade, got %d", len(list))
	}

	created, err := apiJSON(adminClient, http.MethodPost, site+"/api/now/table/x_request", map[string]any{
		"short_description": "Post-upgrade request", "asset": assetID, "kind": "access",
	})
	if err != nil {
		return fmt.Errorf("post-upgrade create x_request: %w", err)
	}
	if num := nestedString(created, "result", "number"); !strings.HasPrefix(num, "REQ") {
		return fmt.Errorf("expected REQ number after upgrade, got %q", num)
	}

	fmt.Println("==> Verifying backup restores cleanly into a fresh database")
	if err := runCmd("", upEnv, "docker", "compose", "exec", "-T", "db", "psql", "-U", "servidora", "-c", "CREATE DATABASE copy"); err != nil {
		return err
	}
	restoreCmd := exec.Command("docker", "compose", "exec", "-T", "db", "pg_restore", "-U", "servidora", "--exit-on-error", "-d", "copy")
	restoreCmd.Env = upEnv
	restoreCmd.Stdin = bytes.NewReader(dumpBytes)
	if out, err := restoreCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pg_restore failed: %w\n%s", err, string(out))
	}

	// Verify custom tables and their exact pre-upgrade row counts survived pg_dump/pg_restore.
	verifyCopySQL := func(query, want string) error {
		c := exec.Command("docker", "compose", "exec", "-T", "db", "psql", "-U", "servidora", "-d", "copy", "-Atq", "-c", query)
		c.Env = upEnv
		out, err := c.Output()
		if err != nil {
			return fmt.Errorf("sql %q failed: %w", query, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			return fmt.Errorf("restored db check %q = %q, want %q", query, got, want)
		}
		return nil
	}
	if err := verifyCopySQL(`SELECT count(*) FROM tables WHERE name IN ('x_asset', 'x_request')`, "2"); err != nil {
		return err
	}
	for _, tc := range []struct {
		name string
		want string
	}{{"x_asset", "2"}, {"x_request", "1"}} {
		tblCmd := exec.Command("docker", "compose", "exec", "-T", "db", "psql", "-U", "servidora", "-d", "copy", "-Atq", "-c",
			fmt.Sprintf(`SELECT 'records.t' || id FROM tables WHERE name = '%s'`, tc.name))
		tblCmd.Env = upEnv
		tblOut, err := tblCmd.Output()
		if err != nil {
			return fmt.Errorf("lookup restored table %s: %w", tc.name, err)
		}
		sqlTable := strings.TrimSpace(string(tblOut))
		if err := verifyCopySQL("SELECT count(*) FROM "+sqlTable, tc.want); err != nil {
			return err
		}
	}

	fmt.Printf("==> Upgrade and backup verification passed (%s -> candidate)\n", from)
	return nil
}

// lost says where something of before is missing or different in after. A newer
// version can bring more tables, fields and choices, so what is new is fine.
func lost(before, after any) string {
	switch b := before.(type) {
	case map[string]any:
		a, ok := after.(map[string]any)
		if !ok {
			return "/"
		}
		for key, value := range b {
			if at := lost(value, a[key]); at != "" {
				return "/" + key + at
			}
		}
		return ""
	case []any:
		a, ok := after.([]any)
		if !ok {
			return "/"
		}
		next := 0 // the order stays
		for i, value := range b {
			for next < len(a) && lost(value, a[next]) != "" {
				next++
			}
			if next == len(a) {
				return fmt.Sprintf("/%d", i)
			}
			next++
		}
		return ""
	}
	if !reflect.DeepEqual(before, after) {
		return "/"
	}
	return ""
}

func captureSnapshot(site string, admin, user *http.Client) (map[string]any, error) {
	endpoints := []struct {
		name   string
		client *http.Client
		path   string
	}{
		{"tables", admin, "/api/servidora/1/tables"},
		{"x_asset_meta", admin, "/api/servidora/1/tables/x_asset"},
		{"x_request_meta", admin, "/api/servidora/1/tables/x_request"},
		{"x_asset_rules", admin, "/api/servidora/1/tables/x_asset/rules"},
		{"x_asset_rows", admin, "/api/now/table/x_asset?sysparm_query=ORDERBYtag"},
		{"x_request_rows", admin, "/api/now/table/x_request?sysparm_query=ORDERBYnumber"},
		{"task_rows", admin, "/api/now/table/task?sysparm_query=ORDERBYnumber"},
		{"user_x_asset_rows", user, "/api/now/table/x_asset?sysparm_query=ORDERBYtag"},
	}
	snap := make(map[string]any, len(endpoints))
	for _, ep := range endpoints {
		v, err := apiJSON(ep.client, http.MethodGet, site+ep.path, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ep.name, err)
		}
		snap[ep.name] = v
	}
	return snap, nil
}

func waitHealthy(site string) error {
	c := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		resp, err := c.Get(site + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("timed out waiting for %s/healthz", site)
}

func signedInClient(site, email, password string) (*http.Client, error) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	if _, err := apiJSON(c, http.MethodPost, site+"/api/servidora/1/session", map[string]string{
		"email": email, "password": password,
	}); err != nil {
		return nil, fmt.Errorf("sign in %s: %w", email, err)
	}
	return c, nil
}

func apiJSON(c *http.Client, method, url string, payload any) (map[string]any, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, body)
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
		return nil, fmt.Errorf("%s %s -> HTTP %d: %s", method, url, resp.StatusCode, string(raw))
	}
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("%s %s: decode json: %w", method, url, err)
		}
	}
	return out, nil
}

func nestedString(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

func randomSecret() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func gitCommitTime() (time.Time, error) {
	out, err := exec.Command("git", "log", "-1", "--format=%ct").Output()
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(sec, 0).UTC(), nil
}

func goEnv(key string) (string, error) {
	out, err := exec.Command("go", "env", key).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func runCmd(dir string, env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runCmdStdin(dir string, env []string, stdin, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
