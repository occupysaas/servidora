package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

const image = "ghcr.io/occupysaas/servidora"

// Patches of an older version come from a branch such as release-0.1.
var patchBranch = regexp.MustCompile(`^release-((?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*))$`)

// plan is what a push to a release branch leads to. Without a version it is a
// dry run.
type plan struct {
	version string
	tags    []string // of the image
	latest  bool
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	branch := fs.String("branch", "", "branch that was pushed: release, or one such as release-0.1")
	if err := fs.Parse(args); err != nil {
		return err
	}
	changelog, err := os.ReadFile("CHANGELOG.md")
	if err != nil {
		return err
	}
	tags, err := exec.Command("git", "tag", "--points-at", "HEAD", "--list", "v*").Output()
	if err != nil {
		return fmt.Errorf("list the tags of this commit: %w", err)
	}
	onMain := true
	if err := exec.Command("git", "merge-base", "--is-ancestor", "HEAD", "origin/main").Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return fmt.Errorf("compare this commit with main: %w", err)
		}
		onMain = false
	}
	p, err := decide(*branch, strings.Fields(string(tags)), onMain, string(changelog))
	if err != nil {
		return err
	}
	// As GitHub Actions reads outputs.
	fmt.Printf("version=%s\nlatest=%t\ntags<<END\n%s\nEND\n", p.version, p.latest, strings.Join(p.tags, "\n"))
	return nil
}

// decide checks what was pushed. tags are the version tags of the commit.
func decide(branch string, tags []string, onMain bool, changelog string) (plan, error) {
	patch := patchBranch.FindStringSubmatch(branch)
	if branch != "release" && patch == nil {
		return plan{}, fmt.Errorf("%q is no release branch: use release, or one such as release-0.1", branch)
	}
	if !onMain && patch == nil {
		return plan{}, errors.New("this commit isn't on main")
	}
	if len(tags) == 0 {
		return plan{}, nil
	}
	if len(tags) > 1 {
		return plan{}, fmt.Errorf("this commit has several version tags: %s", strings.Join(tags, ", "))
	}
	if !ValidateTag(tags[0]) {
		return plan{}, fmt.Errorf("the tag %q must look like v0.1.0 or v0.1.0-rc.1", tags[0])
	}
	p := plan{version: strings.TrimPrefix(tags[0], "v")}
	number, _, preview := strings.Cut(p.version, "-")
	minor := number[:strings.LastIndex(number, ".")]
	if patch != nil && patch[1] != minor {
		return plan{}, fmt.Errorf("%s doesn't belong on the branch %s", tags[0], branch)
	}
	if section(changelog, p.version) == "" {
		return plan{}, fmt.Errorf("CHANGELOG.md has no text below %q", "## ["+p.version+"]")
	}
	p.tags = []string{image + ":" + p.version}
	if !preview {
		p.tags = append(p.tags, image+":"+minor)
		if p.latest = patch == nil; p.latest {
			p.tags = append(p.tags, image+":latest")
		}
	}
	return p, nil
}

// section is the text of a version in the changelog, below a heading such as
// "## [0.1.0]" or "## [0.1.0] - 2026-12-29".
func section(changelog, version string) string {
	heading := "## [" + version + "]"
	var lines []string
	inside := false
	for line := range strings.Lines(changelog) {
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "## ") {
			inside = line == heading || strings.HasPrefix(line, heading+" ")
			continue
		}
		if inside {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
