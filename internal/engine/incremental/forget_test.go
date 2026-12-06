// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package incremental

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// Forget deletes a gone resource's resource and import blocks, writes a
// removed block with destroy = false for it into moves.tf, beside the
// moved block it has, and leaves what stays as it was.
func TestForgetRemovesAGoneResource(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "versions.tf", "terraform {\n  required_version = \">= 1.5, < 2.0\"\n}\n")
	writeConfig(t, dir, "sqs.tf", "resource \"aws_sqs_queue\" \"orders\" {\n  name = \"orders\"\n}\n\nresource \"aws_sqs_queue\" \"jobs\" {\n  name = \"jobs\"\n}\n")
	writeConfig(t, dir, rootfile.ImportsFileName, "import {\n  to = aws_sqs_queue.orders\n  id = \"q/orders\"\n}\n\nimport {\n  to = aws_sqs_queue.jobs\n  id = \"q/jobs\"\n}\n")
	writeConfig(t, dir, rootfile.MovesFileName, "moved {\n  from = aws_sqs_queue.a\n  to = aws_sqs_queue.orders\n}\n")

	gone := []rootfile.Import{{Type: "aws_sqs_queue", Name: "jobs", ID: "q/jobs"}}
	forgotten, kept, err := Forget(dir, gone)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(forgotten, gone) || len(kept) != 0 {
		t.Fatalf("forgotten %+v, kept %+v; want %+v forgotten", forgotten, kept, gone)
	}
	if got := readFile(t, dir, "sqs.tf"); strings.Contains(got, "jobs") || !strings.Contains(got, `"orders"`) {
		t.Errorf("sqs.tf:\n%s", got)
	}
	if got := readFile(t, dir, rootfile.ImportsFileName); strings.Contains(got, "jobs") || !strings.Contains(got, "q/orders") {
		t.Errorf("imports.tf:\n%s", got)
	}
	moves := squashed(readFile(t, dir, rootfile.MovesFileName))
	for _, want := range []string{"moved { from = aws_sqs_queue.a to = aws_sqs_queue.orders }", "removed { from = aws_sqs_queue.jobs lifecycle { destroy = false } }"} {
		if !strings.Contains(moves, want) {
			t.Errorf("moves.tf lacks %q:\n%s", want, moves)
		}
	}
	if got := readFile(t, dir, "versions.tf"); !strings.Contains(got, ">= 1.10") {
		t.Errorf("versions.tf doesn't require what removed blocks with destroy = false need:\n%s", got)
	}
}

// A gone resource that a block that stays refers to is kept, as is what
// that block refers to in turn; one that only another gone resource refers
// to is removed.
func TestForgetKeepsWhatStaysReferTo(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "main.tf", `resource "aws_sqs_queue" "dead" {
  name = "dead"
}

resource "aws_sqs_queue" "jobs" {
  name = "jobs"
  redrive_policy = jsonencode({ deadLetterTargetArn = aws_sqs_queue.dead.arn })
}

resource "aws_sqs_queue" "orders" {
  name = "orders"
  tags = { dlq = aws_sqs_queue.jobs.name }
}

resource "aws_sqs_queue" "old" {
  name = "old"
  tags = { dlq = aws_sqs_queue.older.name }
}

resource "aws_sqs_queue" "older" {
  name = "older"
}
`)
	writeConfig(t, dir, rootfile.ImportsFileName, "import {\n  to = aws_sqs_queue.old\n  id = \"q/old\"\n}\n")
	imp := func(name string) rootfile.Import {
		return rootfile.Import{Type: "aws_sqs_queue", Name: name, ID: "q/" + name}
	}

	forgotten, kept, err := Forget(dir, []rootfile.Import{imp("dead"), imp("jobs"), imp("old"), imp("older")})
	if err != nil {
		t.Fatal(err)
	}
	if want := []rootfile.Import{imp("old"), imp("older")}; !reflect.DeepEqual(forgotten, want) {
		t.Errorf("forgotten %+v, want %+v", forgotten, want)
	}
	if want := []rootfile.Import{imp("dead"), imp("jobs")}; !reflect.DeepEqual(kept, want) {
		t.Errorf("kept %+v, want %+v", kept, want)
	}
	main := readFile(t, dir, "main.tf")
	for _, name := range []string{"dead", "jobs", "orders"} {
		if !strings.Contains(main, `"`+name+`" {`) {
			t.Errorf("main.tf lost %s:\n%s", name, main)
		}
	}
	if strings.Contains(main, `"old"`) || strings.Contains(main, `"older"`) {
		t.Errorf("main.tf still has what was forgotten:\n%s", main)
	}
	if got := squashed(readFile(t, dir, rootfile.MovesFileName)); strings.Contains(got, "dead") || strings.Contains(got, "jobs") || !strings.Contains(got, "aws_sqs_queue.old ") || !strings.Contains(got, "aws_sqs_queue.older ") {
		t.Errorf("moves.tf:\n%s", got)
	}
}

