// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"fmt"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The lister lists repositories by name, then approval rule templates by
// name, each across pages.
func TestRecordCodeCommitListsRepositoriesAndTemplates(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(call apiCall) string {
		switch call.Op {
		case "ListRepositories":
			if recordSecondPage(call) {
				return `{"repositories":[{"repositoryName":"infra","repositoryId":"r-3"}]}`
			}
			return fmt.Sprintf(`{"repositories":[
				{"repositoryName":"web","repositoryId":"r-1"},
				{"repositoryName":"api","repositoryId":"r-2"}],"nextToken":%q}`, nextPageToken)
		case "ListApprovalRuleTemplates":
			if recordSecondPage(call) {
				return `{"approvalRuleTemplateNames":["security-review"]}`
			}
			return fmt.Sprintf(`{"approvalRuleTemplateNames":["two-approvers"],"nextToken":%q}`, nextPageToken)
		}
		return recordUnexpected(t, call)
	})
	g := &CodeCommitLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_codecommit_repository", "web", "web", nil},
		recordedResource{"aws_codecommit_repository", "api", "api", nil},
		recordedResource{"aws_codecommit_repository", "infra", "infra", nil},
		recordedResource{"aws_codecommit_approval_rule_template", "two-approvers", "two-approvers", nil},
		recordedResource{"aws_codecommit_approval_rule_template", "security-review", "security-review", nil},
	)
}

// A list that fails leaves out only its kind, and the listing reads as
// partial.
func TestRecordCodeCommitKeepsTheKindsThatListed(t *testing.T) {
	t.Parallel()
	assertKindFailures(t, func() harvest.Lister { return &CodeCommitLister{} },
		func(t *testing.T, failing string) context.Context {
			return useFakeAPI(t, func(call apiCall) string {
				if call.Op == failing {
					return recordJSONError("AccessDeniedException")
				}
				switch call.Op {
				case "ListRepositories":
					return `{"repositories":[{"repositoryName":"web","repositoryId":"r-1"}]}`
				case "ListApprovalRuleTemplates":
					return `{"approvalRuleTemplateNames":["two-approvers"]}`
				}
				return recordUnexpected(t, call)
			})
		},
		"AccessDeniedException",
		kindFailure{"ListRepositories", "aws_codecommit_repository"},
		kindFailure{"ListApprovalRuleTemplates", "aws_codecommit_approval_rule_template"},
	)
}
