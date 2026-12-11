// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const (
	azapiBase = "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Easm/workspaces/w"
	azapiOld  = azapiBase + "?api-version=2023-04-01"
	azapiNew  = azapiBase + "?api-version=2024-10-01"
)

// An azapi resource is the same resource whatever API version its import ID
// ends with, so what an earlier import recorded with one is found again by
// the ID the run imports it with.
func TestAssignedAsIgnoresAPIVersion(t *testing.T) {
	t.Parallel()
	to := filepath.Join("out", "azure", "other")
	for _, tc := range []struct {
		name string
		had  engine.Managed
		ok   bool
	}{
		{"older version", engine.Managed{Type: "azapi_resource", ID: azapiOld, Address: "azapi_resource.w"}, true},
		{"same version", engine.Managed{Type: "azapi_resource", ID: azapiNew, Address: "azapi_resource.w"}, true},
		{"bare ID", engine.Managed{Type: "azapi_resource", ID: azapiBase, Address: "azapi_resource.w"}, true},
		{"another ID", engine.Managed{Type: "azapi_resource", ID: azapiBase + "x?api-version=2024-10-01", Address: "azapi_resource.x"}, false},
		{"another type", engine.Managed{Type: "aws_sqs_queue", ID: azapiOld, Address: "aws_sqs_queue.w"}, false},
	} {
		assigned := map[engine.External]string{engine.ResourceKey("azapi_resource", azapiNew): to}
		_, got, ok := assignedAs(assigned, tc.had)
		if ok != tc.ok || (ok && got != to) {
			t.Errorf("%s: got %q, %v; want found %v", tc.name, got, ok, tc.ok)
		}
	}
}

// A merged root holds an azapi resource whatever API version it imported
// it by, as its other uses, such as --incremental, ask for it by the ID of
// the run.
func TestHeldElsewhereMergedRootIgnoresAPIVersion(t *testing.T) {
	t.Parallel()
	m := newMemoryOutput("out")
	r := m.root(filepath.Join("out", "azure", "stack"))
	r.configured = true
	r.merge = &mergeCheckpoint{
		Merge:   report.Merge{Path: "azure/stack", Merged: true},
		Members: []mergeCheckpointMember{{Env: "dev", Path: "envs/dev/azure"}},
		Imports: map[string]map[string]string{"dev": {"azapi_resource.w": azapiOld}},
	}
	held, err := m.index().heldElsewhere(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := held[engine.ResourceKey("azapi_resource", azapiNew)]; got != "azure/stack" {
		t.Errorf("held by %q, want azure/stack", got)
	}
}

// A resource the merged root still has, by another API version, isn't one
// its removed block may hand over yet.
func TestMergedHandoversIgnoresAPIVersion(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	stack := filepath.Join(out, "azure", "stack")
	removal := rootfile.Removal{From: "azapi_resource.w", Resources: []rootfile.Departure{{Type: "azapi_resource", ID: azapiOld, Address: "azapi_resource.w", Root: "azure/other"}}}
	h := &handovers{out: out, merged: map[string][]rootfile.Removal{stack: {removal}}, generated: map[string]*engine.Result{}}
	h.record(filepath.Join(out, "azure", "other"), &engine.Result{Arrived: []rootfile.Arrival{{Type: "azapi_resource", ID: azapiOld, Root: "azure/stack", From: "azapi_resource.w"}}}, nil)
	members := []mergeMember{{env: "dev", handovers: h}}
	now := map[string]map[string]string{"dev": {"azapi_resource.w": azapiNew}}
	removals, incomplete, why := mergedHandovers(out, stack, members, now)
	if why != "" || len(removals) != 0 || len(incomplete) != 1 {
		t.Errorf("still in the merged root: %+v %+v %q", removals, incomplete, why)
	}
}

// What the stack merged has of an environment isn't new since the merge
// where the run imports it with another API version.
func TestNewSinceMergeIgnoresAPIVersion(t *testing.T) {
	t.Parallel()
	result := &engine.Result{Addresses: []engine.Managed{{Type: "azapi_resource", ID: azapiNew, Address: "azapi_resource.w"}}}
	if got := newSinceMerge(result, map[string]string{"azapi_resource.w": azapiOld}); len(got) != 0 {
		t.Errorf("new since the merge: %v", got)
	}
}
