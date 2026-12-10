// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// CodePipelineLister lists the region's CodePipeline pipelines and
// webhooks.
type CodePipelineLister struct {
	Service
}

// List lists the pipelines, then the webhooks, each on its own: a
// list that fails leaves out only its kind, and the listing reads as
// partial (see listKinds). Both lists failing fails the service.
func (g *CodePipelineLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *CodePipelineLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := codepipeline.NewFromConfig(config)
	return listKinds(&harvest.Parts{},
		kindList{"pipelines", func() error { return g.listPipelines(g.Context(), client) }},
		kindList{"webhooks", func() error { return g.listWebhooks(g.Context(), client) }},
	)
}

// listPipelines adds each pipeline as an aws_codepipeline, imported by its
// name.
func (g *CodePipelineLister) listPipelines(ctx context.Context, client *codepipeline.Client) error {
	for page, err := range pagesOf(ctx, codepipeline.NewListPipelinesPaginator(client, &codepipeline.ListPipelinesInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, pipeline := range page.Pipelines {
			name := aws.ToString(pipeline.Name)
			g.Resources = append(g.Resources, harvest.RecordBare(name, name, "aws_codepipeline", "aws"))
		}
	}
	return nil
}

// listWebhooks adds each webhook as an aws_codepipeline_webhook, imported
// by its ARN, named after the webhook's name, which the ARN ends with.
func (g *CodePipelineLister) listWebhooks(ctx context.Context, client *codepipeline.Client) error {
	for page, err := range pagesOf(ctx, codepipeline.NewListWebhooksPaginator(client, &codepipeline.ListWebhooksInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, webhook := range page.Webhooks {
			arn := aws.ToString(webhook.Arn)
			g.Resources = append(g.Resources, harvest.RecordBare(arn, cloudControlName(arn), "aws_codepipeline_webhook", "aws"))
		}
	}
	return nil
}
