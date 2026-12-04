// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The lister records each server by its ARN, named after its server ID, across
// pages, with one call a page.
func TestRecordTransferListsServers(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(call apiCall) string {
		if call.Op != "ListServers" {
			return recordUnexpected(t, call)
		}
		if recordSecondPage(call) {
			return `{"Servers":[{"Arn":"arn:aws:transfer:us-east-1:123456789012:server/s-2222222222222222b","ServerId":"s-2222222222222222b","State":"OFFLINE"}]}`
		}
		return `{"Servers":[{"Arn":"arn:aws:transfer:us-east-1:123456789012:server/s-1111111111111111a","ServerId":"s-1111111111111111a","State":"ONLINE"}],"NextToken":"` + nextPageToken + `"}`
	})
	g := &TransferLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_transfer_server", "arn:aws:transfer:us-east-1:123456789012:server/s-1111111111111111a", "s-1111111111111111a", nil},
		recordedResource{"aws_transfer_server", "arn:aws:transfer:us-east-1:123456789012:server/s-2222222222222222b", "s-2222222222222222b", nil},
	)
}

func TestRecordTransferReturnsErrors(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(apiCall) string {
		return recordJSONError("AccessDeniedException")
	})
	g := &TransferLister{}

	assertRecordedError(t, listError(ctx, g), "AccessDeniedException")
}
