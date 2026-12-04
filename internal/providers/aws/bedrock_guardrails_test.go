// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The lister records each guardrail by its ARN, named after the guardrail,
// with its version, across pages, one call a page, and leaves out one that
// is being deleted.
func TestRecordBedrockListsGuardrails(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(call apiCall) string {
		if call.Path != "/guardrails" {
			return recordUnexpected(t, call)
		}
		if recordSecondPage(call) {
			return `{"guardrails":[{"arn":"arn:aws:bedrock:us-east-1:123456789012:guardrail/b2b2b2b2b2b2","id":"b2b2b2b2b2b2","name":"pii","status":"READY","version":"DRAFT"}]}`
		}
		return `{"guardrails":[
			{"arn":"arn:aws:bedrock:us-east-1:123456789012:guardrail/a1a1a1a1a1a1","id":"a1a1a1a1a1a1","name":"support-bot","status":"READY","version":"DRAFT"},
			{"arn":"arn:aws:bedrock:us-east-1:123456789012:guardrail/c3c3c3c3c3c3","id":"c3c3c3c3c3c3","name":"old","status":"DELETING","version":"DRAFT"}],
			"nextToken":"` + nextPageToken + `"}`
	})
	g := &BedrockLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_bedrock_guardrail", "arn:aws:bedrock:us-east-1:123456789012:guardrail/a1a1a1a1a1a1", "support-bot", map[string]string{"version": "DRAFT"}},
		recordedResource{"aws_bedrock_guardrail", "arn:aws:bedrock:us-east-1:123456789012:guardrail/b2b2b2b2b2b2", "pii", map[string]string{"version": "DRAFT"}},
	)
}

func TestRecordBedrockReturnsErrors(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(apiCall) string {
		return recordJSONError("AccessDeniedException")
	})
	g := &BedrockLister{}

	assertRecordedError(t, listError(ctx, g), "AccessDeniedException")
}
