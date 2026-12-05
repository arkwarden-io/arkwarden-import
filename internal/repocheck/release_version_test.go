// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	releaseVersionScript = ".github/scripts/release-version.sh"
	releaseWorkflow      = ".github/workflows/release.yml"
)

// fakeTagsGH answers the tag listing release-version.sh asks for with the
// refs in the file "tags" of its directory, or fails when there is none.
const fakeTagsGH = `#!/usr/bin/env bash
dir=$(dirname "$0")
case "$*" in
  *git/matching-refs/tags/v*) [ -f "$dir/tags" ] && cat "$dir/tags" || exit 1 ;;
  *) echo "unexpected call: $*" >&2; exit 2 ;;
esac
`

// runReleaseVersion runs the script for a version on a ref, with the given
// tags in the repository ("" for none, and ok false for a tag list that
// can't be read), and returns whether it passed and what it said.
func runReleaseVersion(t *testing.T, version, ref string, tags []string, ok bool) (bool, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeTagsGH), 0o755); err != nil {
		t.Fatal(err)
	}
	if ok {
		var refs strings.Builder
		for _, tag := range tags {
			refs.WriteString("refs/tags/" + tag + "\n")
		}
		if err := os.WriteFile(filepath.Join(bin, "tags"), []byte(refs.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "bash", filepath.Join("..", "..", filepath.FromSlash(releaseVersionScript)))
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"VERSION="+version, "REF="+ref, "GH_REPO=example/repo", "GH_TOKEN=x",
	)
	out, err := cmd.CombinedOutput()
	return err == nil, string(out)
}

func TestReleaseVersionOrder(t *testing.T) {
	const main = "refs/heads/main"
	tests := []struct {
		name    string
		version string
		ref     string
		tags    []string
		pass    bool
	}{
		{"first release", "v0.1.0", main, nil, true},
		{"next patch", "v0.1.1", main, []string{"v0.1.0"}, true},
		{"next minor", "v0.2.0", main, []string{"v0.1.9", "v0.1.0"}, true},
		{"numeric, not text, order", "v0.10.0", main, []string{"v0.9.0"}, true},
		{"release above its candidate", "v0.2.0", main, []string{"v0.2.0-rc.2", "v0.1.0"}, true},
		{"next candidate", "v0.2.0-rc.10", main, []string{"v0.2.0-rc.9"}, true},
		{"alphanumeric above numeric identifier", "v0.2.0-rc", main, []string{"v0.2.0-1"}, true},
		{"longer prerelease above its prefix", "v0.2.0-rc.1.1", main, []string{"v0.2.0-rc.1"}, true},
		{"non-version tags don't count", "v0.1.0", main, []string{"v9", "v1.2", "vnext"}, true},
		{"tag exists", "v0.1.0", main, []string{"v0.1.0"}, false},
		{"older than the latest", "v0.1.5", main, []string{"v0.2.0", "v0.1.0"}, false},
		{"older than a candidate's release", "v0.1.0", main, []string{"v0.2.0-rc.1"}, false},
		{"candidate below its release", "v0.2.0-rc.1", main, []string{"v0.2.0"}, false},
		{"candidate below a later candidate", "v0.2.0-rc.2", main, []string{"v0.2.0-rc.10"}, false},
		{"numeric identifier below alphanumeric", "v0.2.0-1", main, []string{"v0.2.0-rc"}, false},
		{"prefix of a longer prerelease", "v0.2.0-rc.1", main, []string{"v0.2.0-rc.1.1"}, false},
		{"not from main", "v0.2.0", "refs/heads/feature", []string{"v0.1.0"}, false},
		{"from a tag", "v0.2.0", "refs/tags/v0.1.0", nil, false},
		{"not a version", "0.2.0", main, nil, false},
		{"build metadata", "v0.2.0+build", main, nil, false},
		{"trailing text", "v0.2.0 ", main, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, out := runReleaseVersion(t, tt.version, tt.ref, tt.tags, true)
			if got != tt.pass {
				t.Errorf("passed = %v, want %v; output:\n%s", got, tt.pass, out)
			}
		})
	}
}

// A tag list that can't be read stops the release rather than passing it.
func TestReleaseVersionFailsClosedWithoutTags(t *testing.T) {
	if got, out := runReleaseVersion(t, "v0.1.0", "refs/heads/main", nil, false); got {
		t.Errorf("must fail when the tags can't be listed; output:\n%s", out)
	}
}

// Every path to the release job, with or without the unchecked input, goes
// through the guard, and the release job checks the version itself right
// before it tags.
func TestReleaseWorkflowGuardsEveryPath(t *testing.T) {
	doc := readYAML(t, releaseWorkflow)
	jobs := field(t, doc, "jobs")
	needs := func(job string) []string {
		var out []string
		switch n := field(t, jobs, job, "needs").(type) {
		case string:
			out = append(out, n)
		case []any:
			for _, v := range n {
				out = append(out, v.(string))
			}
		}
		return out
	}
	contains := func(list []string, want string) bool {
		for _, s := range list {
			if s == want {
				return true
			}
		}
		return false
	}
	for _, job := range []string{"checks", "test", "release"} {
		if !contains(needs(job), "guard") {
			t.Errorf("job %s must need the guard job, needs %v", job, needs(job))
		}
	}
	if cond, _ := field(t, jobs, "release", "if").(string); !strings.Contains(cond, "needs.guard.result == 'success'") {
		t.Errorf("the release job must require the guard to have succeeded, if: %s", cond)
	}
	if cond, _ := field(t, jobs, "test", "if").(string); !strings.Contains(cond, "needs.guard.result == 'success'") {
		t.Errorf("the test job must require the guard to have succeeded, if: %s", cond)
	}
	if env, _ := field(t, jobs, "release", "environment").(string); env != "release" {
		t.Errorf("the release job's environment = %q, want release", env)
	}
	steps, _ := field(t, jobs, "release", "steps").([]any)
	var checked bool
	for _, s := range steps {
		step, _ := s.(map[string]any)
		run, _ := step["run"].(string)
		name, _ := step["name"].(string)
		if strings.Contains(run, "release-version.sh") {
			checked = true
		}
		if name == "Tag" && !checked {
			t.Error("the release job must check the version before its Tag step")
		}
	}
	if !checked {
		t.Error("the release job never runs release-version.sh")
	}
}
