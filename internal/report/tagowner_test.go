// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTagOwner(t *testing.T) {
	tests := []struct {
		name string
		tags map[string]string
		keys []string
		want string
	}{
		{"no tags", nil, nil, ""},
		{"owner", map[string]string{"owner": "web"}, nil, "web"},
		{"Owner", map[string]string{"Owner": "web"}, nil, "web"},
		{"team", map[string]string{"team": "data"}, nil, "data"},
		{"first key wins", map[string]string{"team": "data", "owner": "web"}, nil, "web"},
		{"an empty tag is skipped", map[string]string{"owner": "", "team": "data"}, nil, "data"},
		{"other tags say nothing", map[string]string{"env": "prod"}, nil, ""},
		{"own keys replace the defaults", map[string]string{"owner": "web", "cost-centre": "cc1"}, []string{"cost-centre"}, "cc1"},
		{"own keys, in order", map[string]string{"a": "1", "b": "2"}, []string{"b", "a"}, "2"},
		{"own keys leave out the defaults", map[string]string{"owner": "web"}, []string{"cost-centre"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TagOwner(tt.tags, tt.keys); got != tt.want {
				t.Errorf("TagOwner(%v, %v) = %q, want %q", tt.tags, tt.keys, got, tt.want)
			}
		})
	}
}

func ownersReport(keys []string) *Report {
	const scope = "aws/1/eu-west-2"
	r := &Report{
		Directories: []Directory{{Path: "aws/1/eu-west-2", Scope: scope,
			Imported: []Resource{
				{Address: "aws_sqs_queue.jobs", ID: "jobs"},
				{Address: "module.net.aws_vpc.this", ID: "vpc-1"},
				{Address: "aws_sns_topic.alerts", ID: "alerts"},
			},
			LeftOut: []LeftOut{{Address: "aws_lb.web", ID: "arn:lb"}},
		}},
		Excluded: []Excluded{{Type: "aws_s3_bucket", ID: "state", Reason: TerraformPrefix + " (s3://state)", Scope: scope, Owner: OwnerTerraformState}},
	}
	r.SetOwnerKeys(keys)
	for _, l := range []Listed{
		{Scope: scope, Type: "aws_sqs_queue", ID: "jobs", Tags: map[string]string{"team": "data"}},
		{Scope: scope, Type: "aws_vpc", ID: "vpc-1", Tags: map[string]string{"Owner": "net", "team": "data"}},
		{Scope: scope, Type: "aws_sns_topic", ID: "alerts", Tags: map[string]string{"env": "prod"}},
		{Scope: scope, Type: "aws_lb", ID: "arn:lb", Tags: map[string]string{"owner": "web"}},
		{Scope: scope, Type: "aws_s3_bucket", ID: "state", Tags: map[string]string{"team": "data"}},
	} {
		r.AddListed(l)
	}
	r.Finish(nil, nil, false)
	return r
}

// importedOwner returns the owner of the imported resource at address.
func importedOwner(r *Report, address string) string {
	for _, res := range r.Directories[0].Imported {
		if res.Address == address {
			return res.Owner
		}
	}
	return "missing"
}

func TestOwnersOfResources(t *testing.T) {
	r := ownersReport(nil)
	d := r.Directories[0]
	// Owner is the first default key the resource has: Owner before team.
	for address, want := range map[string]string{"aws_sqs_queue.jobs": "data", "module.net.aws_vpc.this": "net", "aws_sns_topic.alerts": ""} {
		if got := importedOwner(r, address); got != want {
			t.Errorf("owner of %s = %q, want %q", address, got, want)
		}
	}
	if got := d.LeftOut[0].Owner; got != "web" {
		t.Errorf("left out owner = %q, want web", got)
	}
	if got := r.Excluded[0].OwnedBy; got != "data" {
		t.Errorf("excluded owned_by = %q, want data", got)
	}
	// What manages it is another thing, and stays.
	if got := r.Excluded[0].Owner; got != OwnerTerraformState {
		t.Errorf("excluded owner = %q, want it to stay what manages it", got)
	}

	want2 := []OwnerCount{
		{Owner: "", CoverageTotal: CoverageTotal{Discovered: 1, Imported: 1}},
		{Owner: "data", CoverageTotal: CoverageTotal{Discovered: 2, Imported: 1, Excluded: 1, Managed: 1}},
		{Owner: "net", CoverageTotal: CoverageTotal{Discovered: 1, Imported: 1}},
		{Owner: "web", CoverageTotal: CoverageTotal{Discovered: 1, LeftOut: 1}},
	}
	if !reflect.DeepEqual(r.Owners, want2) {
		t.Errorf("owners = %+v\nwant %+v", r.Owners, want2)
	}
	md := r.Markdown()
	for _, line := range []string{"## By owner", "| (no owner) | 1 | 1 | 0 | 0 | 0 | 1 |", "| `data` | 2 | 1 | 1 | 0 | 0 | 1 |"} {
		if !strings.Contains(md, line) {
			t.Errorf("report.md lacks %q:\n%s", line, md)
		}
	}
}

func TestOwnerKeysOfTheReport(t *testing.T) {
	r := ownersReport([]string{"env"})
	if len(r.Owners) != 2 || r.Owners[0].Owner != "" || r.Owners[1].Owner != "prod" {
		t.Errorf("owners by env = %+v, want no owner and prod", r.Owners)
	}
	if got := importedOwner(r, "aws_sns_topic.alerts"); got != "prod" {
		t.Errorf("alerts owner = %q, want prod", got)
	}
	if got := importedOwner(r, "aws_sqs_queue.jobs"); got != "" {
		t.Errorf("jobs owner = %q, want none: team isn't one of the keys", got)
	}
}

// With no owner among the tags, or no tags read, the report has no owner
// anywhere, as before.
func TestNoOwnersWithoutOwnerTags(t *testing.T) {
	r := &Report{Directories: []Directory{{Path: "p", Scope: "s", Imported: []Resource{{Address: "aws_sqs_queue.jobs", ID: "jobs"}}}}}
	r.AddListed(Listed{Scope: "s", Type: "aws_sqs_queue", ID: "jobs", Tags: map[string]string{"env": "prod"}})
	r.Finish(nil, nil, false)
	if r.Owners != nil || strings.Contains(r.Markdown(), "By owner") {
		t.Errorf("owners = %+v, want none", r.Owners)
	}
	out, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), `"owner"`) || strings.Contains(string(out), `"owned_by"`) || strings.Contains(string(out), `"owners"`) {
		t.Errorf("report.json has an owner: %s", out)
	}
}

func TestMergeKeepsOwnerKeys(t *testing.T) {
	a := &Report{}
	b := &Report{}
	b.SetOwnerKeys([]string{"env"})
	a.Merge(b)
	if !reflect.DeepEqual(a.ownerKeys, []string{"env"}) {
		t.Errorf("merged owner keys = %v", a.ownerKeys)
	}
}
