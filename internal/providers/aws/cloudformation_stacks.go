// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// CloudFormationLister lists the CloudFormation stacks, stack sets and
// stack set instances of a region (service cloudformation).
type CloudFormationLister struct {
	Service
	// parts gathers the parts of the listing that failed.
	parts harvest.Parts
}

// List lists the stacks, then each stack set followed by its
// instances, the stacks and the stack sets each on its own: a list that
// fails leaves out only its kind, and the listing reads as partial (see
// listKinds). A stack set whose instances can't be read is still recorded,
// with those read before the failure, and the failure makes the listing
// partial (see harvest.Parts); a set deleted since it was listed has none.
// Both lists failing fails the service.
func (g *CloudFormationLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *CloudFormationLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := cloudformation.NewFromConfig(config)
	return listKinds(&g.parts,
		kindList{"stacks", func() error { return g.listStacks(client) }},
		kindList{"stack sets", func() error { return g.listStackSets(client) }},
	)
}

// listStacks records every stack but the deleted ones, nested stacks
// included, by stack ID, with its name: the catalogue leaves out by name
// the stacks AWS services deploy and manage (Elastic Beanstalk's, a stack
// set's, Service Catalog's). The request asks only for the live stacks, so
// that 90 days of deleted ones aren't paged through; a deleted stack in the
// answer is still left out.
func (g *CloudFormationLister) listStacks(client *cloudformation.Client) error {
	for page, err := range pagesOf(g.Context(), cloudformation.NewListStacksPaginator(client, &cloudformation.ListStacksInput{StackStatusFilter: liveStackStatuses}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, stack := range page.StackSummaries {
			if stack.StackStatus == cftypes.StackStatusDeleteComplete {
				continue
			}
			name := aws.ToString(stack.StackName)
			g.Resources = append(g.Resources, harvest.Record(
				aws.ToString(stack.StackId), name, "aws_cloudformation_stack", "aws", map[string]string{"name": name}))
		}
	}
	return nil
}

// listStackSets records every stack set but the deleted ones by its name,
// which is the ID Terraform gives a stack set and imports it by, each
// followed by its instances, recorded as <set name>,<account>,<region>.
// Both lists are read across pages.
func (g *CloudFormationLister) listStackSets(client *cloudformation.Client) error {
	for page, err := range pagesOf(g.Context(), cloudformation.NewListStackSetsPaginator(client, &cloudformation.ListStackSetsInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, set := range page.Summaries {
			if set.Status == cftypes.StackSetStatusDeleted {
				continue
			}
			name := aws.ToString(set.StackSetName)
			mark := len(g.Resources)
			g.Resources = append(g.Resources, harvest.RecordBare(name, name, "aws_cloudformation_stack_set", "aws"))
			// A call per stack set, for instances the import may not keep.
			if !g.Wants("aws_cloudformation_stack_set_instance") {
				continue
			}
			err := g.listStackInstances(client, name)
			if !dropIfGone(&g.Resources, mark, err) {
				g.parts.Add(awsCodes, "the instances of stack set "+name, err)
			}
		}
	}
	return nil
}

// listStackInstances records the instances of the stack set setName as
// <set name>,<account>,<region>, Terraform's import ID for an instance
// deployed to an account.
func (g *CloudFormationLister) listStackInstances(client *cloudformation.Client, setName string) error {
	input := &cloudformation.ListStackInstancesInput{StackSetName: aws.String(setName)}
	for page, err := range pagesOf(g.Context(), cloudformation.NewListStackInstancesPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, instance := range page.Summaries {
			id := strings.Join([]string{setName, aws.ToString(instance.Account), aws.ToString(instance.Region)}, ",")
			g.Resources = append(g.Resources, harvest.RecordBare(id, id, "aws_cloudformation_stack_set_instance", "aws"))
		}
	}
	return nil
}
