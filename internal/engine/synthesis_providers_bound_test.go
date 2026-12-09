// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdbound"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// withHoldBound replaces what looks up the bound of a HashiCorp provider
// the hold list lacks. Tests that do are not parallel.
func withHoldBound(t *testing.T, bound string, err error) {
	t.Helper()
	old := holdbound.Lookup
	t.Cleanup(func() { holdbound.Lookup = old })
	holdbound.Lookup = func(context.Context, string) (*version.Version, error) {
		if err != nil {
			return nil, err
		}
		return version.Must(version.NewVersion(bound)), nil
	}
}

const versionsWithout = "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 6.0\"\n    }\n  }\n}\n"

func boundTestRoot(t *testing.T, versions string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	writeConfig(t, dir, rootfile.VersionsFileName, versions)
	writeConfig(t, dir, rootfile.ProvidersFileName, "provider \"aws\" {\n  region = \"eu-west-2\"\n}\n")
	return dir
}

// While the hold is on, a HashiCorp provider that is added without a
// version gets an upper bound before init chooses its release, so init
// can't download a held one; no other provider, and none with the hold
// lifted, gets one.
func TestRequireProvidersBoundsHashiCorpProviders(t *testing.T) {
	for name, tc := range map[string]struct {
		source  string
		policy  holdlist.Policy
		bound   string // what the registry lookup returns
		boundOf error
		want    string
		wantErr string
	}{
		"in the hold list":      {source: "hashicorp/google-beta", policy: holdlist.Default(), want: `version = "<= 8.12.0"`},
		"on another registry":   {source: "registry.terraform.io/hashicorp/google", policy: holdlist.Default(), want: `version = "<= 8.12.0"`},
		"not in the hold list":  {source: "hashicorp/random", policy: holdlist.Default(), bound: "3.7.0", want: `version = "<= 3.7.0"`},
		"not HashiCorp":         {source: "Azure/azapi", policy: holdlist.Default(), want: `source = "Azure/azapi" }`},
		"hold lifted":           {source: "hashicorp/google-beta", policy: holdlist.Policy{Lifted: true}, want: `source = "hashicorp/google-beta" }`},
		"hold lifted, no table": {source: "hashicorp/random", policy: holdlist.Policy{Lifted: true}, want: `source = "hashicorp/random" }`},
		"unverifiable":          {source: "hashicorp/random", policy: holdlist.Default(), boundOf: errors.New("registry down"), wantErr: "registry down"},
	} {
		t.Run(name, func(t *testing.T) {
			withHoldBound(t, tc.bound, tc.boundOf)
			dir := boundTestRoot(t, versionsWithout)
			ws := rootWorkspace(t, dir)
			configured := map[string]rootfile.Provider{"extra": {Name: "extra", Source: tc.source}}
			ctx := holdlist.WithPolicy(t.Context(), tc.policy)
			err := requireProviders(ctx, ws, []string{"extra"}, configured)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			flushed(t, ws)
			got := squashed(readFile(t, dir, rootfile.VersionsFileName))
			if !strings.Contains(got, squashed(tc.want)) {
				t.Errorf("versions.tf lacks %q:\n%s", tc.want, got)
			}
			if strings.Contains(tc.want, "version =") != strings.Contains(strings.SplitN(got, "extra", 2)[1], "version =") {
				t.Errorf("versions.tf:\n%s", got)
			}
		})
	}
}

