// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrock"
	bedrocktypes "github.com/aws/aws-sdk-go-v2/service/bedrock/types"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// BedrockLister lists the region's Bedrock guardrails (service bedrock).
type BedrockLister struct {
	Service
}

// List records each guardrail by its ARN, as Cloud Control and
// CloudFormation name it, named after the guardrail, with its version: the
// catalogue builds Terraform's import ID, <guardrail ID>,<version>, from
// the two. Without a guardrail to ask about, ListGuardrails lists each
// one's working draft, which is the version Terraform manages, so one call
// a page lists them all and nothing is read per guardrail. A guardrail
// that is being deleted is left out.
func (g *BedrockLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *BedrockLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := bedrock.NewFromConfig(config)
	for page, err := range pagesOf(g.Context(), bedrock.NewListGuardrailsPaginator(client, &bedrock.ListGuardrailsInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, guardrail := range page.Guardrails {
			if guardrail.Status == bedrocktypes.GuardrailStatusDeleting {
				continue
			}
			g.Resources = append(g.Resources, harvest.Record(
				aws.ToString(guardrail.Arn),
				aws.ToString(guardrail.Name),
				"aws_bedrock_guardrail",
				"aws",
				map[string]string{"version": aws.ToString(guardrail.Version)}))
		}
	}
	return nil
}