// With nothing to forget, Forget touches nothing, not even moves.tf.
func TestForgetWithNothingGoneChangesNothing(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "sqs.tf", "resource \"aws_sqs_queue\" \"orders\" {\n  name = \"orders\"\n}\n")
	forgotten, kept, err := Forget(dir, nil)
	if err != nil || forgotten != nil || kept != nil {
		t.Fatalf("got %v %v %v", forgotten, kept, err)
	}
	if _, err := os.Stat(filepath.Join(dir, rootfile.MovesFileName)); !os.IsNotExist(err) {
		t.Errorf("moves.tf: %v", err)
	}
}

// A save that fails part-way leaves the root as it was: the removed blocks
// written to moves.tf are taken back, and the files already saved are put
// back, so that no removed block names a resource the root still declares.
func TestForgetRollsBackWhenASaveFails(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "versions.tf", "terraform {\n  required_version = \">= 1.10, < 2.0\"\n}\n")
	writeConfig(t, dir, "a.tf", "resource \"aws_sqs_queue\" \"a\" {\n  name = \"a\"\n}\n")
	writeConfig(t, dir, "b.tf", "resource \"aws_sqs_queue\" \"b\" {\n  name = \"b\"\n}\n")
	writeConfig(t, dir, rootfile.ImportsFileName, "import {\n  to = aws_sqs_queue.a\n  id = \"q/a\"\n}\n\nimport {\n  to = aws_sqs_queue.b\n  id = \"q/b\"\n}\n")
	writeConfig(t, dir, rootfile.MovesFileName, "moved {\n  from = aws_sqs_queue.x\n  to = aws_sqs_queue.a\n}\n")
	names := []string{"a.tf", "b.tf", rootfile.ImportsFileName, rootfile.MovesFileName}
	before := map[string]string{}
	for _, name := range names {
		before[name] = readFile(t, dir, name)
	}

	saves := 0
	saveFile = func(f *hclfile.File) error {
		saves++
		if saves == 2 {
			return errors.New("disk full")
		}
		return f.Save()
	}
	t.Cleanup(func() { saveFile = (*hclfile.File).Save })

	gone := []rootfile.Import{{Type: "aws_sqs_queue", Name: "a", ID: "q/a"}, {Type: "aws_sqs_queue", Name: "b", ID: "q/b"}}
	forgotten, _, err := Forget(dir, gone)
	if err == nil || !strings.Contains(err.Error(), "disk full") || len(forgotten) != 0 {
		t.Fatalf("got %+v, %v; want the save's error and nothing forgotten", forgotten, err)
	}
	if saves < 2 {
		t.Fatalf("only %d saves: the failure was never injected", saves)
	}
	for _, name := range names {
		if got := readFile(t, dir, name); got != before[name] {
			t.Errorf("%s changed:\n%s\nwas:\n%s", name, got, before[name])
		}
	}
}

// Without a moves.tf of its own, a failed Forget leaves none behind.
func TestForgetRollbackRemovesAMovesFileItMade(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "versions.tf", "terraform {\n  required_version = \">= 1.10, < 2.0\"\n}\n")
	writeConfig(t, dir, "a.tf", "resource \"aws_sqs_queue\" \"a\" {\n  name = \"a\"\n}\n")
	saveFile = func(*hclfile.File) error { return errors.New("disk full") }
	t.Cleanup(func() { saveFile = (*hclfile.File).Save })

	if _, _, err := Forget(dir, []rootfile.Import{{Type: "aws_sqs_queue", Name: "a", ID: "q/a"}}); err == nil {
		t.Fatal("want the save's error")
	}
	if _, err := os.Stat(filepath.Join(dir, rootfile.MovesFileName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("moves.tf is left behind: %v", err)
	}
}
