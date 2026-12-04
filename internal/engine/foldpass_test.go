// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
)

const foldGenerated = `resource "aws_sqs_queue" "a" {
  name  = "a"
  delay = 1
}

resource "aws_sqs_queue" "b" {
  name  = "b"
  delay = 2
}

resource "aws_sqs_queue" "c" {
  name  = "c"
  delay = 3
}

resource "aws_sqs_queue" "d" {
  name  = "d"
  delay = 3

  lifecycle {
    prevent_destroy = true
  }
}
`

const foldImports = `import {
  to = aws_sqs_queue.a
  id = "a"
}

import {
  to = aws_sqs_queue.b
  id = "b"
}

import {
  to = aws_sqs_queue.c
  id = "c"
}

import {
  to = aws_sqs_queue.d
  id = "d"
}
`

// foldPlan is a plan of the four queues, where they are at addresses: each
// imports and changes nothing, but for the actions of changed, by address.
func foldPlan(addresses []string, changed map[string][]tfjson.Action) *tfjson.Plan {
	p := &tfjson.Plan{}
	for _, a := range addresses {
		actions := tfjson.Actions{tfjson.ActionNoop}
		after := map[string]any{"name": "x"}
		if c, ok := changed[a]; ok {
			actions = c
			after = map[string]any{"name": "y"}
		}
		p.ResourceChanges = append(p.ResourceChanges, &tfjson.ResourceChange{
			Address: a,
			Mode:    tfjson.ManagedResourceMode,
			Change:  &tfjson.Change{Actions: actions, Before: map[string]any{"name": "x"}, After: after},
		})
	}
	return p
}

var (
	unfoldedQueues = []string{"aws_sqs_queue.a", "aws_sqs_queue.b", "aws_sqs_queue.c", "aws_sqs_queue.d"}
	foldedQueues   = []string{`aws_sqs_queue.sqs_queues["a"]`, `aws_sqs_queue.sqs_queues["b"]`, `aws_sqs_queue.sqs_queues["c"]`, "aws_sqs_queue.d"}
)

// With Options.FoldForEach, resources that differ only in literal values
// become one with a for_each, the import blocks follow them, and what stays
// as it is, is in the warnings, once the plan shows the same changes.
func TestPostProcessFoldsForEach(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.GeneratedFileName, foldGenerated)
	writeConfig(t, dir, rootfile.ImportsFileName, foldImports)
	tf := &fakeTerraform{dir: dir, showns: []*tfjson.Plan{foldPlan(unfoldedQueues, nil), foldPlan(foldedQueues, nil)}}
	r := run.Generating(Options{FoldForEach: true})

	_, warnings, err := postProcess(context.Background(), tf, dir, r, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	generated := readFile(t, dir, rootfile.GeneratedFileName)
	for _, want := range []string{`resource "aws_sqs_queue" "sqs_queues" {`, "for_each = local.sqs_queues", "name  = each.key", "delay = each.value.delay", `resource "aws_sqs_queue" "d"`} {
		if !strings.Contains(generated, want) {
			t.Errorf("generated.tf lacks %q:\n%s", want, generated)
		}
	}
	if strings.Contains(generated, `"b" {`) {
		t.Errorf("b is still its own block:\n%s", generated)
	}
	locals := readFile(t, dir, rootfile.LocalsFileName)
	for _, want := range []string{"sqs_queues = {", "a = {", "delay = 1", "c = {", "delay = 3"} {
		if !strings.Contains(locals, want) {
			t.Errorf("locals.tf lacks %q:\n%s", want, locals)
		}
	}
	imports := readFile(t, dir, rootfile.ImportsFileName)
	for _, want := range []string{`to = aws_sqs_queue.sqs_queues["a"]`, `to = aws_sqs_queue.sqs_queues["c"]`, "to = aws_sqs_queue.d\n"} {
		if !strings.Contains(imports, want) {
			t.Errorf("imports.tf lacks %q:\n%s", want, imports)
		}
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{"for_each fold: aws_sqs_queue.sqs_queues: 3 aws_sqs_queue resources are now one", "for_each fold: aws_sqs_queue.d stays as it is: it has a lifecycle block"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings lack %q: %v", want, warnings)
		}
	}
	if len(r.Folded) != 1 || r.Folded[0].Address() != "aws_sqs_queue.sqs_queues" {
		t.Errorf("folded %v", r.Folded)
	}
}

// Without it, nothing is folded.
func TestPostProcessFoldsNothingByDefault(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.GeneratedFileName, foldGenerated)
	writeConfig(t, dir, rootfile.ImportsFileName, foldImports)
	tf := &fakeTerraform{dir: dir, shown: foldPlan(unfoldedQueues, nil)}

	_, warnings, err := postProcess(context.Background(), tf, dir, run.Generating(Options{}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir, rootfile.GeneratedFileName); strings.Contains(got, "for_each") {
		t.Errorf("folded:\n%s", got)
	}
	if len(warnings) > 0 {
		t.Errorf("warnings %v", warnings)
	}
}

// A plan that changes anything for the folded resources undoes the fold, and
// the warnings say so.
func TestPostProcessUndoesAFoldThatChangesThePlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.GeneratedFileName, foldGenerated)
	writeConfig(t, dir, rootfile.ImportsFileName, foldImports)
	changed := map[string][]tfjson.Action{`aws_sqs_queue.sqs_queues["b"]`: {tfjson.ActionUpdate}}
	tf := &fakeTerraform{dir: dir, showns: []*tfjson.Plan{foldPlan(unfoldedQueues, nil), foldPlan(foldedQueues, changed)}}

	_, warnings, err := postProcess(context.Background(), tf, dir, run.Generating(Options{FoldForEach: true}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir, rootfile.GeneratedFileName); got != foldGenerated && squashed(got) != squashed(foldGenerated) {
		t.Errorf("the configuration changed:\n%s", got)
	}
	if _, ok := os.ReadFile(filepath.Join(dir, rootfile.LocalsFileName)); ok == nil {
		t.Error("locals.tf was written for resources that stayed")
	}
	if got := readFile(t, dir, rootfile.ImportsFileName); !strings.Contains(got, "to = aws_sqs_queue.b\n") {
		t.Errorf("the imports changed:\n%s", got)
	}
	if joined := strings.Join(warnings, "\n"); !strings.Contains(joined, "the plan changed with the resources folded, so none was") {
		t.Errorf("warnings %v", warnings)
	}
}