// After init, the pin replaces the bound requireProviders wrote, as it
// pins a provider with no version; a version a person wrote, even an upper
// bound, is left alone.
func TestPinModuleProvidersReplacesTheBound(t *testing.T) {
	configured := func(source string) map[string]rootfile.Provider {
		return map[string]rootfile.Provider{"extra": {Name: "extra", Source: source}}
	}
	for name, tc := range map[string]struct {
		source  string
		version string // what versions.tf has for it
		locked  string
		bound   string
		want    string
	}{
		"the bound is replaced":     {"hashicorp/google-beta", `"<= 8.12.0"`, "8.6.0", "", `version = "~> 8.6, <= 8.12.0"`},
		"no version at all":         {"hashicorp/google-beta", "", "8.6.0", "", `version = "~> 8.6, <= 8.12.0"`},
		"locked above the table":    {"hashicorp/google-beta", `"<= 8.12.0"`, "8.13.0", "", `version = "~> 8.13, <= 8.13.0"`},
		"not in the hold list":      {"hashicorp/random", `"<= 3.7.0"`, "3.6.2", "3.7.0", `version = "~> 3.6, <= 3.6.2"`},
		"a person's upper bound":    {"hashicorp/google-beta", `"<= 8.10.0"`, "8.6.0", "", `version = "<= 8.10.0"`},
		"a person's range":          {"hashicorp/google-beta", `"~> 8.0"`, "8.6.0", "", `version = "~> 8.0"`},
		"a bound, not HashiCorp's":  {"Azure/azapi", `"<= 2.13.0"`, "2.9.0", "", `version = "<= 2.13.0"`},
		"not HashiCorp, no version": {"Azure/azapi", "", "2.9.0", "", `version = "~> 2.9"`},
	} {
		t.Run(name, func(t *testing.T) {
			withHoldBound(t, tc.bound, nil)
			requirement := "source = \"" + tc.source + "\""
			if tc.version != "" {
				requirement += "\n      version = " + tc.version
			}
			dir := boundTestRoot(t, "terraform {\n  required_providers {\n    extra = {\n      "+requirement+"\n    }\n  }\n}\n")
			writeConfig(t, dir, tfrun.LockFileName, fmt.Sprintf("provider \"registry.terraform.io/%s\" {\n  version = \"%s\"\n}\n", tc.source, tc.locked))
			ws := rootWorkspace(t, dir)
			if err := pinModuleProviders(t.Context(), ws, configured(tc.source)); err != nil {
				t.Fatal(err)
			}
			flushed(t, ws)
			if got := squashed(readFile(t, dir, rootfile.VersionsFileName)); !strings.Contains(got, squashed(tc.want)) {
				t.Errorf("versions.tf lacks %q:\n%s", tc.want, got)
			}
		})
	}
}

