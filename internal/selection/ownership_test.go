// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const teamsYAML = `
ours: [payments]
teams:
  - name: payments
    match: [{ name: "pay-*" }]
  - name: security
    contact: "#security-platform"
    match:
      - { type: aws_iam_role, name: "sec-*" }
      - { tags: { team: [security, secops] } }
`

func testOwnership(t *testing.T, text string) *Ownership {
	t.Helper()
	d := yaml.NewDecoder(strings.NewReader(text))
	d.KnownFields(true)
	o := &Ownership{}
	if err := d.Decode(o); err != nil {
		t.Fatal(err)
	}
	if err := o.Check(); err != nil {
		t.Fatal(err)
	}
	return o
}

func item(scope, typ, id string, tags, attributes map[string]string) OwnedItem {
	n := Node{IDs: []string{id}, Inside: []string{id}, Type: typ}
	for k, v := range attributes {
		if referenceAttribute(k) {
			n.Refs = append(n.Refs, Ref{k, v})
		}
	}
	return OwnedItem{Node: n, Scope: scope, Name: id, Tags: tags, Attributes: attributes}
}

const (
	global = "aws/111111111111/global"
	region = "aws/111111111111/eu-west-2"
)

func TestOwnershipClaims(t *testing.T) {
	t.Parallel()
	tags := func(k, v string) map[string]string { return map[string]string{k: v} }
	items := []OwnedItem{
		item(region, "aws_s3_bucket", "pay-data", nil, nil),
		item(region, "aws_s3_bucket_policy", "pay-data", nil, nil),
		item(global, "aws_iam_role", "sec-audit", nil, nil),
		item(global, "aws_iam_role_policy", "sec-audit:inline", nil, nil),
		item(global, "aws_iam_role_policy_attachment", "sec-audit/arn:aws:iam::aws:policy/X", nil, map[string]string{"role": "sec-audit"}),
		item(region, "aws_lambda_function", "arn:aws:lambda:eu-west-2:111111111111:function:pay-worker", nil, map[string]string{"function_name": "pay-worker", "role": "arn:aws:iam::111111111111:role/runner"}),
		item(region, "aws_cloudwatch_log_group", "/aws/lambda/pay-worker", tags("team", "security"), nil),
		item(global, "aws_iam_role", "runner", nil, nil),
		item(region, "aws_sqs_queue", "q-tag", tags("Owner", "Security"), nil),
		item(region, "aws_sqs_queue", "pay-both", tags("team", "secops"), nil),
		item(region, "aws_sqs_queue", "pay-rule-wins", tags("owner", "security"), nil),
		item(region, "aws_sqs_queue", "orphan", nil, nil),
	}
	items[5].Name = "pay-worker"
	// The log group's tags are a rule's: it is not a part then.
	items[6].Tags = tags("env", "prod")
	o := testOwnership(t, teamsYAML)
	claims := o.Claims(items, nil, nil)
	want := []struct {
		team, hint, reason string
		include            bool
	}{
		{"payments", "", "", true},
		{"payments", "", "", true},
		{"security", "", report.TeamPrefix + "security", false},
		{"security", "", report.TeamPrefix + "security", false},
		{"security", "", report.TeamPrefix + "security", false},
		{"payments", "", "", true},
		{"payments", "", "", true},
		{"", "payments", report.UnclearPrefix + "no team claims it", false},
		{"security", "", report.TeamPrefix + "security", false},
		{"", "", report.UnclearPrefix + "claimed by payments and security", false},
		{"payments", "", "", true},
		{"", "", report.UnclearPrefix + "no team claims it", false},
	}
	for i, w := range want {
		c := claims[i]
		if c.Team != w.team || c.Hint != w.hint || c.Reason != w.reason || c.Include != w.include {
			t.Errorf("%s %s: got %+v, want %+v", items[i].Type, items[i].IDs[0], c, w)
		}
	}
}

func TestOwnershipModesAndUnreadTags(t *testing.T) {
	t.Parallel()
	unread := item(region, "aws_sqs_queue", "q", nil, nil)
	unread.TagsUnread = true
	named := item(region, "aws_sqs_queue", "pay-q", nil, nil)
	named.TagsUnread = true
	for _, mode := range []string{"ask", "include", "exclude"} {
		o := testOwnership(t, teamsYAML+"unclear: "+mode+"\n")
		claims := o.Claims([]OwnedItem{unread, named}, nil, nil)
		if claims[0].Include != (mode == "include") || !strings.HasPrefix(claims[0].Reason, report.UnclearPrefix) || report.OwnerOf(claims[0].Reason) != report.OwnerUnclear {
			t.Errorf("%s: %+v", mode, claims[0])
		}
		// A name rule of one team, and a tag rule that can't be told.
		if claims[1].Team != "" {
			t.Errorf("%s: %+v", mode, claims[1])
		}
	}
}

func TestOwnershipCheck(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"ours: [billing]\nteams: [{name: a, match: [{name: x}]}]": `ours: "billing" isn't a team`,
		"teams: [{name: a}]":                                          "ours",
		"ours: [a]\nunclear: maybe\nteams: [{name: a}]":               "unclear",
		"ours: [a]\nteams: [{name: a}, {name: A}]":                    "twice",
		"ours: [a]\nteams: [{name: ''}]":                              "printable",
		"ours: [a]\nteams: [{name: ' a'}]":                            "printable",
		"ours: [a]\nteams: [{name: \"a\\nb\"}]":                       "printable",
		"ours: [a]\nteams: [{name: \"a\\u200bb\"}]":                   "printable",
		"ours: [a]\nteams: [{name: " + strings.Repeat("a", 65) + "}]": "printable",
		"ours: [a]\nteams: [{name: a, match: [{}]}]":                  "matches everything",
		"ours: [a]\nteams: [{name: a, members: [x]}]":                 "members",
		"ours: [a]\nteams: [{name: a, match: [{nmae: x}]}]":           "nmae",
	} {
		d := yaml.NewDecoder(strings.NewReader(text))
		d.KnownFields(true)
		o := &Ownership{}
		err := d.Decode(o)
		if err == nil {
			err = o.Check()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
	}
}

