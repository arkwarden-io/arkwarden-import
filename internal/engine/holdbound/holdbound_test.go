// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdbound

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

func withLookup(t *testing.T, bound string, err error) {
	t.Helper()
	old := Lookup
	t.Cleanup(func() { Lookup = old })
	Lookup = func(context.Context, string) (*version.Version, error) {
		if err != nil {
			return nil, err
		}
		return version.Must(version.NewVersion(bound)), nil
	}
}

func writeRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The bound goes into the object's tokens: a requirement with
// configuration_aliases, which is normal multi-region Terraform, comes back
// as it was written but for the line that was inserted, and still parses.
func TestAliasedRequirementsRoundTrip(t *testing.T) {
	inserted := regexp.MustCompile(`(?m)^[ \t]*version\s*=\s*"<= 8\.12\.0",\n`)
	for name, tc := range map[string]string{
		"several lines": "terraform {\n  required_providers {\n    google-beta = {\n      source                = \"hashicorp/google-beta\"\n      configuration_aliases = [google-beta.west, google-beta.east]\n    }\n  }\n}\n",
		"comments":      "terraform {\n  required_providers {\n    # the beta provider, for the west region\n    google-beta = { # the object\n      source                = \"hashicorp/google-beta\" # from HashiCorp\n      configuration_aliases = [google-beta.west]\n    }\n  }\n}\n",
		"alias first":   "terraform {\n  required_providers {\n    google-beta = {\n      configuration_aliases = [google-beta.west]\n      source                = \"hashicorp/google-beta\"\n    }\n  }\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := writeRoot(t, map[string]string{"versions.tf": tc})
			release, err := Dir(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			release()
			got := read(t, dir, "versions.tf")
			if !inserted.MatchString(got) {
				t.Fatalf("no bound inserted:\n%s", got)
			}
			if rest := inserted.ReplaceAllString(got, ""); rest != tc {
				t.Errorf("changed more than the inserted line:\n%s\nwas:\n%s", rest, tc)
			}
			if _, err := hclfile.Load(filepath.Join(dir, "versions.tf")); err != nil {
				t.Errorf("does not parse: %v", err)
			}
			// Bounding it again changes nothing.
			release, err = Dir(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			release()
			if again := read(t, dir, "versions.tf"); again != got {
				t.Errorf("a second pass changed it:\n%s", again)
			}
		})
	}

	// On one line the item needs the comma to end it.
	dir := writeRoot(t, map[string]string{"versions.tf": "terraform {\n  required_providers {\n    g = { source = \"hashicorp/google-beta\", configuration_aliases = [google-beta.west] }\n    e = {}\n  }\n}\n"})
	withLookup(t, "3.7.0", nil)
	release, err := Dir(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	release()
	got := read(t, dir, "versions.tf")
	if _, err := hclfile.Load(filepath.Join(dir, "versions.tf")); err != nil || !strings.Contains(got, "configuration_aliases = [google-beta.west]") || strings.Count(got, `version`) != 2 {
		t.Errorf("one line (%v):\n%s", err, got)
	}
}

// rootInit is the Terraform of a directory whose init records what its files
// said when it ran.
type rootInit struct {
	dir  string
	seen *[]string
}

func (r rootInit) WorkingDir() string { return r.dir }

func (r rootInit) Init(context.Context, ...tfexec.InitOption) error {
	*r.seen = append(*r.seen, readFile(r.dir, "main.tf")+readFile(r.dir, tfrun.HoldOverrideFile))
	return nil
}

// The pre-init step of tfrun.Init is this package's: an init in a directory
// sees its requirements bounded, by an override file that is gone after it,
// and one whose requirement can't be bounded doesn't run.
func TestInitSeesBoundedFiles(t *testing.T) {
	const aliased = "terraform {\n  required_providers {\n    google-beta = {\n      source = \"hashicorp/google-beta\"\n      configuration_aliases = [google-beta.west]\n    }\n  }\n}\n"
	for name, tc := range map[string]struct {
		main    string
		policy  holdlist.Policy
		want    string
		wantErr string
	}{
		"unversioned":   {aliased, holdlist.Default(), `"<= 8.12.0"`, ""},
		"versioned":     {"terraform {\n  required_providers {\n    google-beta = { source = \"hashicorp/google-beta\", version = \"~> 8.0\" }\n  }\n}\n", holdlist.Default(), `version = "~> 8.0, <= 8.12.0"`, ""},
		"hold lifted":   {aliased, holdlist.Policy{Lifted: true}, `configuration_aliases`, ""},
		"not an object": {"terraform {\n  required_providers {\n    google-beta = local.p\n  }\n}\n", holdlist.Default(), "", "--lift-hashicorp-hold"},
		"not a literal": {"terraform {\n  required_providers {\n    google-beta = {\n      source = var.s\n    }\n  }\n}\n", holdlist.Default(), "", "--lift-hashicorp-hold"},
		"unverifiable":  {"terraform {\n  required_providers {\n    random = {}\n  }\n}\n", holdlist.Default(), "", "registry down"},
	} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "", errors.New("registry down"))
			dir := writeRoot(t, map[string]string{"main.tf": tc.main})
			var seen []string
			err := tfrun.Init(holdlist.WithPolicy(t.Context(), tc.policy), rootInit{dir, &seen})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(seen) != 0 {
					t.Fatalf("error %v, inits %d, want an error with %q and no init", err, len(seen), tc.wantErr)
				}
				return
			}
			if err != nil || len(seen) != 1 || !strings.Contains(seen[0], tc.want) {
				t.Fatalf("error %v, files at init %v, want %q", err, seen, tc.want)
			}
			if tc.policy.Lifted && strings.Contains(seen[0], "<=") {
				t.Errorf("bounded with the hold lifted:\n%s", seen[0])
			}
			if _, err := os.Stat(filepath.Join(dir, tfrun.HoldOverrideFile)); err == nil {
				t.Error("the override is left after the init")
			}
			if after := read(t, dir, "main.tf"); name == "versioned" && after != tc.main {
				t.Errorf("a person's constraint was rewritten:\n%s", after)
			}
		})
	}
}

func readFile(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return string(b)
}
