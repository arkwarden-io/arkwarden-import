// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"path/filepath"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func TestOwnerRules(t *testing.T) {
	t.Parallel()
	web := map[string]string{"owner": "web"}
	data := map[string]string{"team": "data-eng"}
	both := map[string]string{"Owner": "net", "team": "data-eng"}
	none := map[string]string{"env": "prod"}
	for _, tc := range []struct {
		name  string
		rules string
		keys  []string
		tags  map[string]string
		want  bool
	}{
		{"owner tag", "- include: { owner: web }", nil, web, true},
		{"owner by the team tag", "- include: { owner: data-eng }", nil, data, true},
		{"glob", "- include: { owner: 'data-*' }", nil, data, true},
		{"another owner", "- include: { owner: web }", nil, data, false},
		{"first default key wins", "- include: { owner: net }", nil, both, true},
		{"and the later key doesn't", "- include: { owner: data-eng }", nil, both, false},
		{"own keys", "- include: { owner: data-eng }", []string{"team"}, both, true},
		{"own keys leave out the defaults", "- include: { owner: web }", []string{"team"}, web, false},
		{"unowned matches the empty owner", "- include: { owner: '' }", nil, none, true},
		{"an owned resource doesn't", "- include: { owner: '' }", nil, web, false},
		{"a star doesn't match the unowned", "- include: { owner: '*' }", nil, none, false},
		{"a star matches the owned", "- include: { owner: '*' }", nil, web, true},
		{"with the type", "- include: { type: aws_vpc, owner: web }", nil, web, true},
		{"with another type", "- include: { type: aws_sqs_queue, owner: web }", nil, web, false},
		{"exclude by owner", "- include: { type: aws_vpc }\n- exclude: { owner: web }", nil, web, false},
		{"exclude by owner leaves the others", "- include: { type: aws_vpc }\n- exclude: { owner: web }", nil, data, true},
		{"with a tag", "- include: { owner: web, tags: { env: prod } }", nil, map[string]string{"owner": "web", "env": "prod"}, true},
		{"with a tag it lacks", "- include: { owner: web, tags: { env: prod } }", nil, web, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var f File
			if err := yaml.Unmarshal([]byte("version: 1\nrules:\n"+indent(tc.rules)+"\nresources: []\n"), &f); err != nil {
				t.Fatal(err)
			}
			f.OwnerKeys = tc.keys
			got := f.decideIn("", "aws_vpc", "vpc-1", "vpc", tc.tags, false).Include
			if got != tc.want {
				t.Errorf("rules %q, tags %v: included %v, want %v", tc.rules, tc.tags, got, tc.want)
			}
		})
	}
}

func indent(s string) string {
	out := ""
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '\n' {
			out += "  " + s[start:i] + "\n"
			start = i + 1
		}
	}
	return out
}

// A resource whose tags aren't read can't be told to have an owner: a rule
// on its owner leaves it out, saying so, as a rule on tags does.
func TestOwnerRulesTagsUnread(t *testing.T) {
	t.Parallel()
	f := &File{Version: Version, Rules: []Rule{{Include: &Match{Owner: Patterns{"web"}}}}}
	d := f.decideIn("", "aws_vpc", "vpc-1", "vpc", nil, true)
	if d.Include || d.Reason != report.ReasonSelectionTagsUnread {
		t.Errorf("got %+v, want it left out, as its tags aren't read", d)
	}
}

// An owner rule is not saved with the owner keys, and reads back.
func TestOwnerRuleRoundTrip(t *testing.T) {
	t.Parallel()
	f := &File{Version: Version, OwnerKeys: []string{"team"}, Rules: []Rule{{Exclude: &Match{Owner: Patterns{"web", ""}}}}}
	out, err := yaml.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var back File
	if err := yaml.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Rules) != 1 || back.Rules[0].Exclude == nil || len(back.Rules[0].Exclude.Owner) != 2 || back.OwnerKeys != nil {
		t.Errorf("read back rules %+v, owner keys %v from:\n%s", back.Rules, back.OwnerKeys, out)
	}
}

// Owner rules survive the file discover writes and the picker saves: a
// run again, or a save, keeps a selection by owner.
func TestOwnerRulesSurviveSave(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "selection.yaml")
	rules := []Rule{
		{Include: &Match{Owner: Patterns{"web", "data-*"}}},
		{Exclude: &Match{Owner: Patterns{""}, Type: Patterns{"aws_vpc"}}},
	}
	f := &File{Version: Version, Rules: rules, Resources: []Resource{{Type: "aws_vpc", ID: "vpc-1", Scope: "aws/1/eu-west-2", Tags: map[string]string{"team": "web"}}}}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Rules, rules) {
		t.Errorf("rules after save and load: %+v, want %+v", back.Rules, rules)
	}
	// Saving what was read back changes nothing.
	again := filepath.Join(t.TempDir(), "selection.yaml")
	if err := back.Save(again); err != nil {
		t.Fatal(err)
	}
	back2, err := Load(again)
	if err != nil || !reflect.DeepEqual(back2.Rules, rules) {
		t.Errorf("rules after a second save: %+v, %v", back2.Rules, err)
	}
}
