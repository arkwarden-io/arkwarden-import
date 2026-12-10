// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// secretFile writes a file outside root, and returns its path.
func secretFile(t *testing.T) string {
	t.Helper()
	secret := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(secret, []byte("[default]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return secret
}

// discover merges into a selection file that is there, and the command
// quotes what it makes of it: a hard link to a file outside the root, which
// a clone from an archive can plant, is refused as any file the agent names
// is, before the command runs.
func TestDiscoverRefusesAHardLinkedSelection(t *testing.T) {
	needProviders(t, "aws")
	root := t.TempDir()
	if err := os.Link(secretFile(t), filepath.Join(root, "selection.yaml")); err != nil {
		t.Skipf("can't make a hard link: %v", err)
	}
	runner := &fakeRunner{}
	tools := newTools(runner, root)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}

	in := DiscoverInput{Scope: Scope{Provider: "aws", Services: []string{"vpc"}}, Selection: "selection.yaml"}
	if _, _, err := tools.discover(t.Context(), req, in); err == nil || !strings.Contains(err.Error(), "hard link") {
		t.Errorf("got %v, want the hard link refused", err)
	}
	if len(runner.runs) != 0 {
		t.Errorf("discover ran with a selection file that is a hard link: %v", runner.runs)
	}

	// A selection file that isn't there yet, and one that is a file of its
	// own, are fine.
	for _, name := range []string{"new.yaml", "own.yaml"} {
		if name == "own.yaml" {
			if err := writeSelection(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
		}
		in.Selection = name
		if _, _, err := tools.discover(t.Context(), req, in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The drift tools' catalogue files are read by the command, which quotes
// the error a file it can't parse gives: one with another name outside the
// root is refused.
func TestDriftRefusesAHardLinkedCatalogueFile(t *testing.T) {
	root := t.TempDir()
	catalogue := filepath.Join(root, "catalogue")
	for _, dir := range []string{catalogue, filepath.Join(root, "generated")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(catalogue, "own.yaml"), []byte("provider: aws\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	tools := newTools(runner, root)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	if err := os.Link(secretFile(t), filepath.Join(catalogue, "linked.yaml")); err != nil {
		t.Skipf("can't make a hard link: %v", err)
	}

	if _, _, err := tools.drift(t.Context(), req, DriftInput{Out: "generated", Catalogue: "catalogue"}); err == nil || !strings.Contains(err.Error(), "hard link") {
		t.Errorf("drift: got %v, want the hard link refused", err)
	}
	if _, _, err := tools.verify(t.Context(), req, VerifyInput{Out: "generated", Catalogue: "catalogue"}); err == nil || !strings.Contains(err.Error(), "hard link") {
		t.Errorf("verify: got %v, want the hard link refused", err)
	}
	if len(runner.runs) != 0 {
		t.Errorf("ran with a catalogue file that is a hard link: %v", runner.runs)
	}
}
