// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// foldFixture has two groups of one type, that differ in the arguments they
// set, so the second is named sqs_queues_2, and one of another type.
const foldFixture = `resource "aws_sqs_queue" "a" {
  name                      = "a"
  message_retention_seconds = 60
}

resource "aws_sqs_queue" "b" {
  name                      = "b"
  message_retention_seconds = 120
}

resource "aws_sqs_queue" "c" {
  name                      = "c"
  message_retention_seconds = 180
}

resource "aws_sqs_queue" "d" {
  name          = "d"
  delay_seconds = 1
}

resource "aws_sqs_queue" "e" {
  name          = "e"
  delay_seconds = 2
}

resource "aws_sqs_queue" "f" {
  name          = "f"
  delay_seconds = 3
}

resource "aws_sns_topic" "x" {
  name = "x"
}

resource "aws_sns_topic" "y" {
  name = "y"
}

resource "aws_sns_topic" "z" {
  name = "z"
}

output "a_arn" {
  value = aws_sqs_queue.a.arn
}
`

const foldNothing = `resource "aws_sqs_queue" "a" {
  name = "a"
}
`

// foldDir makes a directory of files.
func foldDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// runFoldCmd runs fold with args, and returns what it printed to stdout.
func runFoldCmd(t *testing.T, args ...string) (stdout string, err error) {
	t.Helper()
	cmd := newFoldCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), err
}

// foldJSON runs fold --json and decodes the one document it prints, the
// arrays as they are in it.
func foldJSON(t *testing.T, args ...string) (foldReport, map[string]json.RawMessage) {
	t.Helper()
	stdout, err := runFoldCmd(t, append(args, "--json")...)
	if err != nil {
		t.Fatalf("fold %v: %v", args, err)
	}
	var rep foldReport
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		t.Fatalf("not a fold report: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("more than one JSON document:\n%s", stdout)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatal(err)
	}
	return rep, raw
}

func readFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(b)
	}
	return out
}

func addresses(rep foldReport) []string {
	var out []string
	for _, g := range rep.Groups {
		out = append(out, g.Address)
	}
	return out
}

func TestFoldDryRunWritesNothing(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldFixture})
	before := readFiles(t, dir)
	rep, _ := foldJSON(t, dir, "--dry-run")
	want := []string{"aws_sns_topic.sns_topics", "aws_sqs_queue.sqs_queues", "aws_sqs_queue.sqs_queues_2"}
	if got := addresses(rep); !slices.Equal(got, want) {
		t.Fatalf("groups %v, want %v", got, want)
	}
	if want := []string{"locals.tf", "main.tf", "moves.tf"}; !slices.Equal(rep.Files, want) {
		t.Errorf("files %v, want %v", rep.Files, want)
	}
	if len(rep.Moves) != 9 {
		t.Errorf("%d moves, want 9: %v", len(rep.Moves), rep.Moves)
	}
	g := rep.Groups[1]
	if g.Type != "aws_sqs_queue" || g.Name != "sqs_queues" || g.File != "main.tf" ||
		!slices.Equal(g.Keys, []string{"a", "b", "c"}) || !slices.Equal(g.Fields, []string{"message_retention_seconds"}) {
		t.Errorf("group %+v", g)
	}
	if after := readFiles(t, dir); len(after) != len(before) || after["main.tf"] != before["main.tf"] {
		t.Errorf("a dry run changed the directory: %v", after)
	}
}

func TestFoldWrites(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldFixture, "extra.tf": foldNothing})
	rep, _ := foldJSON(t, dir)
	after := readFiles(t, dir)
	for _, name := range rep.Files {
		if _, ok := after[name]; !ok {
			t.Errorf("%s is listed but not written", name)
		}
	}
	if after["extra.tf"] != foldNothing {
		t.Errorf("a file that doesn't change was rewritten:\n%s", after["extra.tf"])
	}
	if !strings.Contains(after["main.tf"], "for_each") || !strings.Contains(after["main.tf"], `aws_sqs_queue.sqs_queues["a"].arn`) {
		t.Errorf("main.tf isn't folded:\n%s", after["main.tf"])
	}
	if !strings.Contains(after["moves.tf"], "moved {") || after["locals.tf"] == "" {
		t.Errorf("no moves or locals:\n%v", after)
	}
	// Folded, there is nothing left to fold.
	again, _ := foldJSON(t, dir, "--dry-run")
	if len(again.Groups) != 0 || len(again.Files) != 0 {
		t.Errorf("folded again: %+v", again)
	}
}

