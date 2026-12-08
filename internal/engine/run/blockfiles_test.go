// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package run

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// A resource goes in the file its import names, which may be main.tf, the
// one reserved file a root's resources may go in; the other files a root
// keeps something else in are left to the engine.
func TestBlockFiles(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "aws_vpc", Name: "this", File: "main.tf"},
		{Type: "aws_s3_bucket", Name: "logs", File: "s3.tf"},
		{Type: "aws_sqs_queue", Name: "a", File: "locals.tf"},
		{Type: "aws_sns_topic", Name: "a", File: "topics.tfvars"},
		{Type: "aws_kms_key", Name: "a"},
	}
	got := BlockFiles(imports, []ModuleCall{{Name: "logs", Resources: []string{"aws_s3_bucket.logs"}}})
	want := map[string]string{"aws_vpc.this": "main.tf", "aws_s3_bucket.logs": "s3.tf", "module.logs": "s3.tf"}
	if len(got) != len(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for address, file := range want {
		if got[address] != file {
			t.Errorf("%s: got %q, want %q", address, got[address], file)
		}
	}
}