// A second discover decides again what ownership decided, and keeps what
// people did.
func TestOwnershipMerge(t *testing.T) {
	t.Parallel()
	entry := func(id string, include bool, reason, team string) Resource {
		return Resource{Type: "aws_sqs_queue", ID: id, Include: include, Reason: reason, Team: team}
	}
	sec := report.TeamPrefix + "security"
	unclear := report.UnclearPrefix + "no team claims it"
	unclearIn := unclear + report.UnclearIncluded
	f := &File{Version: Version, Defaults: Defaults{Include: true}, Resources: []Resource{
		entry("now-ours", false, sec, "security"),
		entry("now-theirs", true, "", ""),
		entry("person-includes", true, sec, "security"),
		entry("person-excludes", false, "", "payments"),
		entry("unclear-in", true, unclearIn, ""),
		entry("person-excludes-unclear", false, unclearIn, ""),
		entry("person-includes-unclear", true, unclear, ""),
	}}
	f.Refresh = Refresh{Defaults: true, Ownership: true}
	listed := []Resource{
		entry("now-ours", true, "", "payments"),
		entry("now-theirs", false, sec, "security"),
		entry("person-includes", false, sec, "security"),
		entry("person-excludes", true, "", "payments"),
		entry("unclear-in", false, sec, "security"),
		entry("person-excludes-unclear", true, unclearIn, ""),
		entry("person-includes-unclear", false, unclear, ""),
	}
	f.Merge(listed, nil)
	want := map[string]Resource{
		"now-ours":                entry("now-ours", true, "", "payments"),
		"now-theirs":              entry("now-theirs", false, sec, "security"),
		"person-includes":         entry("person-includes", true, sec, "security"),
		"person-excludes":         entry("person-excludes", false, "", "payments"),
		"unclear-in":              entry("unclear-in", false, sec, "security"),
		"person-excludes-unclear": entry("person-excludes-unclear", false, unclearIn, ""),
		"person-includes-unclear": entry("person-includes-unclear", true, unclear, ""),
	}
	for _, r := range f.Resources {
		w := want[r.ID]
		if r.Include != w.Include || r.Reason != w.Reason || r.Team != w.Team {
			t.Errorf("%s: got include=%v reason=%q team=%q, want %v %q %q", r.ID, r.Include, r.Reason, r.Team, w.Include, w.Reason, w.Team)
		}
	}
	// Without an ownership section nothing of it is decided again.
	g := &File{Version: Version, Defaults: Defaults{Include: true}, Resources: []Resource{entry("a", false, sec, "security")}}
	g.Refresh = Refresh{Defaults: true}
	g.Merge([]Resource{entry("a", true, "", "")}, nil)
	if g.Resources[0].Include || g.Resources[0].Team != "security" {
		t.Errorf("got %+v", g.Resources[0])
	}
}