// Before init, under the hold, every requirement of a HashiCorp provider
// that has no version gets the upper bound, whoever wrote it: a root's own
// versions.tf, any other file of it, or the shorthand's implied source. One
// that can't be edited as a literal object stops the run, as init would
// choose its release unbounded.
func TestRequireProvidersBoundsExistingRequirements(t *testing.T) {
	const beta = `"hashicorp/google-beta"`
	required := func(entries string) string {
		return "terraform {\n  required_providers {\n    aws = {\n      source  = \"hashicorp/aws\"\n      version = \"~> 6.0\"\n    }\n" + entries + "  }\n}\n"
	}
	for name, tc := range map[string]struct {
		entries  string
		policy   holdlist.Policy
		want     string // in versions.tf, squashed
		wantNot  string
		wantAlso string
		wantErr  string
	}{
		"literal without a version":        {entries: "extra = { source = " + beta + " }\n", policy: holdlist.Default(), want: `extra = { version = "<= 8.12.0", source = "hashicorp/google-beta" }`},
		"implied source":                   {entries: "random = {}\n", policy: holdlist.Default(), want: `random = { version = "<= 3.7.0", }`},
		"a person's version":               {entries: "extra = { source = " + beta + ", version = \"~> 8.0\" }\n", policy: holdlist.Default(), want: `extra = { source = "hashicorp/google-beta", version = "~> 8.0, <= 8.12.0" }`},
		"a person's bound":                 {entries: "extra = { source = " + beta + ", version = \"<= 8.10.0\" }\n", policy: holdlist.Default(), want: `version = "<= 8.10.0" }`, wantNot: "8.12.0"},
		"the shorthand":                    {entries: "extra = \"~> 3.0\"\n", policy: holdlist.Default(), want: `extra = "~> 3.0, <= 3.7.0"`},
		"an impossible constraint":         {entries: "extra = \"~> 8.0\"\n", policy: holdlist.Default(), wantErr: "--lift-hashicorp-hold"},
		"not HashiCorp":                    {entries: "extra = { source = \"Azure/azapi\" }\n", policy: holdlist.Default(), want: `extra = { source = "Azure/azapi" }`, wantNot: "3.7.0"},
		"hold lifted":                      {entries: "extra = { source = " + beta + " }\n", policy: holdlist.Policy{Lifted: true}, want: `extra = { source = "hashicorp/google-beta" }`, wantNot: "<="},
		"aliases, HashiCorp":               {entries: "extra = {\n source = " + beta + "\n configuration_aliases = [google-beta.west]\n }\n", policy: holdlist.Default(), want: `source = "hashicorp/google-beta" configuration_aliases = [google-beta.west]`, wantAlso: `version = "<= 8.12.0"`},
		"aliases, not HashiCorp":           {entries: "extra = {\n source = \"Azure/azapi\"\n configuration_aliases = [azapi.west]\n }\n", policy: holdlist.Default(), want: `source = "Azure/azapi"`, wantNot: "<= 8"},
		"a source from a variable":         {entries: "extra = { source = var.source }\n", policy: holdlist.Default(), wantErr: "--lift-hashicorp-hold"},
		"not an object":                    {entries: "extra = local.provider\n", policy: holdlist.Default(), wantErr: "extra"},
		"not an object, lifted":            {entries: "extra = local.provider\n", policy: holdlist.Policy{Lifted: true}, want: `extra = local.provider`},
		"a source from a variable, lifted": {entries: "extra = { source = var.source }\n", policy: holdlist.Policy{Lifted: true}, want: `source = var.source`},
	} {
		t.Run(name, func(t *testing.T) {
			withHoldBound(t, "3.7.0", nil)
			dir := boundTestRoot(t, required(tc.entries))
			ws := rootWorkspace(t, dir)
			err := requireProviders(holdlist.WithPolicy(t.Context(), tc.policy), ws, nil, nil)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			flushed(t, ws)
			got := squashed(readFile(t, dir, rootfile.VersionsFileName))
			if !strings.Contains(got, squashed(tc.want)) {
				t.Errorf("versions.tf lacks %q:\n%s", tc.want, got)
			}
			if tc.wantAlso != "" && !strings.Contains(got, squashed(tc.wantAlso)) {
				t.Errorf("versions.tf lacks %q:\n%s", tc.wantAlso, got)
			}
			if tc.wantNot != "" && strings.Contains(got, tc.wantNot) {
				t.Errorf("versions.tf has %q:\n%s", tc.wantNot, got)
			}
		})
	}
}

// A file other than versions.tf, and a provider the hold list lacks whose
// release dates can't be read, are covered alike.
func TestRequireProvidersBoundsRequirementsOfAnyFile(t *testing.T) {
	const main = "terraform {\n  required_providers {\n    extra = { source = \"hashicorp/random\" }\n  }\n}\n"
	withHoldBound(t, "3.7.0", nil)
	dir := boundTestRoot(t, versionsWithout)
	writeConfig(t, dir, "main.tf", main)
	ws := rootWorkspace(t, dir)
	if err := requireProviders(t.Context(), ws, nil, nil); err != nil {
		t.Fatal(err)
	}
	flushed(t, ws)
	if got := squashed(readFile(t, dir, "main.tf")); !strings.Contains(got, `version = "<= 3.7.0"`) {
		t.Errorf("main.tf:\n%s", got)
	}

	withHoldBound(t, "", errors.New("registry down"))
	dir = boundTestRoot(t, versionsWithout)
	writeConfig(t, dir, "main.tf", main)
	if err := requireProviders(t.Context(), rootWorkspace(t, dir), nil, nil); err == nil || !strings.Contains(err.Error(), "registry down") {
		t.Errorf("error %v, want the registry's", err)
	}
}
