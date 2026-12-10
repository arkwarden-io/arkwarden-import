// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"fmt"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

const recordCodePipelineWebhook = "arn:aws:codepipeline:us-east-1:123456789012:webhook:"

// The lister lists pipelines by name, then webhooks by ARN, each across
// pages.
func TestRecordCodePipelineListsPipelinesAndWebhooks(t *testing.T) {
	t.Parallel()
	ctx := useFakeCBOR(t, func(call apiCall) string {
		switch call.Op {
		case "ListPipelines":
			if recordSecondPage(call) {
				return `{"pipelines":[{"name":"api","version":1,"pipelineType":"V2"}]}`
			}
			return fmt.Sprintf(`{"pipelines":[{"name":"web","version":4,"pipelineType":"V1"}],"nextToken":%q}`, nextPageToken)
		case "ListWebhooks":
			if recordSecondPage(call) {
				return `{"webhooks":[{"arn":"` + recordCodePipelineWebhook + `api-push","url":"https://hooks.example/2"}]}`
			}
			return fmt.Sprintf(`{"webhooks":[{"arn":"%sweb-push","url":"https://hooks.example/1"}],"NextToken":%q}`,
				recordCodePipelineWebhook, nextPageToken)
		}
		return recordUnexpected(t, call)
	})
	g := &CodePipelineLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_codepipeline", "web", "web", nil},
		recordedResource{"aws_codepipeline", "api", "api", nil},
		recordedResource{"aws_codepipeline_webhook", recordCodePipelineWebhook + "web-push", "web-push", nil},
		recordedResource{"aws_codepipeline_webhook", recordCodePipelineWebhook + "api-push", "api-push", nil},
	)
}

// A list that fails leaves out only its kind, and the listing reads as
// partial.
func TestRecordCodePipelineKeepsTheKindsThatListed(t *testing.T) {
	t.Parallel()
	assertKindFailures(t, func() harvest.Lister { return &CodePipelineLister{} },
		func(t *testing.T, failing string) context.Context {
			return useFakeCBOR(t, func(call apiCall) string {
				if call.Op == failing {
					return recordJSONError("AccessDeniedException")
				}
				switch call.Op {
				case "ListPipelines":
					return `{"pipelines":[{"name":"web"}]}`
				case "ListWebhooks":
					return `{"webhooks":[{"definition":{"name":"web-push"},"url":"https://example.com/hook","arn":"` + recordCodePipelineWebhook + `web-push"}]}`
				}
				return recordUnexpected(t, call)
			})
		},
		"AccessDeniedException",
		kindFailure{"ListPipelines", "aws_codepipeline"},
		kindFailure{"ListWebhooks", "aws_codepipeline_webhook"},
	)
}