func TestNewFileKeepsTheUnclearReason(t *testing.T) {
	t.Parallel()
	reason := report.UnclearPrefix + "no team claims it" + report.UnclearIncluded
	f := NewFile([]Resource{{Type: "aws_sqs_queue", ID: "a", Include: true, Reason: reason}})
	if !f.Resources[0].Include || f.Resources[0].Reason != reason {
		t.Errorf("got %+v", f.Resources[0])
	}
}

// Parts are found from what the listing holds, on each cloud.
func TestParentsOf(t *testing.T) {
	t.Parallel()
	account := "/subscriptions/s/resourceGroups/rg"
	storage := account + "/providers/Microsoft.Storage/storageAccounts/logs"
	items := []OwnedItem{
		item(global, "aws_iam_role", "app", nil, nil),
		item(global, "aws_iam_role_policy_attachment", "app/arn:x", nil, map[string]string{"role": "app"}),
		item(region, "aws_sns_topic", "arn:aws:sns:eu-west-2:1:t", nil, nil),
		item(region, "aws_sns_topic_subscription", "arn:aws:sns:eu-west-2:1:t:uuid", nil, nil),
		item("azurerm/s/global", "azurerm_resource_group", account, nil, nil),
		item("azurerm/s/global", "azurerm_storage_account", storage, nil, nil),
		item("azurerm/s/global", "azurerm_storage_container", storage+"/blobServices/default/containers/c", nil, nil),
		item("google/p/global", "google_storage_bucket", "b", nil, nil),
		item("google/p/global", "google_storage_bucket_iam_member", "b/b roles/storage.admin user:a@b.c", nil, nil),
		item(region, "aws_ecr_repository", "team", nil, nil),
		item(region, "aws_ecr_repository", "team/app", nil, nil),
		item("aws/222222222222/global", "aws_iam_role_policy", "app:inline", nil, nil),
	}
	want := []int{-1, 0, -1, 2, -1, -1, 5, -1, 7, -1, -1, -1}
	if got := parentsOf(items, []string{"/subscriptions/"}); !slices.Equal(got, want) {
		t.Errorf("parents %v, want %v", got, want)
	}
}

// An equal ID makes no part: the two are resources of their own.
func TestEqualIDsAreNotParts(t *testing.T) {
	t.Parallel()
	items := []OwnedItem{
		item(region, "aws_sagemaker_endpoint", "model", nil, nil),
		item(region, "aws_sagemaker_endpoint_configuration", "model", nil, nil),
		item(region, "aws_iot_thing", "sensor", nil, nil),
		item(region, "aws_iot_thing_group", "sensor", nil, nil),
		item(region, "aws_iot_thing_type", "sensor", nil, nil),
		item("google/p/z", "google_compute_instance", "web", nil, nil),
		item("google/p/z", "google_compute_instance_template", "web", nil, nil),
		item("google/p/z", "google_compute_instance_group", "web", nil, nil),
		item(global, "aws_lb", "arn:lb/x", nil, nil),
		item(global, "aws_lb_target_group", "arn:lb/x", nil, nil),
	}
	for i, p := range parentsOf(items, nil) {
		if p >= 0 {
			t.Errorf("%s is a part of %s, though only their IDs are equal", items[i].Type, items[p].Type)
		}
	}
	for _, it := range items {
		if names := parentNames(it); len(names) != 0 {
			t.Errorf("%s may be a part of %v", it.Type, names)
		}
	}
}
