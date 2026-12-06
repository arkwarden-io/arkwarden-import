// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// writeOwnedOut writes an output directory whose report names the owner of
// an imported, a left-out and an excluded resource (one of them by a key
// the default keys don't have), and whose saved inventory also lists a
// resource the report doesn't name, with an owner tag, and one without.
func writeOwnedOut(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	r := &report.Report{}
	r.Tool = report.Component{Name: "arkwarden-import", Version: "v0.1.0"}
	r.Engine = report.Component{Name: "terraform", Version: "1.17.0"}
	r.Provider = report.Provider{Source: "hashicorp/aws", Constraint: "~> 6.0"}
	r.Directories = []report.Directory{{
		Path:     "aws/123456789012/eu-west-2",
		Scope:    scope,
		Imported: []report.Resource{{Address: "aws_s3_bucket.logs", ID: "logs-bucket", Owner: "payments"}},
		LeftOut:  []report.LeftOut{{Address: "aws_sqs_queue.jobs", ID: "jobs", Owner: "platform"}},
	}}
	r.Excluded = []report.Excluded{{Type: "aws_vpc", ID: "vpc-state", Reason: "managed by terraform", Scope: scope, Owner: report.OwnerTerraformState, OwnedBy: "network"}}
	r.AddDiscovered(scope, 5)
	r.Finish(map[string]int{"aws_s3_bucket": 1, "aws_sqs_queue": 1, "aws_vpc": 1}, nil, false)
	if err := r.WriteFiles(out); err != nil {
		t.Fatal(err)
	}
	inventory := map[string]any{
		"version": 2, "provider": "aws", "scope": scope, "services": []string{"s3", "sqs", "vpc", "sns"},
		"records": []map[string]any{
			{"service": "s3", "provider": "aws", "type": "aws_s3_bucket", "id": "logs-bucket", "name": "logs",
				"tags": map[string]string{"squad": "payments", "env": "prod"}},
			{"service": "sqs", "provider": "aws", "type": "aws_sqs_queue", "id": "jobs", "name": "jobs",
				"tags": map[string]string{"squad": "platform"}},
			{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-state", "name": "main",
				"tags": map[string]string{"squad": "network"}},
			{"service": "sns", "provider": "aws", "type": "aws_sns_topic", "id": "topic-owned", "name": "alerts",
				"tags": map[string]string{"Owner": "sre", "env": "prod"}},
			{"service": "sns", "provider": "aws", "type": "aws_sns_topic", "id": "topic-plain", "name": "plain",
				"tags": map[string]string{"env": "prod"}},
		},
	}
	content, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, inventoryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aws-0123456789abcdef.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestInventoryNamesWhoOwnsEachResource(t *testing.T) {
	t.Parallel()
	out := writeOwnedOut(t)
	got := map[string]string{}
	for _, res := range decodeInventory(t, build(t, Options{Out: out, Document: DocInventory})).Resources {
		got[res.ID] = res.OwnedBy
	}
	want := map[string]string{
		"logs-bucket": "payments", "jobs": "platform", "vpc-state": "network",
		"topic-owned": "sre", "topic-plain": "",
	}
	for id, owner := range want {
		if got[id] != owner {
			t.Errorf("%s: owned_by %q, want %q", id, got[id], owner)
		}
	}
	// What manages a resource is its own field and is not changed.
	for _, res := range decodeInventory(t, build(t, Options{Out: out, Document: DocInventory})).Resources {
		if res.ID == "vpc-state" && res.Owner != report.OwnerTerraformState {
			t.Errorf("vpc-state owner %q", res.Owner)
		}
	}
}

func TestInventoryOmitsOwnerWhenNoneIsKnown(t *testing.T) {
	t.Parallel()
	content := build(t, Options{Out: writeOwnedOut(t), Document: DocInventory})
	var raw struct {
		Resources []map[string]any `json:"resources"`
	}
	if err := json.Unmarshal(content, &raw); err != nil {
		t.Fatal(err)
	}
	for _, res := range raw.Resources {
		_, has := res["owned_by"]
		if want := res["id"] != "topic-plain"; has != want {
			t.Errorf("%v: owned_by present %v, want %v", res["id"], has, want)
		}
	}
}

func TestOCSFInventoryUsesOCSFsOwner(t *testing.T) {
	t.Parallel()
	got := map[string]*ocsfOwner{}
	for _, e := range decodeOCSF(t, build(t, Options{Out: writeOwnedOut(t), Document: DocOCSFInventory})).Events {
		for _, res := range e.Resources {
			got[res.UID] = res.Owner
			for _, l := range res.Labels {
				if l == "owner:payments" || l == "owner:sre" {
					t.Errorf("%s: the owner is a label: %v", res.UID, res.Labels)
				}
			}
		}
	}
	for uid, name := range map[string]string{"logs-bucket": "payments", "jobs": "platform", "vpc-state": "network", "topic-owned": "sre"} {
		if got[uid] == nil || got[uid].Name != name {
			t.Errorf("%s: owner %+v, want %q", uid, got[uid], name)
		}
	}
	if got["topic-plain"] != nil {
		t.Errorf("topic-plain has the owner %+v", got["topic-plain"])
	}
}

// A tag that doesn't stay in the export doesn't give the owner away.
func TestOwnerFollowsTheTagRedaction(t *testing.T) {
	t.Parallel()
	out := writeOwnedOut(t)
	for name, opts := range map[string]Options{
		"all tags dropped":  {DropAllTags: true},
		"the owner dropped": {DropTags: []string{"squad", "Owner"}},
	} {
		for _, document := range []string{DocInventory, DocOCSFInventory} {
			opts.Out, opts.Document = out, document
			content := string(build(t, opts))
			for _, owner := range []string{"payments", "platform", "network", "sre"} {
				if strings.Contains(content, `"`+owner+`"`) {
					t.Errorf("%s, %s: holds the owner %q:\n%s", name, document, owner, content)
				}
			}
		}
	}
}
