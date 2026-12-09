// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	goversion "github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
	"github.com/arkwarden-io/arkwarden-import/internal/match"
)

// matchRepo reads a repository of one main.tf.
func matchRepo(t *testing.T, files map[string]string) *match.Match {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := match.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// rootFilesFor are the files of a root generated for AWS provider 6.67
// with Terraform 1.14.
func rootFilesFor(t *testing.T) *rootFiles {
	t.Helper()
	p := rootfile.Provider{Name: "aws", Source: "hashicorp/aws", Version: "~> 6.67"}
	return &rootFiles{
		files:         map[string][]byte{rootfile.VersionsFileName: rootfile.VersionsFile(rootfile.RequiredVersion(rootfile.MinimumVersion()), p)},
		engineVersion: "1.14.0",
		provider:      p,
		version:       goversion.Must(goversion.NewVersion("6.67.0")),
	}
}

func TestRootFilesMatched(t *testing.T) {
	const repoVersions = `terraform {
  required_version = "~> 1.9"
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}
`
	t.Run("the repository's versions", func(t *testing.T) {
		f := rootFilesFor(t)
		f.matched(matchRepo(t, map[string]string{"main.tf": repoVersions}))
		got := string(f.files[rootfile.VersionsFileName])
		if !strings.Contains(got, `required_version = ">= 1.9, < 2.0"`) || !strings.Contains(got, `version = "~> 6.0"`) {
			t.Errorf("versions.tf:\n%s", got)
		}
		if f.provider.Version != "~> 6.0" {
			t.Errorf("provider constraint %q, which the report and the merged roots read", f.provider.Version)
		}
		if f.required == nil || f.required.Constraint(rootfile.MinimumVersion()) != ">= 1.9, < 2.0" {
			t.Errorf("required style %+v, which the engine writes at the end", f.required)
		}
	})
	t.Run("a provider the cap holds back", func(t *testing.T) {
		f := rootFilesFor(t)
		f.capped = true
		f.matched(matchRepo(t, map[string]string{"main.tf": repoVersions}))
		if f.provider.Version != "~> 6.67" {
			t.Errorf("provider constraint %q, want ours", f.provider.Version)
		}
	})
	t.Run("a provider a module holds back", func(t *testing.T) {
		f := rootFilesFor(t)
		f.heldBack = "terraform-aws-modules/vpc/aws 5.0.0 (< 6)"
		f.matched(matchRepo(t, map[string]string{"main.tf": repoVersions}))
		if f.provider.Version != "~> 6.67" {
			t.Errorf("provider constraint %q, want ours: a wider one lets the first init install what the module rules out", f.provider.Version)
		}
	})
	t.Run("a held provider keeps its bound whatever the repository requires", func(t *testing.T) {
		f := rootFilesFor(t)
		f.bound = goversion.Must(goversion.NewVersion("6.75.0"))
		f.matched(matchRepo(t, map[string]string{"main.tf": repoVersions}))
		if want := "~> 6.0, <= 6.75.0"; f.provider.Version != want {
			t.Errorf("provider constraint %q, want %q", f.provider.Version, want)
		}
		if got := string(f.files[rootfile.VersionsFileName]); !strings.Contains(got, `version = "~> 6.0, <= 6.75.0"`) {
			t.Errorf("versions.tf:\n%s", got)
		}
	})
	t.Run("a repository whose versions the roots can't take", func(t *testing.T) {
		f := rootFilesFor(t)
		before := string(f.files[rootfile.VersionsFileName])
		f.matched(matchRepo(t, map[string]string{"main.tf": "terraform {\n  required_version = \">= 1.20\"\n  required_providers {\n    aws = { source = \"hashicorp/aws\", version = \"~> 5.0\" }\n  }\n}\n"}))
		if got := string(f.files[rootfile.VersionsFileName]); got != before || f.required != nil || f.provider.Version != "~> 6.67" {
			t.Errorf("versions.tf changed:\n%s", got)
		}
	})
	t.Run("without a repository", func(t *testing.T) {
		f := rootFilesFor(t)
		before := string(f.files[rootfile.VersionsFileName])
		f.matched(nil)
		if string(f.files[rootfile.VersionsFileName]) != before || f.required != nil {
			t.Error("versions.tf changed")
		}
	})
}

func TestResolveAdaptersMatchesTheRepository(t *testing.T) {
	releasesOf := func(context.Context, string) ([]versions.ModuleRelease, error) {
		var releases []versions.ModuleRelease
		for _, v := range []string{"6.0.0", "5.19.0", "5.8.1"} {
			releases = append(releases, versions.ModuleRelease{Version: goversion.Must(goversion.NewVersion(v))})
		}
		return releases, nil
	}
	list := []adapters.Adapter{{Source: "terraform-aws-modules/vpc/aws", Version: "6.0.0"}}
	m := matchRepo(t, map[string]string{"main.tf": "module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"~> 5.0\"\n}\n"})

	// An untested version is called only with --modules latest-untested.
	used, _, _ := resolveAdapters(t.Context(), releasesOf, list, "hashicorp/aws", false, m)
	if used[0].Version != "6.0.0" {
		t.Errorf("called %s, want the tested 6.0.0: --match alone doesn't call an untested version", used[0].Version)
	}
	if _, unmatched := m.Findings(); len(unmatched) != 1 || !strings.Contains(unmatched[0].Detail, "needs --modules latest-untested") {
		t.Errorf("unmatched %+v, want the untested module version said", unmatched)
	}
	m = matchRepo(t, map[string]string{"main.tf": "module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"~> 5.0\"\n}\n"})
	used, newer, _ := resolveAdapters(t.Context(), releasesOf, list, "hashicorp/aws", true, m)
	if used[0].Version != "5.19.0" {
		t.Errorf("called %s, want 5.19.0, the newest within the repository's ~> 5.0", used[0].Version)
	}
	if len(newer) != 0 {
		t.Errorf("newer %+v: a module called at the repository's version isn't one called below its newest release for want of a test", newer)
	}
	if list[0].Version != "6.0.0" {
		t.Error("the adapter's tested version changed")
	}
	// Within the tested version: nothing changes.
	m = matchRepo(t, map[string]string{"main.tf": "module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \">= 5.0\"\n}\n"})
	if used, _, _ = resolveAdapters(t.Context(), releasesOf, list, "hashicorp/aws", false, m); used[0].Version != "6.0.0" {
		t.Errorf("called %s, want the tested 6.0.0, which the repository's constraint admits", used[0].Version)
	}
}

func TestMatchReport(t *testing.T) {
	if matchReport(nil) != nil {
		t.Error("a run without --match has a match report")
	}
	f := rootFilesFor(t)
	m := matchRepo(t, map[string]string{"main.tf": "terraform {\n  required_version = \">= 1.9, < 2.0\"\n}\n"})
	f.matched(m)
	got := matchReport(m)
	if got.Dir != m.Dir || len(got.Matched) != 1 || got.Matched[0].Aspect != match.AspectRequiredVersion || len(got.Unmatched) != 1 || got.Unmatched[0].Aspect != match.AspectProvider {
		t.Errorf("report %+v", got)
	}
}

// The files of the roots follow the repository's layout, where it has
// one: every resource in main.tf, or a file for each type; else a file for
// each service.
func TestPlaceFollowsTheRepositoryLayout(t *testing.T) {
	resources := func(_ string, types ...string) string {
		var b strings.Builder
		for i, typ := range types {
			fmt.Fprintf(&b, "resource %q \"r%d\" {}\n", typ, i)
		}
		return b.String()
	}
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no repository", nil, "ec2.tf"},
		{"a single file", map[string]string{"main.tf": resources("", "aws_vpc", "aws_subnet", "aws_s3_bucket")}, "main.tf"},
		{"a file for each type", map[string]string{
			"vpc.tf":    resources("", "aws_vpc", "aws_vpc"),
			"subnet.tf": resources("", "aws_subnet", "aws_subnet"),
		}, "instance.tf"},
		{"a layout of its own", map[string]string{
			"network.tf": resources("", "aws_vpc", "aws_subnet", "aws_route_table"),
			"compute.tf": resources("", "aws_instance", "aws_ebs_volume"),
		}, "ec2.tf"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := NewRun()
			if tt.files != nil {
				run.shared.match = matchRepo(t, tt.files)
			}
			c := &callContext{options: Options{Out: "out"}, cat: catalogue.MustBuiltin("aws"), importID: listerID, scope: "aws/1/eu-west-2"}
			layout := callLayout{pattern: DefaultLayout, root: "{out}/{provider}/1/eu-west-2/"}
			p, err := run.place(t.Context(), &rootsProvider{}, c, layout, listing{}, callResources{byService: splitResources(3, "ec2")}, nil)
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, imports := range p.byDir {
				for _, imp := range imports {
					seen++
					if imp.File != tt.want {
						t.Errorf("%s goes in %s, want %s", imp.Name, imp.File, tt.want)
					}
				}
			}
			if seen != 3 {
				t.Errorf("%d imports", seen)
			}
		})
	}
}