func TestFoldOnly(t *testing.T) {
	tests := []struct {
		name       string
		only       []string
		want       []string
		wantErr    string
		wantInMain string
	}{
		{"one", []string{"aws_sqs_queue.sqs_queues_2"}, []string{"aws_sqs_queue.sqs_queues_2"}, "", `resource "aws_sqs_queue" "sqs_queues_2"`},
		{"two, comma separated", []string{"aws_sns_topic.sns_topics,aws_sqs_queue.sqs_queues"}, []string{"aws_sns_topic.sns_topics", "aws_sqs_queue.sqs_queues"}, "", `resource "aws_sns_topic" "sns_topics"`},
		{"unknown", []string{"aws_sqs_queue.nope"}, nil, "no group of resources to fold at aws_sqs_queue.nope", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := foldDir(t, map[string]string{"main.tf": foldFixture})
			args := []string{dir, "--json"}
			for _, o := range tt.only {
				args = append(args, "--only", o)
			}
			stdout, err := runFoldCmd(t, args...)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %v, want %q", err, tt.wantErr)
				}
				if stdout != "" || readFiles(t, dir)["main.tf"] != foldFixture {
					t.Errorf("an error printed or wrote: %q", stdout)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var rep foldReport
			if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
				t.Fatal(err)
			}
			if got := addresses(rep); !slices.Equal(got, tt.want) {
				t.Errorf("groups %v, want %v", got, tt.want)
			}
			main := readFiles(t, dir)["main.tf"]
			if !strings.Contains(main, tt.wantInMain) {
				t.Errorf("main.tf has no %s:\n%s", tt.wantInMain, main)
			}
			if tt.name == "one" && (!strings.Contains(main, `resource "aws_sqs_queue" "a"`) || !strings.Contains(main, `resource "aws_sns_topic" "x"`)) {
				t.Errorf("a group that wasn't asked for was folded:\n%s", main)
			}
		})
	}
}

// An address means the same with --only as without it: the groups are named
// over all the resources, then filtered.
func TestFoldOnlyAddressesAreStable(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldFixture})
	full, _ := foldJSON(t, dir, "--dry-run")
	byAddress := map[string]foldGroup{}
	for _, g := range full.Groups {
		byAddress[g.Address] = g
	}
	for _, g := range full.Groups {
		only, _ := foldJSON(t, dir, "--dry-run", "--only", g.Address)
		if len(only.Groups) != 1 || only.Groups[0].Address != g.Address || !slices.Equal(only.Groups[0].Keys, g.Keys) {
			t.Errorf("--only %s: %+v, want %+v", g.Address, only.Groups, g)
		}
		for _, m := range only.Moves {
			if !strings.HasPrefix(m.To, g.Address+"[") {
				t.Errorf("--only %s moves %s", g.Address, m.To)
			}
		}
	}
}

func TestFoldNothingToFold(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldNothing})
	rep, raw := foldJSON(t, dir)
	if len(rep.Groups) != 0 || len(rep.Files) != 0 {
		t.Errorf("%+v", rep)
	}
	for _, key := range []string{"groups", "moves", "notes", "files"} {
		if string(raw[key]) != "[]" {
			t.Errorf("%s is %s, want []", key, raw[key])
		}
	}
	empty := foldDir(t, nil)
	if _, raw := foldJSON(t, empty); string(raw["groups"]) != "[]" {
		t.Errorf("an empty directory: %s", raw["groups"])
	}
}

