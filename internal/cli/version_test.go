// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

func runVersion(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewCmdRoot()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{"version"}, args...))
	err := cmd.Execute()
	return stdout.String(), err
}

func TestVersionTextIsUnchanged(t *testing.T) {
	for _, args := range [][]string{nil, {"--format", "text"}} {
		out, err := runVersion(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		if want := "arkwarden-import " + version.Version + "\n"; out != want {
			t.Errorf("version %v printed %q, want %q", args, out, want)
		}
	}
}

func TestVersionJSON(t *testing.T) {
	out, err := runVersion(t, "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	// The keys are the contract's: nothing else, so that a program reading
	// them never meets one it doesn't know.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	var keys []string
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"cloud", "commit", "contract", "engine_support", "version"}; !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	var got struct {
		Version       string   `json:"version"`
		Cloud         []string `json:"cloud"`
		EngineSupport map[string]struct {
			Minimum string `json:"minimum"`
			Tested  string `json:"tested"`
		} `json:"engine_support"`
		Contract int    `json:"contract"`
		Commit   string `json:"commit"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != version.Version || got.Contract != version.Contract || got.Commit == "" {
		t.Errorf("unexpected version information:\n%s", out)
	}
	if !slices.Equal(got.Cloud, providers.Names()) || len(got.Cloud) == 0 {
		t.Errorf("cloud = %v, want the providers compiled in %v", got.Cloud, providers.Names())
	}
	if got.EngineSupport["terraform"].Minimum != "1.5.0" || got.EngineSupport["terraform"].Tested == "" || got.EngineSupport["opentofu"].Minimum != "1.6.0" {
		t.Errorf("engine_support = %+v", got.EngineSupport)
	}
	if !strings.HasSuffix(out, "}\n") {
		t.Errorf("version --format json doesn't end its document with a newline: %q", out)
	}
}

func TestVersionRejectsAnotherFormat(t *testing.T) {
	out, err := runVersion(t, "--format", "yaml")
	if err == nil || !strings.Contains(err.Error(), "--format must be text or json") {
		t.Errorf("error = %v, want one about --format", err)
	}
	if out != "" {
		t.Errorf("printed %q on a bad format", out)
	}
}