// What the roots take of the repository reaches the engine: how the
// Terraform releases are bounded, and what the only resource of a type is
// labelled.
func TestEngineOptionsTakeTheMatch(t *testing.T) {
	m := matchRepo(t, map[string]string{"main.tf": "resource \"aws_vpc\" \"this\" {}\nresource \"aws_s3_bucket\" \"this\" {}\nresource \"aws_sqs_queue\" \"this\" {}\n"})
	style := &rootfile.VersionStyle{Lower: goversion.Must(goversion.NewVersion("1.9")), Upper: goversion.Must(goversion.NewVersion("2.0"))}
	tools := &toolchain{root: &rootFiles{files: map[string][]byte{}, required: style}, match: m}
	c := &callContext{options: Options{}, cat: catalogue.MustBuiltin("aws"), importID: listerID}
	opts := engineOptions(&rootsProvider{}, c, &callListing{}, tools)
	if opts.RequiredStyle != style || opts.SoleLabel != "this" {
		t.Errorf("required %+v, sole label %q", opts.RequiredStyle, opts.SoleLabel)
	}
	tools = &toolchain{root: &rootFiles{files: map[string][]byte{}}}
	if opts = engineOptions(&rootsProvider{}, c, &callListing{}, tools); opts.RequiredStyle != nil || opts.SoleLabel != "" {
		t.Errorf("without a repository: required %+v, sole label %q", opts.RequiredStyle, opts.SoleLabel)
	}
}
