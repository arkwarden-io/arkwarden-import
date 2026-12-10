// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// elastiCacheDeleting is the status ElastiCache gives clusters and
// replication groups while it deletes them; they are left out, since they
// are gone before Terraform could import them.
const elastiCacheDeleting = "deleting"

// ElastiCacheLister lists a region's ElastiCache clusters, parameter
// groups, replication groups and subnet groups, each by its name, which
// is the ID Terraform imports it with.
type ElastiCacheLister struct {
	Service
}

// List lists clusters, parameter groups, replication groups and
// subnet groups, in that order, each on its own: a list that fails leaves
// out only its kind, and the listing reads as partial (see listKinds).
// Every list failing fails the service.
func (g *ElastiCacheLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *ElastiCacheLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	svc := elasticache.NewFromConfig(config)
	return listKinds(&harvest.Parts{},
		kindList{"clusters", func() error { return g.listCacheClusters(svc) }},
		kindList{"parameter groups", func() error { return g.listParameterGroups(svc) }},
		kindList{"replication groups", func() error { return g.listReplicationGroups(svc) }},
		kindList{"subnet groups", func() error { return g.listSubnetGroups(svc) }},
	)
}

// listCacheClusters adds the clusters that stand on their own. The nodes
// of a replication group are clusters too, but the group manages them, so
// they are left out with the clusters being deleted.
func (g *ElastiCacheLister) listCacheClusters(svc *elasticache.Client) error {
	for page, err := range pagesOf(g.Context(), elasticache.NewDescribeCacheClustersPaginator(svc, &elasticache.DescribeCacheClustersInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, cluster := range page.CacheClusters {
			if aws.ToString(cluster.ReplicationGroupId) != "" || aws.ToString(cluster.CacheClusterStatus) == elastiCacheDeleting {
				continue
			}
			id := aws.ToString(cluster.CacheClusterId)
			g.Resources = append(g.Resources, harvest.RecordBare(id, id, "aws_elasticache_cluster", "aws"))
		}
	}
	return nil
}

// listParameterGroups adds every parameter group. The default ones, which
// ElastiCache provides and can't be changed, are listed too; the
// catalogue's skip rule leaves them out.
func (g *ElastiCacheLister) listParameterGroups(svc *elasticache.Client) error {
	for page, err := range pagesOf(g.Context(), elasticache.NewDescribeCacheParameterGroupsPaginator(svc, &elasticache.DescribeCacheParameterGroupsInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, group := range page.CacheParameterGroups {
			name := aws.ToString(group.CacheParameterGroupName)
			g.Resources = append(g.Resources, harvest.RecordBare(name, name, "aws_elasticache_parameter_group", "aws"))
		}
	}
	return nil
}

// listReplicationGroups adds the replication groups, but those being
// deleted.
func (g *ElastiCacheLister) listReplicationGroups(svc *elasticache.Client) error {
	for page, err := range pagesOf(g.Context(), elasticache.NewDescribeReplicationGroupsPaginator(svc, &elasticache.DescribeReplicationGroupsInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, group := range page.ReplicationGroups {
			if aws.ToString(group.Status) == elastiCacheDeleting {
				continue
			}
			id := aws.ToString(group.ReplicationGroupId)
			g.Resources = append(g.Resources, harvest.RecordBare(id, id, "aws_elasticache_replication_group", "aws"))
		}
	}
	return nil
}

// listSubnetGroups adds every subnet group. The default one is listed too;
// the catalogue's skip rule leaves it out.
func (g *ElastiCacheLister) listSubnetGroups(svc *elasticache.Client) error {
	for page, err := range pagesOf(g.Context(), elasticache.NewDescribeCacheSubnetGroupsPaginator(svc, &elasticache.DescribeCacheSubnetGroupsInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, group := range page.CacheSubnetGroups {
			name := aws.ToString(group.CacheSubnetGroupName)
			g.Resources = append(g.Resources, harvest.RecordBare(name, name, "aws_elasticache_subnet_group", "aws"))
		}
	}
	return nil
}
