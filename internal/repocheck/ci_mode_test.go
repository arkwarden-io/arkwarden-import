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

// fakeImporter stands in for arkwarden-import, and for the docker run that
// runs it: it logs its arguments.
const fakeImporter = `#!/bin/sh
echo "$*" >> "$(dirname "$0")/log"
`

// A pipeline that runs again finds the roots its last merge request
// added: the GitLab and Azure templates add to them with --incremental
// (mode auto), instead of failing on them, and a plain import only where
// the out directory has none. The mode can also be set.
func TestCITemplatesImportIncrementallyIntoRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	gitlabStep := func(t *testing.T) string {
		doc := readYAML(t, "ci/gitlab/arkwarden-import.gitlab-ci.yml")
		script, _ := field(t, doc, ".arkwarden-import-import", "script").([]any)
		// The entry that runs the import: the others check the branch and open the merge request.
		for _, entry := range script {
			if s, _ := entry.(string); strings.Contains(s, "ARKWARDEN_IMPORT_MODE") {
				return s
			}
		}
		t.Fatal("no import entry in the script")
		return ""
	}
	azureStep := func(t *testing.T) string {
		doc := readYAML(t, azurePipelinesTemplate)
		steps, _ := field(t, doc, "steps").([]any)
		for _, step := range steps {
			m, _ := step.(map[string]any)
			if name, _ := m["displayName"].(string); name == "Import with arkwarden-import" {
				s, _ := m["bash"].(string)
				return s
			}
		}
		t.Fatal("no import step")
		return ""
	}
	for _, tc := range []struct {
		name  string
		step  func(*testing.T) string
		tool  string // the executable the step runs the import with
		mode  string
		roots bool
		want  string // the import's flags
		fails bool
	}{
		{name: "gitlab, first run", step: gitlabStep, tool: "arkwarden-import", mode: "auto", want: "aws --out=out --selection=s.yaml"},
		{name: "gitlab, later run", step: gitlabStep, tool: "arkwarden-import", mode: "auto", roots: true, want: "aws --out=out --incremental --selection=s.yaml"},
		{name: "gitlab, import forced", step: gitlabStep, tool: "arkwarden-import", mode: "import", roots: true, want: "aws --out=out --selection=s.yaml"},
		{name: "gitlab, incremental forced", step: gitlabStep, tool: "arkwarden-import", mode: "incremental", want: "aws --out=out --incremental --selection=s.yaml"},
		{name: "gitlab, unknown mode", step: gitlabStep, tool: "arkwarden-import", mode: "again", fails: true},
		{name: "azure, first run", step: azureStep, tool: "docker", mode: "auto", want: "import aws --out=out --selection=s.yaml"},
		{name: "azure, later run", step: azureStep, tool: "docker", mode: "auto", roots: true, want: "import aws --out=out --incremental --selection=s.yaml"},
		{name: "azure, import forced", step: azureStep, tool: "docker", mode: "import", roots: true, want: "import aws --out=out --selection=s.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, work := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, tc.tool), []byte(fakeImporter), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.roots {
				root := filepath.Join(work, "out", "aws", "1", "eu-west-2")
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "providers.tf"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(t.Context(), "bash", "-c", tc.step(t))
			cmd.Dir = work
			cmd.Env = append(os.Environ(),
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"ARKWARDEN_IMPORT_PROVIDER=aws",
				"ARKWARDEN_IMPORT_OUT=out",
				"ARKWARDEN_IMPORT_ARGS=--selection=s.yaml",
				"ARKWARDEN_IMPORT_MODE="+tc.mode,
				"ARKWARDEN_IMPORT_ALLOW_PARTIAL=false",
				"ARKWARDEN_IMPORT_IMAGE=image",
				"BUILD_SOURCESDIRECTORY="+work,
			)
			out, err := cmd.CombinedOutput()
			if tc.fails {
				if err == nil {
					t.Fatalf("an unknown mode was accepted:\n%s", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("the step failed: %v\n%s", err, out)
			}
			logged, _ := os.ReadFile(filepath.Join(bin, "log"))
			got := strings.TrimSpace(string(logged))
			// docker run names the image, the user and the mount before the
			// import's own arguments.
			if i := strings.Index(got, " image "); i >= 0 {
				got = got[i+len(" image "):]
			}
			if got != tc.want {
				t.Errorf("ran %q, want %q", got, tc.want)
			}
		})
	}
}

