// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The lister records each policy by its ID, named after its description,
// with whether it is a default policy, in one call.
func TestRecordDlmListsLifecyclePolicies(t *testing.T) {
	t.Parallel()
	calls := 0
	ctx := useFakeAPI(t, func(call apiCall) string {
		if call.Path != "/policies" {
			return recordUnexpected(t, call)
		}
		calls++
		return `{"Policies":[
			{"PolicyId":"policy-0123456789abcdef0","Description":"Daily snapshots","State":"ENABLED","PolicyType":"EBS_SNAPSHOT_MANAGEMENT"},
			{"PolicyId":"policy-0fedcba9876543210","Description":"Default EBS snapshots","DefaultPolicy":true},
			{"PolicyId":"policy-00000000000000001"}]}`
	})

	resources, err := listChecked(ctx, t, &DlmLister{}, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_dlm_lifecycle_policy", "policy-0123456789abcdef0", "Daily snapshots", map[string]string{"default": "false"}},
		recordedResource{"aws_dlm_lifecycle_policy", "policy-0fedcba9876543210", "Default EBS snapshots", map[string]string{"default": "true"}},
		recordedResource{"aws_dlm_lifecycle_policy", "policy-00000000000000001", "policy-00000000000000001", map[string]string{"default": "false"}},
	)
	if calls != 1 {
		t.Errorf("made %d calls, want 1", calls)
	}
}

func TestRecordDlmReturnsErrors(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(apiCall) string { return recordJSONError("AccessDeniedException") })

	assertRecordedError(t, listError(ctx, &DlmLister{}), "AccessDeniedException")
}
