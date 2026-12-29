package main

import (
	"strings"
	"testing"
)

const testChangelog = "# Changelog\n\n## [Unreleased]\n\n## [0.2.0-rc.1]\n\n- Preview\n\n## [0.1.1] - 2026-12-29\n\n- Fix\n\n## [0.1.0]\n\n- First\n"

func TestDecide(t *testing.T) {
	const at = image + ":"
	for _, c := range []struct {
		branch, tags string
		onMain       bool
		version      string
		image        string
		latest       bool
		wrong        string
	}{
		{branch: "release", onMain: true},
		{branch: "release", tags: "v0.1.0", onMain: true, version: "0.1.0", image: at + "0.1.0 " + at + "0.1 " + at + "latest", latest: true},
		{branch: "release", tags: "v0.2.0-rc.1", onMain: true, version: "0.2.0-rc.1", image: at + "0.2.0-rc.1"},
		{branch: "release-0.1", tags: "v0.1.1", version: "0.1.1", image: at + "0.1.1 " + at + "0.1"},
		{branch: "release-0.1", tags: "v0.2.0-rc.1", wrong: "belong"},
		{branch: "release", tags: "v0.1.0", wrong: "on main"},
		{branch: "release", tags: "v0.1.0 v0.1.1", onMain: true, wrong: "several"},
		{branch: "release", tags: "v0.1", onMain: true, wrong: "must look like"},
		{branch: "release", tags: "v0.3.0", onMain: true, wrong: "no text"},
		{branch: "release-next", tags: "v0.1.0", onMain: true, wrong: "no release branch"},
		{branch: "main", tags: "v0.1.0", onMain: true, wrong: "no release branch"},
	} {
		p, err := decide(c.branch, strings.Fields(c.tags), c.onMain, testChangelog)
		if c.wrong != "" {
			if err == nil || !strings.Contains(err.Error(), c.wrong) {
				t.Errorf("%s %s: error %v, want %q", c.branch, c.tags, err, c.wrong)
			}
			continue
		}
		if err != nil || p.version != c.version || strings.Join(p.tags, " ") != c.image || p.latest != c.latest {
			t.Errorf("%s %s = %+v, %v", c.branch, c.tags, p, err)
		}
	}
}

func TestSection(t *testing.T) {
	for version, want := range map[string]string{"0.1.0": "- First", "0.1.1": "- Fix", "0.2.0-rc.1": "- Preview", "0.2.0": "", "Unreleased": ""} {
		if got := section(testChangelog, version); got != want {
			t.Errorf("section(%s) = %q, want %q", version, got, want)
		}
	}
}
