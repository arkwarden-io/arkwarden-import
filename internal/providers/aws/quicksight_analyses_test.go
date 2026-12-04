// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

func recordQuickSightAPI(t *testing.T, listAnswer func(second bool) string) func(apiCall) string {
	return func(call apiCall) string {
		switch {
		case call.Op == "GetCallerIdentity":
			return recordCallerIdentity
		case call.Path == "/accounts/123456789012/analyses":
			return listAnswer(recordSecondPage(call))
		}
		return recordUnexpected(t, call)
	}
}

// The lister lists the analyses of the caller's account, by ID, named
// <name>_<ID>, with the account, across pages, and leaves out a deleted
// one.
func TestRecordQuickSightListsAnalyses(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, recordQuickSightAPI(t, func(second bool) string {
		if second {
			return `{"AnalysisSummaryList":[{"AnalysisId":"b2","Name":"costs","Status":"UPDATE_SUCCESSFUL"}]}`
		}
		return `{"AnalysisSummaryList":[
			{"AnalysisId":"a1","Name":"sales","Status":"CREATION_SUCCESSFUL"},
			{"AnalysisId":"c3","Name":"old","Status":"DELETED"}],"NextToken":"` + nextPageToken + `"}`
	}))
	g := &QuickSightLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_quicksight_analysis", "a1", "sales_a1", map[string]string{"account_id": "123456789012"}},
		recordedResource{"aws_quicksight_analysis", "b2", "costs_b2", map[string]string{"account_id": "123456789012"}},
	)
}

// An edition that has no analyses has nothing to list.
func TestRecordQuickSightListsNothingWithoutAnalyses(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, recordQuickSightAPI(t, func(bool) string {
		return recordJSONError(quickSightNoAnalyses)
	}))
	g := &QuickSightLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})

	if err != nil || len(resources) != 0 {
		t.Errorf("got %v, %v; want nothing and no error", resources, err)
	}
}

func TestRecordQuickSightReturnsErrors(t *testing.T) {
	t.Parallel()
	t.Run("the account", func(t *testing.T) {
		ctx := useFakeAPI(t, func(call apiCall) string {
			if call.Op != "GetCallerIdentity" {
				return recordUnexpected(t, call)
			}
			return recordQueryError("https://sts.amazonaws.com/doc/2011-06-15/", "AccessDenied")
		})
		g := &QuickSightLister{}

		assertRecordedError(t, listError(ctx, g), "AccessDenied")
	})
	t.Run("ListAnalyses", func(t *testing.T) {
		ctx := useFakeAPI(t, recordQuickSightAPI(t, func(bool) string {
			return recordJSONError("AccessDeniedException")
		}))
		g := &QuickSightLister{}

		assertRecordedError(t, listError(ctx, g), "AccessDeniedException")
	})
}
