package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateTag(t *testing.T) {
	valid := []string{"v0.1.0", "v0.1.0-rc.1", "v1.2.3", "v1.0.0-beta.2"}
	for _, tag := range valid {
		if !ValidateTag(tag) {
			t.Errorf("ValidateTag(%q) = false, want true", tag)
		}
	}
	invalid := []string{"0.1.0", "v0.1", "v01.0.0", "v1.0.0-", "latest", "v1.0.0+build", "v1.0.0;rm"}
	for _, tag := range invalid {
		if ValidateTag(tag) {
			t.Errorf("ValidateTag(%q) = true, want false", tag)
		}
	}
}

func TestRenderReleaseNotes(t *testing.T) {
	cl := `# Changelog

## [0.1.0-rc.1]

- Added [table guide](docs/tables.md) and [external](https://example.com).

## [0.0.1]

- Old entry
`
	footer := "\nImage: `ghcr.io/@REPOSITORY@:@VERSION@@@DIGEST@` tag=@TAG@\n"

	got, err := RenderReleaseNotes("0.1.0-rc.1", "occupysaas/servidora", "sha256:abc", cl, footer)
	if err != nil {
		t.Fatalf("RenderReleaseNotes: %v", err)
	}
	if !strings.Contains(got, "https://github.com/occupysaas/servidora/blob/v0.1.0-rc.1/docs/tables.md") {
		t.Errorf("relative link was not rewritten:\n%s", got)
	}
	if !strings.Contains(got, "(https://example.com)") {
		t.Errorf("external link was mangled:\n%s", got)
	}
	if strings.Contains(got, "Old entry") {
		t.Errorf("leaked older changelog section:\n%s", got)
	}
	if !strings.Contains(got, "ghcr.io/occupysaas/servidora:0.1.0-rc.1@sha256:abc") {
		t.Errorf("footer placeholders not substituted:\n%s", got)
	}

	if _, err := RenderReleaseNotes("9.9.9", "occupysaas/servidora", "sha256:abc", cl, footer); err == nil {
		t.Error("expected error when version heading is absent from CHANGELOG.md")
	}
}

func TestDeterministicArchive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "LICENSE"), []byte("Apache-2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "servidora"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	ts := time.Unix(1766966400, 0).UTC()
	sum1, err := writeDeterministicTarGz(filepath.Join(dir, "a.tar.gz"), src, "servidora_0.1.0_linux_amd64", ts)
	if err != nil {
		t.Fatal(err)
	}
	sum2, err := writeDeterministicTarGz(filepath.Join(dir, "b.tar.gz"), src, "servidora_0.1.0_linux_amd64", ts)
	if err != nil {
		t.Fatal(err)
	}
	if sum1 != sum2 {
		t.Fatalf("archives are not deterministic: %s != %s", sum1, sum2)
	}
}

func TestParseUpgradeVersions(t *testing.T) {
	raw := "# comment\n\n0.1.0-rc.1\n  0.1.0  \n# trailing\n"
	got := ParseUpgradeVersions(raw)
	if len(got) != 2 || got[0] != "0.1.0-rc.1" || got[1] != "0.1.0" {
		t.Fatalf("ParseUpgradeVersions = %#v, want [0.1.0-rc.1 0.1.0]", got)
	}
}

func TestLost(t *testing.T) {
	list := func(names ...string) any {
		all := []any{}
		for _, name := range names {
			all = append(all, map[string]any{"name": name, "label": "Label of " + name})
		}
		return map[string]any{"tables": all}
	}
	for _, c := range []struct {
		name          string
		before, after any
		fine          bool
	}{
		{"the same", list("a", "b"), list("a", "b"), true},
		{"new tables", list("a", "c"), list("a", "b", "c", "d"), true},
		{"a table is gone", list("a", "b"), list("a", "c"), false},
		{"another order", list("a", "b"), list("b", "a"), false},
		{"another value", map[string]any{"n": 1.0}, map[string]any{"n": 2.0}, false},
		{"nothing left", list("a"), nil, false},
	} {
		if at := lost(c.before, c.after); (at == "") != c.fine {
			t.Errorf("%s: got %q", c.name, at)
		}
	}
}
