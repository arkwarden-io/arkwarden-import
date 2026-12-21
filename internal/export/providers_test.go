// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

func lockBlock(source, version string) string {
	return fmt.Sprintf("provider %q {\n  version     = %q\n  constraints = \"~> 1.0\"\n  hashes = [\n    \"h1:abc=\",\n  ]\n}\n", source, version)
}

func writeLock(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tfrun.LockFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseLockedProviders(t *testing.T) {
	t.Parallel()
	lock := "# This file is maintained automatically by \"terraform init\".\n\n" +
		lockBlock("registry.terraform.io/hashicorp/aws", "6.12.0") +
		lockBlock("registry.opentofu.org/hashicorp/random", "3.7.2")
	want := []provider{
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.opentofu.org/hashicorp/random", "3.7.2"},
	}
	if got := parseLockedProviders([]byte(lock)); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// What isn't a lock file, or has no literal version, adds nothing.
func TestParseLockedProvidersMalformed(t *testing.T) {
	t.Parallel()
	for name, lock := range map[string]string{
		"garbage":        "provider \"x\" {{{ not hcl",
		"binary":         "\x00\x01\x02",
		"empty":          "",
		"no version":     "provider \"registry.terraform.io/hashicorp/aws\" {\n  constraints = \"~> 6.0\"\n}\n",
		"not a string":   "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = 6\n}\n",
		"reference":      "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = var.v\n}\n",
		"two labels":     "provider \"a\" \"b\" {\n  version = \"1.0.0\"\n}\n",
		"unclosed block": "provider \"registry.terraform.io/hashicorp/aws\" {\n  version = \"6.0.0\"\n",
	} {
		if got := parseLockedProviders([]byte(lock)); len(got) != 0 {
			t.Errorf("%s: got %v, want none", name, got)
		}
	}
}

func TestNormalizeProviders(t *testing.T) {
	t.Parallel()
	got := normalizeProviders([]provider{
		{"registry.terraform.io/hashicorp/random", "3.7.2"},
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.terraform.io/hashicorp/aws", "5.100.0"},
		{"", "1.0.0"},
		{"registry.terraform.io/hashicorp/none", ""},
		{strings.Repeat("s", maxProviderSource+1), "1.0.0"},
		{"registry.terraform.io/hashicorp/long", strings.Repeat("1", maxProviderVersion+1)},
	})
	want := []provider{
		{"registry.terraform.io/hashicorp/aws", "5.100.0"},
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.terraform.io/hashicorp/random", "3.7.2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if normalizeProviders(nil) != nil || normalizeProviders([]provider{{"", ""}}) != nil {
		t.Error("nothing left should be nil")
	}
}

func TestNormalizeProvidersCap(t *testing.T) {
	t.Parallel()
	var many []provider
	for i := maxProviders + 20; i > 0; i-- {
		many = append(many, provider{fmt.Sprintf("registry.terraform.io/acme/p%03d", i), "1.0.0"})
	}
	got := normalizeProviders(many)
	if len(got) != maxProviders {
		t.Fatalf("got %d providers, want %d", len(got), maxProviders)
	}
	if got[0].Source != "registry.terraform.io/acme/p001" || got[maxProviders-1].Source != fmt.Sprintf("registry.terraform.io/acme/p%03d", maxProviders) {
		t.Errorf("the cap keeps the first by source: %v ... %v", got[0], got[maxProviders-1])
	}
}

func TestLockedProvidersReadsEveryRoot(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	writeLock(t, filepath.Join(out, "aws", "123", "eu-west-2"), lockBlock("registry.terraform.io/hashicorp/aws", "6.12.0"))
	writeLock(t, filepath.Join(out, "aws", "123", "us-east-1"), lockBlock("registry.terraform.io/hashicorp/aws", "6.12.0")+lockBlock("registry.terraform.io/hashicorp/azurerm", "5.15.0"))
	writeLock(t, filepath.Join(out, "broken"), "provider {{{")
	// Not roots: Terraform's working directory and the reports.
	writeLock(t, filepath.Join(out, "aws", "123", "eu-west-2", ".terraform", "x"), lockBlock("registry.terraform.io/hashicorp/ignored", "1.0.0"))
	writeLock(t, filepath.Join(out, "_reports"), lockBlock("registry.terraform.io/hashicorp/ignored", "1.0.0"))
	want := []provider{
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.terraform.io/hashicorp/azurerm", "5.15.0"},
	}
	if got := lockedProviders(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestRunProvidersFromLockFiles(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	// No lock file: the field is left out, and the run still exports.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(build(t, Options{Out: out, Document: DocRun}), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["providers"]; ok {
		t.Errorf("providers without a lock file: %s", doc["providers"])
	}
	writeLock(t, filepath.Join(out, "aws", "123456789012", "eu-west-2"), lockBlock("registry.terraform.io/hashicorp/random", "3.7.2")+lockBlock("registry.terraform.io/hashicorp/aws", "6.12.0"))
	var run runDoc
	if err := json.Unmarshal(build(t, Options{Out: out, Document: DocRun}), &run); err != nil {
		t.Fatal(err)
	}
	want := []provider{
		{"registry.terraform.io/hashicorp/aws", "6.12.0"},
		{"registry.terraform.io/hashicorp/random", "3.7.2"},
	}
	if !reflect.DeepEqual(run.Providers, want) {
		t.Errorf("providers: got %v, want %v", run.Providers, want)
	}
	// A malformed lock file never fails the run.
	bad := t.TempDir()
	if err := os.CopyFS(bad, os.DirFS(out)); err != nil {
		t.Fatal(err)
	}
	writeLock(t, filepath.Join(bad, "aws", "123456789012", "eu-west-2"), "provider {{{")
	if got := build(t, Options{Out: bad, Document: DocRun}); strings.Contains(string(got), "providers") {
		t.Errorf("providers from a malformed lock file: %s", got)
	}
}

func TestRunSchemaBoundsProviders(t *testing.T) {
	t.Parallel()
	valid := func(providers string) error {
		doc := `{"schema":"arkwarden-import/run/v1","run_id":"5d3a0cd2-cf7b-570f-ada9-deea7c981db0","command":"drift","outcome":"ok","cloud_accounts":[{"provider":"AWS","account_uid":"123456789012"}],"providers":` + providers + `}`
		var v any
		if err := json.Unmarshal([]byte(doc), &v); err != nil {
			t.Fatal(err)
		}
		content, err := Schema(DocRun)
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := resolveSchema(content)
		if err != nil {
			t.Fatal(err)
		}
		return resolved.Validate(v)
	}
	if err := valid(`[{"source":"registry.terraform.io/hashicorp/aws","version":"6.12.0"}]`); err != nil {
		t.Errorf("valid providers: %v", err)
	}
	for name, providers := range map[string]string{
		"extra field":  `[{"source":"a","version":"1","x":1}]`,
		"no version":   `[{"source":"a"}]`,
		"empty":        `[{"source":"","version":"1"}]`,
		"long source":  `[{"source":"` + strings.Repeat("s", 201) + `","version":"1"}]`,
		"long version": `[{"source":"a","version":"` + strings.Repeat("1", 65) + `"}]`,
		"repeat":       `[{"source":"a","version":"1"},{"source":"a","version":"1"}]`,
		"not array":    `{}`,
	} {
		if valid(providers) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	var many []string
	for i := 0; i < maxProviders+1; i++ {
		many = append(many, fmt.Sprintf(`{"source":"p%d","version":"1"}`, i))
	}
	if valid("["+strings.Join(many, ",")+"]") == nil {
		t.Error("more than the cap accepted")
	}
}
