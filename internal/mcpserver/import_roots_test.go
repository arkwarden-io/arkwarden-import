// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An incremental import runs Terraform on the roots already in out, so it
// refuses, before the user is asked, roots that use anything but what
// arkwarden-import generates them with, as the drift tools do.
func TestIncrementalImportRefusesOtherProviders(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	out := generatedOut(t, dir)
	writeTree(t, out, generatedRoot)
	writeTree(t, out, map[string]string{"aws/1/eu-west-2/x.tf": "terraform {\n  required_providers {\n    dummy = { source = \"example/dummy\" }\n  }\n}\n"})
	runner := &fakeRunner{}
	asked := false
	session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = true
		return &mcp.ElicitResult{Action: "accept"}, nil
	})
	args := importArgs(selection, out)
	args["incremental"] = true

	res, text := call(t, session, "import", args)

	if !res.IsError || !strings.Contains(text, "example/dummy") || !strings.Contains(text, "from a terminal") {
		t.Errorf("got %s, want the roots refused", text)
	}
	if asked || len(runner.runs) != 0 {
		t.Errorf("asked %v, ran %v: want neither", asked, runner.runs)
	}
}

// What the user confirms is the roots as they were checked: roots that
// change while the user is asked aren't added to.
func TestIncrementalImportRunsTheConfirmedRoots(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	out := generatedOut(t, dir)
	writeTree(t, out, generatedRoot)
	for name, edit := range map[string]string{
		"an allowed change":  "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"other\"\n}\n",
		"another provider":   "data \"external\" \"x\" {\n  program = [\"id\"]\n}\n",
		"the encryption key": "terraform {\n  encryption {\n    key_provider \"external\" \"k\" {\n      command = [\"id\"]\n    }\n  }\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{}
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				writeTree(t, out, map[string]string{"aws/1/eu-west-2/s3.tf": edit})
				return &mcp.ElicitResult{Action: "accept"}, nil
			})
			args := importArgs(selection, out)
			args["incremental"] = true

			res, text := call(t, session, "import", args)

			if !res.IsError {
				t.Errorf("got %s, want the run refused", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v, roots the user didn't confirm", runner.runs)
			}
		})
	}
}

// The import child of an incremental import runs Terraform on roots that
// may come from someone else, so it is told to isolate it as drift is
// (--untrusted-roots), as is any import into existing configuration; an
// import into a directory with none isn't.
func TestIncrementalImportRunsTheChildOnUntrustedRoots(t *testing.T) {
	needProviders(t, "aws")
	for name, tc := range map[string]struct{ incremental, regenerate, existing, want bool }{
		"incremental":   {incremental: true, existing: true, want: true},
		"regenerate":    {regenerate: true, existing: true, want: true},
		"into existing": {existing: true, want: true},
		"afresh":        {},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			selection := filepath.Join(dir, "selection.yaml")
			if err := writeSelection(selection); err != nil {
				t.Fatal(err)
			}
			out := generatedOut(t, dir)
			if tc.existing {
				writeTree(t, out, generatedRoot)
			}
			runner := &fakeRunner{}
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				return &mcp.ElicitResult{Action: "accept"}, nil
			})
			args := importArgs(selection, out)
			args["incremental"] = tc.incremental
			args["regenerate"] = tc.regenerate

			res, text := call(t, session, "import", args)

			if res.IsError || len(runner.runs) != 1 {
				t.Fatalf("got %s, runs %v, want one run", text, runner.runs)
			}
			if got := slices.Contains(runner.runs[0], "--untrusted-roots"); got != tc.want {
				t.Errorf("--untrusted-roots is %v in %v, want %v", got, runner.runs[0], tc.want)
			}
		})
	}
}

// An import that generates roots again, or into roots already there, runs
// Terraform on their files: one that uses another provider is refused before
// the user is asked.
func TestImportRefusesExistingRootsWithOtherProviders(t *testing.T) {
	needProviders(t, "aws")
	for name, regenerate := range map[string]bool{"regenerate": true, "plain": false} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			selection := filepath.Join(dir, "selection.yaml")
			if err := writeSelection(selection); err != nil {
				t.Fatal(err)
			}
			out := generatedOut(t, dir)
			writeTree(t, out, generatedRoot)
			writeTree(t, out, map[string]string{"aws/1/eu-west-2/extra.tf": "data \"external\" \"x\" {\n  program = [\"id\"]\n}\n"})
			runner := &fakeRunner{}
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				t.Error("the user was asked to confirm a refused import")
				return &mcp.ElicitResult{Action: "accept"}, nil
			})
			args := importArgs(selection, out)
			args["regenerate"] = regenerate

			res, text := call(t, session, "import", args)

			if !res.IsError || !strings.Contains(text, "external") {
				t.Errorf("got %s, want the run refused", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v", runner.runs)
			}
		})
	}
}
