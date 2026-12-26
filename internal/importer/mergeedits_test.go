// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// A merged root changed by hand since it was merged isn't merged again
// over the changes, but with --regenerate, which names what it overwrote.
func TestMergeStackKeepsHandEdits(t *testing.T) {
	values := filepath.Join("vars", "dev", "terraform.tfvars")
	for name, tc := range map[string]struct {
		file               string
		incremental, again bool // again: with nothing new
		resume, regenerate bool
	}{
		"incremental":              {file: "main.tf", incremental: true},
		"incremental, values":      {file: values, incremental: true},
		"resume":                   {file: "main.tf", resume: true},
		"resume, nothing new":      {file: values, resume: true, again: true},
		"import of an environment": {file: "main.tf"},
		"regenerate":               {file: values, regenerate: true},
	} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			f := &fakeEngine{mergedFiles: []string{"main.tf", "vars/dev/terraform.tfvars"}}
			p, stack, members := stackMembers(t, out, f, "dev", "prod")
			if err := p.mergeStack(t.Context(), stack, members); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(stack, tc.file), "# mine\n")
			for i, m := range members {
				if tc.again {
					members[i].premerged = true
					continue
				}
				writeRootFiles(t, m.dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n"})
				members[i].fingerprint += "-again"
				if tc.incremental {
					members[i].isolated = []string{"fake_thing.new"}
				}
			}
			p.incremental, p.resume, p.regenerate = tc.incremental, tc.resume, tc.regenerate
			p.report = &report.Report{}
			p.fail = p.report.AddFailure
			if err := p.mergeStack(t.Context(), stack, members); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(filepath.Join(stack, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			named := filepath.ToSlash(tc.file)
			warnings := strings.Join(p.report.Warnings, "\n")
			switch {
			case tc.regenerate:
				if string(content) == "# mine\n" || !strings.Contains(warnings, "overwrote") || !strings.Contains(warnings, named) {
					t.Errorf("content %q, warnings %q, want it overwritten and named", content, warnings)
				}
			case string(content) != "# mine\n":
				t.Errorf("the hand edit is gone: %q", content)
			case tc.again:
				if len(p.report.Failures) != 0 || !strings.Contains(warnings, named) {
					t.Errorf("failures %v, warnings %q, want it kept and named", p.report.Failures, warnings)
				}
			default:
				if got := strings.Join(p.report.Failures, "\n"); !strings.Contains(got, named) || !strings.Contains(got, "--regenerate") {
					t.Errorf("failures %q, want one naming %s and --regenerate", got, named)
				}
			}
		})
	}
}

// A file of the user's own that merging again would write over keeps the
// merged root as it was; one it leaves alone doesn't.
func TestMergeStackKeepsAddedFiles(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		kept bool
	}{
		"written over": {file: "network.tf", kept: true},
		"left alone":   {file: "mine.tf"},
	} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			f := &fakeEngine{}
			p, stack, members := stackMembers(t, out, f, "dev", "prod")
			if err := p.mergeStack(t.Context(), stack, members); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(stack, tc.file), "# mine\n")
			for i, m := range members {
				writeRootFiles(t, m.dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n"})
				members[i].fingerprint += "-again"
			}
			f.mergedFiles = []string{"main.tf", "network.tf"}
			p.report = &report.Report{}
			p.fail = p.report.AddFailure
			if err := p.mergeStack(t.Context(), stack, members); err != nil {
				t.Fatal(err)
			}
			if content, err := os.ReadFile(filepath.Join(stack, tc.file)); err != nil || string(content) != "# mine\n" {
				t.Errorf("the file is gone: %q, %v", content, err)
			}
			if got := strings.Join(p.report.Failures, "\n"); strings.Contains(got, tc.file) != tc.kept || (len(p.report.Failures) > 0) != tc.kept {
				t.Errorf("failures %q", got)
			}
		})
	}
}
