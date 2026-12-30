// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dlm"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// DlmLister lists the region's Data Lifecycle Manager policies, which take
// and keep EBS snapshots and AMIs (service dlm).
type DlmLister struct {
	Service
}

// List records each policy by its ID, which Terraform imports it by, named
// after its description, with whether it is a default policy, which the
// catalogue leaves out. One GetLifecyclePolicies call, which has no pages,
// lists them all, so nothing is read per policy.
func (g *DlmLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *DlmLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	out, err := dlm.NewFromConfig(config).GetLifecyclePolicies(g.Context(), &dlm.GetLifecyclePoliciesInput{})
	if err != nil {
		return err
	}
	for _, policy := range out.Policies {
		id := aws.ToString(policy.PolicyId)
		name := aws.ToString(policy.Description)
		if name == "" {
			name = id
		}
		g.Resources = append(g.Resources, harvest.Record(id, name, "aws_dlm_lifecycle_policy", "aws", map[string]string{
			"default": strconv.FormatBool(aws.ToBool(policy.DefaultPolicy)),
		}))
	}
	return nil
}
