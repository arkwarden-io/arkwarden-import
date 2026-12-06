// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package google

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

// Log sinks and Cloud Tasks queues come from the one Cloud Asset search
// the other types share, with no call of their own: a project's sinks, in
// global, with the project's number swapped for its ID, and its queues in
// the region they are in. The sinks Cloud Logging creates are left out by
// default.
func TestCloudAssetListsSinksAndQueues(t *testing.T) {
	results := []map[string]any{
		asset("logging.googleapis.com/LogSink", "//logging.googleapis.com/projects/123456789012/sinks/audit", "global", nil),
		asset("logging.googleapis.com/LogSink", "//logging.googleapis.com/projects/123456789012/sinks/_Default", "global", nil),
		asset("logging.googleapis.com/LogSink", "//logging.googleapis.com/projects/123456789012/sinks/_Required", "global", nil),
		asset("cloudtasks.googleapis.com/Queue", "//cloudtasks.googleapis.com/projects/acme-prod/locations/us-central1/queues/emails", "us-central1", nil),
	}
	cat := catalogue.MustBuiltin("google")

	search := &fakeAssetSearch{results: results, perPage: 500}
	got := byID(listAssets(t, search, nil, ""))
	if len(got) != 3 {
		t.Fatalf("global: got %v, want the three sinks", got)
	}
	audit := got["projects/acme-prod/sinks/audit"]
	if audit.Address.Type != "google_logging_project_sink" || audit.Observed.Attributes["asset.project"] != "acme-prod" {
		t.Fatalf("audit: %+v", audit)
	}
	if id, ok, _ := cat.ImportID(audit.Address.Type, audit.Observed.ID, audit.Observed.Attributes); !ok || id != "projects/acme-prod/sinks/audit" {
		t.Errorf("sink import ID: %q", id)
	}
	if reason := cat.Skipped(audit.Address.Type, audit.Observed.ID, audit.Observed.Attributes); reason != "" {
		t.Errorf("a sink of the project's is left out: %s", reason)
	}
	for _, name := range []string{"_Default", "_Required"} {
		r := got["projects/acme-prod/sinks/"+name]
		if cat.Skipped(r.Address.Type, r.Observed.ID, r.Observed.Attributes) == "" {
			t.Errorf("%s isn't left out by default", name)
		}
	}
	if len(search.requests) != 1 {
		t.Errorf("want one search for the sinks and queues, got %d", len(search.requests))
	}

	got = byID(listAssets(t, &fakeAssetSearch{results: results, perPage: 500}, nil, "us-central1"))
	queue, ok := got["projects/acme-prod/locations/us-central1/queues/emails"]
	if len(got) != 1 || !ok || queue.Address.Type != "google_cloud_tasks_queue" {
		t.Fatalf("us-central1: got %v, want the queue", got)
	}
	if id, ok, _ := cat.ImportID(queue.Address.Type, queue.Observed.ID, queue.Observed.Attributes); !ok || id != queue.Observed.ID {
		t.Errorf("queue import ID: %q", id)
	}
}
