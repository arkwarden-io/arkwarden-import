// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssoadmin"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// SsoAdminLister lists the permission sets of the IAM Identity Center
// instances of the region (service ssoadmin).
type SsoAdminLister struct {
	Service
}

// List finds the region's IAM Identity Center instances, then lists each
// one's permission sets, which ListPermissionSets gives as ARNs, so nothing
// is read per permission set. Each is recorded by its ARN, which is what
// CloudFormation and Cloud Control name it by, named after the ID at the
// end of it, with its instance's ARN as instance_arn: the catalogue builds
// Terraform's import ID, <permission set ARN>,<instance ARN>, from the two.
// A region without an instance has nothing to list.
func (g *SsoAdminLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *SsoAdminLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := ssoadmin.NewFromConfig(config)
	var instances []string
	for page, err := range pagesOf(g.Context(), ssoadmin.NewListInstancesPaginator(client, &ssoadmin.ListInstancesInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, instance := range page.Instances {
			instances = append(instances, aws.ToString(instance.InstanceArn))
		}
	}
	for _, instance := range instances {
		if err := g.listPermissionSets(client, instance); err != nil {
			return err
		}
	}
	return nil
}

// listPermissionSets records the permission sets of one instance.
func (g *SsoAdminLister) listPermissionSets(client *ssoadmin.Client, instance string) error {
	input := &ssoadmin.ListPermissionSetsInput{InstanceArn: aws.String(instance)}
	for page, err := range pagesOf(g.Context(), ssoadmin.NewListPermissionSetsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, arn := range page.PermissionSets {
			name := arn[strings.LastIndex(arn, "/")+1:]
			g.Resources = append(g.Resources, harvest.Record(
				arn,
				name,
				"aws_ssoadmin_permission_set",
				"aws",
				map[string]string{"instance_arn": instance}))
		}
	}
	return nil
}
