// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The selection file's unhappy paths. A malformed file fails with
// its name (and, where YAML knows it, the line); a stale schema version, an
// unknown key and a conflicting rule are named; a CRLF file reads the same
// as an LF one.
func TestMalformedSelectionFiles(t *testing.T) {
	valid := "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: true\n"
	for _, tc := range []struct {
		name, content string
		want          string // part of the error, "" for a file that must load
	}{
		{"invalid yaml", "version: 1\nresources: [unclosed\n  - : :\n", "yaml: line"},
		{"unknown key", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: true\n    colour: red\n", "colour"},
		{"include is the string maybe", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: \"maybe\"\n", "line 5"},
		{"include is the string true", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: \"true\"\n", "line 5"},
		{"a schema version from an older release", "version: 0\nresources: []\n", "version 0 isn't supported"},
		{"a schema version from a newer release", "version: 9\nresources: []\n", "version 9 isn't supported"},
		{"a rule with include and exclude", "version: 1\nrules:\n  - include: {type: aws_vpc}\n    exclude: {type: aws_vpc}\n", "rule 1 must have one of include and exclude"},
		{"a rule with neither", "version: 1\nrules:\n  - {}\n", "rule 1 must have one of include and exclude"},
		{"CRLF line endings load", strings.ReplaceAll(valid, "\n", "\r\n"), ""},
		{"an empty file", "", "EOF"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "selection.yaml")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			f, err := Load(path)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if len(f.Resources) != 1 || f.Resources[0].ID != "vpc-1" || !f.Resources[0].Include {
					t.Errorf("loaded %+v", f.Resources)
				}
				return
			}
			if err == nil {
				t.Fatal("the file loaded")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q lacks %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), "selection.yaml") && tc.name != "an empty file" {
				t.Errorf("error %q does not name the file", err)
			}
		})
	}
}

// A re-discover over a reviewed file keeps the decisions and notes of the
// entries, flags what appeared after the first discover (new: true) without
// including it unless the rules do, and drops what is gone from where it
// was listed, while entries of places it did not list stay.
func TestRediscoverKeepsDecisionsAndFlagsNewResources(t *testing.T) {
	f := &File{Version: Version, Resources: []Resource{
		{Type: "aws_vpc", ID: "vpc-keep", Scope: "aws/1/eu-west-2", Include: false, Note: "owned by network team"},
		{Type: "aws_vpc", ID: "vpc-gone", Scope: "aws/1/eu-west-2", Include: true},
		{Type: "aws_vpc", ID: "vpc-elsewhere", Scope: "aws/1/us-east-1", Include: true},
	}}
	listed := []Resource{
		{Type: "aws_vpc", ID: "vpc-keep", Scope: "aws/1/eu-west-2", Include: true},
		{Type: "aws_vpc", ID: "vpc-new", Scope: "aws/1/eu-west-2", Include: true},
	}
	added, dropped := f.Merge(listed, func(r Resource) bool { return r.Scope == "aws/1/eu-west-2" })
	if added != 1 || dropped != 1 {
		t.Fatalf("added %d, dropped %d, want 1 and 1", added, dropped)
	}
	byID := map[string]Resource{}
	for _, r := range f.Resources {
		byID[r.ID] = r
	}
	if r := byID["vpc-keep"]; r.Include || r.Note == "" {
		t.Errorf("a reviewed entry lost its decision or note: %+v", r)
	}
	if r, ok := byID["vpc-new"]; !ok || !r.New {
		t.Errorf("a resource created after discover is not flagged new: %+v", r)
	}
	if _, ok := byID["vpc-gone"]; ok {
		t.Error("a resource deleted after discover is still listed")
	}
	if _, ok := byID["vpc-elsewhere"]; !ok {
		t.Error("an entry of a region this discover did not list was dropped")
	}
}

// A decision that isn't a YAML boolean is refused, with the file, the line
// and what to write: the decoder reads the YAML 1.1 words yes, no and on as
// booleans, quoted or not, but refuses "true" quoted, and the published
// schema says boolean.
func TestSelectionRefusesDecisionsThatAreNotBooleans(t *testing.T) {
	for _, tc := range []struct{ name, content, want string }{
		{"quoted yes", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: \"yes\"\n", `line 5: include: "yes" isn't a boolean: write true or false`},
		{"plain yes", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: yes\n", `line 5: include: "yes" isn't a boolean`},
		{"plain no", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: no\n", `include: "no" isn't a boolean`},
		{"on", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: on\n", `include: "on" isn't a boolean`},
		{"new", "version: 1\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: true\n    new: \"yes\"\n", `line 6: new: "yes" isn't a boolean`},
		{"defaults", "version: 1\ndefaults:\n  include: \"yes\"\n", `line 3: include: "yes" isn't a boolean`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "selection.yaml")
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path)
			if err == nil {
				t.Fatal("the file loaded")
			}
			if !strings.Contains(err.Error(), "selection.yaml") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q, want it to name the file and say %q", err, tc.want)
			}
		})
	}
}

// Real booleans, plain or in the words YAML 1.2 gives them, still load.
func TestSelectionAcceptsBooleans(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.yaml")
	content := "version: 1\ndefaults:\n  include: false\nrules:\n  - include: {type: aws_vpc}\nresources:\n  - type: aws_vpc\n    id: vpc-1\n    include: true\n    new: true\n  - type: aws_vpc\n    id: vpc-2\n    include: False\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Resources[0].Include || !f.Resources[0].New || f.Resources[1].Include {
		t.Errorf("loaded %+v", f.Resources)
	}
}
