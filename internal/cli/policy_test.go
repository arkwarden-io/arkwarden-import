// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
)

// The configuration file sets --policy as a list, each item a directory.
func TestPolicyFromConfig(t *testing.T) {
	config := writeConfig(t, "version: 1\nsettings:\n  policy: [policies/org, policies/team]\n")
	var got importer.Options
	cmd := fakeProviderCommand(func(o importer.Options) error { got = o; return nil })
	cmd.SetArgs([]string{"--config", config})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"policies/org", "policies/team"}; !slices.Equal(got.Policies, want) {
		t.Errorf("policies %v, want %v", got.Policies, want)
	}
}

// import, verify and discover fail before anything else when --policy asks
// for a check conftest isn't installed to make: import and verify run the
// gate with it, discover judges the selection file.
func TestPolicyWithoutConftest(t *testing.T) {
	policy := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	t.Setenv("PATH", t.TempDir())
	const want = "--policy: checking the roots against policies needs conftest on PATH"
	const wantDiscover = "--policy: judging the selection file's entries against policies needs conftest on PATH"

	cmd := NewCmdRoot()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"verify", "--policy=" + policy, out})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("verify: got %v, want %q", err, want)
	}

	var name string
	for _, n := range providers.Names() {
		name = n
	}
	if name == "" {
		t.Skip("no provider is built in")
	}
	// What else the commands need isn't checked before --policy.
	if err := CheckRun(t.Context(), []string{"import", name, "--services=x", "--all", "--policy=" + policy, "--out=" + out}); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("import %s: got %v, want %q", name, err, want)
	}
	if err := CheckRun(t.Context(), []string{"discover", name, "--services=x", "--policy=" + policy, "--out=" + out}); err == nil || !strings.Contains(err.Error(), wantDiscover) {
		t.Errorf("discover %s: got %v, want %q", name, err, wantDiscover)
	}

	// The policy command, too, and before it reads the file.
	cmd = NewCmdRoot()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"policy", "--policy=" + policy, "--selection=" + filepath.Join(t.TempDir(), "none.yaml")})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), wantDiscover) {
		t.Errorf("policy: got %v, want %q", err, wantDiscover)
	}
}

// With conftest installed, the policy command judges a selection file with
// real policies, offline, and discover --check refuses policies that don't
// compile without listing.
func TestPolicyCommandWithConftest(t *testing.T) {
	if _, err := exec.LookPath(gate.ConftestBinary); err != nil {
		t.Skip("conftest isn't installed")
	}
	dir := t.TempDir()
	policies := filepath.Join(dir, "policy")
	if err := os.Mkdir(policies, 0o755); err != nil {
		t.Fatal(err)
	}
	rego := "package inventory\n\nimport rego.v1\n\ndeny contains {\"msg\": sprintf(\"%s has no owner tag\", [input.resource.id]), \"rule\": \"owner-tag\"} if {\n\tinput.resource.include\n\tnot input.resource.tags.owner\n}\n"
	if err := os.WriteFile(filepath.Join(policies, "owner.rego"), []byte(rego), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "selection.yaml")
	file := "version: 1\nresources:\n  - type: aws_s3_bucket\n    id: logs\n    tags: {owner: platform}\n    include: true\n  - type: aws_s3_bucket\n    id: scratch\n    include: true\n"
	if err := os.WriteFile(path, []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	cmd := NewCmdRoot()
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"policy", "--selection=" + path, "--policy=" + policies})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want := "policy: 1 of 2 selected resources break policy (1 failure, 0 warning)\n  deny aws_s3_bucket scratch: [owner-tag] scratch has no owner tag\n"
	if out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"policy:\n  digest: sha256:", "  engine: conftest ", "    policy:\n      - rule: owner-tag\n        level: deny\n        message: scratch has no owner tag\n        stage: inventory\n"} {
		if !strings.Contains(string(saved), line) {
			t.Errorf("the file lacks %q:\n%s", line, saved)
		}
	}

	// Policies that don't compile fail --check, with OPA's error, before a listing.
	broken := filepath.Join(dir, "broken")
	if err := os.Mkdir(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(broken, "p.rego"), []byte("package inventory\n\nimport rego.v1\n\ndeny contains x if { y := 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var name string
	for _, n := range providers.Names() {
		name = n
	}
	if name == "" {
		return
	}
	err = CheckRun(t.Context(), []string{"discover", name, "--services=x", "--check", "--policy=" + broken, "--out=" + filepath.Join(dir, "out")})
	if err == nil || !strings.Contains(err.Error(), "rego_") {
		t.Errorf("discover --check with a policy that doesn't compile: got %v, want OPA's error", err)
	}
}