// The GitLab template and install.sh refuse a version that is not a
// release tag, and the GitLab merge request job a branch that is not a
// branch name or is the default branch, before they download or push
// anything.
func TestCITemplatesRefuseUnsafeInputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	doc := readYAML(t, "ci/gitlab/arkwarden-import.gitlab-ci.yml")
	entry := func(t *testing.T, section, marker string) string {
		list, _ := field(t, doc, section, map[string]string{".arkwarden-import": "before_script", ".arkwarden-import-import": "script"}[section]).([]any)
		for _, e := range list {
			if s, _ := e.(string); strings.Contains(s, marker) {
				return s
			}
		}
		t.Fatalf("no %q entry in %s", marker, section)
		return ""
	}
	run := func(t *testing.T, script string, env ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	versionCheck := entry(t, ".arkwarden-import", "must look like")
	branchCheck := entry(t, ".arkwarden-import-import", "check-ref-format")
	placeCheck := entry(t, ".arkwarden-import", "must be aws, azure or google")
	argsCheck := entry(t, ".arkwarden-import-import", "takes flags written as")
	installer := filepath.Join("..", "..", "install.sh")

	for _, tc := range []struct {
		name, provider, out string
		ok                  bool
	}{
		{"the template default", "aws", "infrastructure", true},
		{"a nested directory", "google", "infra/live_1.x", true},
		{"the repository", "azure", ".", true},
		{"no provider", "", "infrastructure", false},
		{"another provider", "aws --all", "infrastructure", false},
		{"no directory", "aws", "", false},
		{"an absolute path", "aws", "/etc", false},
		{"a parent", "aws", "..", false},
		{"a path through a parent", "aws", "infra/../../x", false},
		{"an option", "aws", "--force", false},
		{"a space", "aws", "a b", false},
		{"a second line", "aws", "a\nb", false},
	} {
		t.Run("gitlab provider and out, "+tc.name, func(t *testing.T) {
			out, err := run(t, placeCheck, "ARKWARDEN_IMPORT_PROVIDER="+tc.provider, "ARKWARDEN_IMPORT_OUT="+tc.out)
			if tc.ok != (err == nil) {
				t.Errorf("provider %q, out %q: err = %v, want accepted = %v\n%s", tc.provider, tc.out, err, tc.ok, out)
			}
		})
	}

	for _, tc := range []struct {
		name, args string
		ok         bool
	}{
		{"none", "", true},
		{"the documented example", "--services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml", true},
		{"a glob and a switch", "--services=* --all", true},
		{"one flag a line", "--all\n--engine=tofu\n", true},
		{"the directory", "--all --out=/tmp/x", false},
		{"the directory as two words", "--out /tmp/x", false},
		{"the directory's short flag", "-o=/tmp/x", false},
		{"a program to run", "--terraform-path=./x", false},
		{"a word that is no flag", "--all extra", false},
		{"the end of the flags", "--all -- x", false},
		{"a flag with other characters", "--all;id", false},
	} {
		t.Run("gitlab args, "+tc.name, func(t *testing.T) {
			out, err := run(t, argsCheck, "ARKWARDEN_IMPORT_ARGS="+tc.args)
			if tc.ok != (err == nil) {
				t.Errorf("args %q: err = %v, want accepted = %v\n%s", tc.args, err, tc.ok, out)
			}
		})
	}

	for _, tc := range []struct {
		name    string
		version string
		ok      bool
	}{
		{"release", "v1.2.3", true},
		{"prerelease", "v1.2.3-rc.1", true},
		{"no v", "1.2.3", false},
		{"a branch", "main", false},
		{"a path", "v1.2.3/../../x", false},
		{"a query", "v1.2.3?x=1", false},
		{"a second line", "v1.2.3\nv1.2.4", false},
		{"trailing text", "v1.2.3 ", false},
	} {
		t.Run("gitlab version, "+tc.name, func(t *testing.T) {
			out, err := run(t, versionCheck, "ARKWARDEN_IMPORT_VERSION="+tc.version)
			if tc.ok != (err == nil) {
				t.Errorf("version %q: err = %v, want accepted = %v\n%s", tc.version, err, tc.ok, out)
			}
		})
		// install.sh adds a missing v itself.
		if tc.ok || tc.name == "no v" {
			continue
		}
		t.Run("install.sh version, "+tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", installer)
			cmd.Env = append(os.Environ(), "ARKWARDEN_IMPORT_CLOUD=aws", "ARKWARDEN_IMPORT_VERSION="+tc.version, "ARKWARDEN_IMPORT_BASE_URL=http://127.0.0.1:1")
			got, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(got), "the version must look like v1.2.3") {
				t.Errorf("install.sh accepted version %q: %v\n%s", tc.version, err, got)
			}
		})
	}

	repo, outside := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	for _, file := range []string{filepath.Join(repo, "committed.yaml"), filepath.Join(repo, "new.yaml"), outside} {
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "committed.yaml"}} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, tc := range []struct {
		name, args string
		ok         bool
	}{
		{"committed", "--all --config=committed.yaml", true},
		{"not committed", "--config=new.yaml", false},
		{"outside the repository", "--config=" + outside, false},
		{"a pattern", "--config=*.yaml", false},
		{"as two words", "--config committed.yaml", false},
		{"empty", "--config=", false},
	} {
		t.Run("gitlab config, "+tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "-c", argsCheck)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "ARKWARDEN_IMPORT_ARGS="+tc.args)
			out, err := cmd.CombinedOutput()
			if tc.ok != (err == nil) {
				t.Errorf("args %q: err = %v, want accepted = %v\n%s", tc.args, err, tc.ok, out)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		branch string
		ok     bool
	}{
		{"the template default", "arkwarden-import/import", true},
		{"a plain name", "import-2026", true},
		{"the default branch", "main", false},
		{"empty", "", false},
		{"an option", "--force", false},
		{"a leading dash", "-x", false},
		{"two dots", "a..b", false},
		{"a space", "a b", false},
		{"a trailing slash", "a/", false},
		{"a lock suffix", "a.lock", false},
		{"a colon", "a:b", false},
	} {
		t.Run("gitlab branch, "+tc.name, func(t *testing.T) {
			out, err := run(t, branchCheck, "ARKWARDEN_IMPORT_MR_BRANCH="+tc.branch, "CI_DEFAULT_BRANCH=main")
			if tc.ok != (err == nil) {
				t.Errorf("branch %q: err = %v, want accepted = %v\n%s", tc.branch, err, tc.ok, out)
			}
		})
	}
}
