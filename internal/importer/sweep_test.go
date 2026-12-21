// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// fakeToken is a GitHub token, made at run time so that no source file
// holds one.
func fakeToken() string { return "gh" + "p_" + strings.Repeat("a1B2", 9) }

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertNoToken(t *testing.T, out string) {
	t.Helper()
	err := filepath.WalkDir(out, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(content), fakeToken()) {
			t.Errorf("%s holds the token:\n%s", path, content)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A cloud's error that quotes a credential, the way a provider quotes the
// value it rejects, reaches the report as a failure. It never reaches the
// report's files, the README of a root, or its checkpoint.
func TestFinishKeepsACredentialOutOfEveryFileItWrites(t *testing.T) {
	out := t.TempDir()
	run := NewRun()
	run.used = true
	run.options = Options{Out: out, AllowPartial: true}
	root := filepath.Join(out, "aws", "us-east-1")
	writeFile(t, filepath.Join(root, "README.md"), "# root\n\nlast error: "+fakeToken()+"\n")
	// The checkpoint of the root, as an earlier step of the run wrote it.
	writeFile(t, rootCheckpoints.path(out, root), `{"fingerprint":"abc","result":{"warnings":["lambda said `+fakeToken()+`"]}}`+"\n")
	result := &engine.Result{
		Imported: []rootfile.Import{{Type: "aws_vpc", Name: "main", ID: "vpc-1"}},
		Warnings: []string{"provider said: " + fakeToken()},
	}
	run.discovered["aws_vpc"]++
	(&callRecorder{run: run}).addDirectory(root, nil, result, nil)

	err := run.finish(errors.New("service lambda: invalid token " + fakeToken()))

	if code := ExitCode(err); code != report.ExitCouldNotRun {
		t.Errorf("exit code %d (%v), want the run's own", code, err)
	}
	assertNoToken(t, out)
	for _, name := range []string{"report.json", "report.md"} {
		if content, err := os.ReadFile(filepath.Join(out, report.Dir, name)); err != nil || !strings.Contains(string(content), secretdetect.Redacted) {
			t.Errorf("%s: want the failure kept, with the token replaced: %v\n%s", name, err, content)
		}
	}
}

// Discover writes the selection file; a name that is a credential doesn't
// stay in it.
func TestDiscoverKeepsACredentialOutOfTheSelectionFile(t *testing.T) {
	out := t.TempDir()
	path := filepath.Join(out, "selection.yaml")
	writeFile(t, path, "resources:\n  - type: aws_s3_bucket\n    id: "+fakeToken()+"\n")

	if err := sweepOutput(out, path); err != nil {
		t.Fatal(err)
	}

	assertNoToken(t, out)
}

// A credential in configuration fails the run, and the file is untouched:
// that is the gate's to keep clean, and no edit is the sweep's to make.
func TestSweepFailsOnACredentialInConfiguration(t *testing.T) {
	out := t.TempDir()
	root := filepath.Join(out, "aws")
	config := "resource \"aws_lambda_function\" \"a\" {\n  description = \"" + fakeToken() + "\"\n}\n"
	writeFile(t, filepath.Join(root, "generated.tf"), config)

	err := sweepOutput(out, root)

	if err == nil || !strings.Contains(err.Error(), "aws/generated.tf") || strings.Contains(err.Error(), fakeToken()) {
		t.Errorf("got %v, want a failure that names the file and not the value", err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "generated.tf")); string(got) != config {
		t.Errorf("the file was edited:\n%s", got)
	}
}
