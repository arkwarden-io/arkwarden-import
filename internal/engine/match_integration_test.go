// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package engine

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
)

// TestGenerateMatchesARepository runs the whole engine against real
// Terraform and the random provider, for a root that matches an existing
// repository: its Terraform bounds, its provider constraint, one main.tf
// and this for the only resource of a type. The verification gate, standards
// included, passes all the same.
func TestGenerateMatchesARepository(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cache := t.TempDir()
	dir := t.TempDir()

	execPath, err := tfrun.TerraformBinary.Find(ctx, "", filepath.Join(cache, "terraform"))
	if err != nil {
		t.Fatal(err)
	}
	latest, err := versions.LatestProviderVersion(ctx, http.DefaultClient, "", "hashicorp/random")
	if err != nil {
		t.Fatal(err)
	}
	// The repository requires ~> <major>.0 of the provider, which admits the newest release.
	p := rootfile.Provider{Name: "random", Source: "hashicorp/random", Version: "~> " + string(rune('0'+latest.Segments()[0])) + ".0"}
	providers, err := rootfile.ProvidersFile(p)
	if err != nil {
		t.Fatal(err)
	}
	style := &rootfile.VersionStyle{Lower: version.Must(version.NewVersion("1.9")), Upper: version.Must(version.NewVersion("2.0"))}
	config := map[string][]byte{rootfile.VersionsFileName: rootfile.VersionsFile(style.Constraint(rootfile.MinimumVersion()), p), rootfile.ProvidersFileName: providers}
	tf, err := tfrun.New(dir, execPath, filepath.Join(cache, "plugins"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	result, err := Generate(ctx, tf, dir, []rootfile.Import{{Type: "random_string", Name: "example", ID: "s3cr3tvalue", File: rootfile.MainFileName}}, Options{
		Config: config, SplitFiles: true, TidyLabels: true, SoleLabel: "this", RequiredStyle: style,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rejected) != 0 {
		t.Errorf("want nothing rejected, got %+v", result.Rejected)
	}
	if !result.Gate.Passed() {
		t.Errorf("the verification gate failed: %+v", result.Gate)
	}
	if c := result.Gate.Named(gate.CheckStandards); !c.Passed {
		t.Errorf("standards failed: %v", c.Details)
	}
	main, err := os.ReadFile(filepath.Join(dir, rootfile.MainFileName))
	if err != nil {
		t.Fatalf("no main.tf: %v", err)
	}
	if !strings.Contains(string(main), `resource "random_string" "this"`) {
		t.Errorf("main.tf has no random_string.this:\n%s", main)
	}
	if _, err := os.Stat(filepath.Join(dir, rootfile.GeneratedFileName)); err == nil {
		t.Error("generated.tf is left beside main.tf")
	}
	versionsTF, err := os.ReadFile(filepath.Join(dir, rootfile.VersionsFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(versionsTF), `required_version = ">= 1.9, < 2.0"`) || !strings.Contains(string(versionsTF), `version = "`+p.Version+`"`) {
		t.Errorf("versions.tf:\n%s", versionsTF)
	}
}