func TestFoldJSONShape(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldFixture})
	_, raw := foldJSON(t, dir, "--dry-run", "--only", "aws_sns_topic.sns_topics")
	var keys []string
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"files", "groups", "moves", "notes"}; !slices.Equal(keys, want) {
		t.Fatalf("keys %v, want %v", keys, want)
	}
	var groups []map[string]json.RawMessage
	if err := json.Unmarshal(raw["groups"], &groups); err != nil {
		t.Fatal(err)
	}
	var gkeys []string
	for k := range groups[0] {
		gkeys = append(gkeys, k)
	}
	slices.Sort(gkeys)
	if want := []string{"address", "fields", "file", "keys", "name", "type"}; !slices.Equal(gkeys, want) {
		t.Errorf("group keys %v, want %v", gkeys, want)
	}
	// The topics differ in their names alone, which are their keys.
	if string(groups[0]["fields"]) != "[]" {
		t.Errorf("fields %s", groups[0]["fields"])
	}
	if string(raw["notes"]) != "[]" {
		t.Errorf("notes %s", raw["notes"])
	}
}

func TestFoldBadDirectories(t *testing.T) {
	good := foldDir(t, map[string]string{"main.tf": foldFixture})
	file := filepath.Join(good, "main.tf")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(good, link); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	broken := foldDir(t, map[string]string{"main.tf": "resource {"})
	tests := []struct {
		name, dir, want string
	}{
		// The path, as the wording of a missing file differs between systems.
		{"missing", filepath.Join(t.TempDir(), "nope"), "nope"},
		{"a file", file, "not a directory"},
		{"a symbolic link", link, "symbolic link"},
		{"a file that doesn't parse", broken, "parse main.tf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, err := runFoldCmd(t, tt.dir, "--json")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %v, want %q", err, tt.want)
			}
			if stdout != "" {
				t.Errorf("an error printed %q", stdout)
			}
		})
	}
	if readFiles(t, good)["main.tf"] != foldFixture {
		t.Error("a refused directory was changed")
	}
}

func TestFoldSymbolicLinkedFiles(t *testing.T) {
	outside := foldDir(t, map[string]string{"shared.tf": foldFixture, "locals.tf": "# outside\n"})
	dir := foldDir(t, map[string]string{"main.tf": foldFixture})
	if err := os.Symlink(filepath.Join(outside, "shared.tf"), filepath.Join(dir, "shared.tf")); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	rep, _ := foldJSON(t, dir, "--dry-run")
	if len(rep.Notes) != 1 || !strings.Contains(rep.Notes[0], "shared.tf is not a regular file") {
		t.Errorf("notes %v", rep.Notes)
	}
	for _, g := range rep.Groups {
		if g.File == "shared.tf" {
			t.Errorf("a linked file was folded: %+v", g)
		}
	}
	if _, err := runFoldCmd(t, dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "shared.tf")); string(b) != foldFixture {
		t.Error("the file a link leads to was written")
	}

	// A link where fold would write is no place to write.
	if err := os.Remove(filepath.Join(dir, "locals.tf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "locals.tf"), filepath.Join(dir, "locals.tf")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(foldFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := runFoldCmd(t, dir, "--json")
	if err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("error %v, want a refusal to write through a link", err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "locals.tf")); string(b) != "# outside\n" {
		t.Errorf("the file a link leads to was written: %s", b)
	}
	if readFiles(t, dir)["main.tf"] != foldFixture {
		t.Error("a refused fold changed main.tf")
	}
}

func TestFoldText(t *testing.T) {
	dir := foldDir(t, map[string]string{"main.tf": foldFixture})
	stdout, err := runFoldCmd(t, dir, "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout, "aws_sqs_queue.sqs_queues: 3 aws_sqs_queue resources are now one") || !strings.Contains(stdout, "Would change locals.tf, main.tf, moves.tf, with 9 moved blocks.") {
		t.Errorf("summary:\n%s", stdout)
	}
	if strings.Contains(stdout, "{") {
		t.Errorf("JSON without --json:\n%s", stdout)
	}
	none := foldDir(t, map[string]string{"main.tf": foldNothing})
	if stdout, err := runFoldCmd(t, none); err != nil || !strings.HasPrefix(stdout, "Nothing to fold in ") {
		t.Errorf("%v\n%s", err, stdout)
	}
}
