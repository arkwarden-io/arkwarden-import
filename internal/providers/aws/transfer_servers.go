// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/transfer"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// TransferLister lists the region's Transfer Family servers (service
// transfer).
type TransferLister struct {
	Service
}

// List records each server by its ARN, as Cloud Control and CloudFormation
// name it, named after its server ID: the catalogue builds Terraform's import
// ID, the server ID, from the ARN. One ListServers call a page lists them,
// so nothing is read per server. A server's host keys aren't readable, so
// the configuration never has them.
func (g *TransferLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *TransferLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := transfer.NewFromConfig(config)
	for page, err := range pagesOf(g.Context(), transfer.NewListServersPaginator(client, &transfer.ListServersInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, server := range page.Servers {
			g.Resources = append(g.Resources, harvest.RecordBare(aws.ToString(server.Arn), aws.ToString(server.ServerId), "aws_transfer_server", "aws"))
		}
	}
	return nil
}
