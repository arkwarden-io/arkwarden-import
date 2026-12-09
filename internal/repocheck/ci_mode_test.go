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
		if len(script) == 0 {
			t.Fatal("no script")
		}
		s, _ := script[0].(string)
		return s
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
