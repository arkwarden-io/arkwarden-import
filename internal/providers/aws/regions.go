// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import "slices"

// The regions a call of the provider can list in, besides a named region
// such as eu-west-2.
const (
	// GlobalPseudoRegion is the pseudo-region of the global services, such as
	// IAM: they are listed once per account, not once per region. The SDK
	// resolves each service's global endpoint for it.
	GlobalPseudoRegion = "aws-global"
	// GlobalHomeRegion is us-east-1, where the public partition
	// keeps what is global but tied to a region, such as WAFv2's
	// CloudFront scope, and where the provider block of global services
	// points. The other partitions have a home region of their own (see
	// HomeRegionOf).
	GlobalHomeRegion = "us-east-1"
	// ProfileRegion lists in the region the profile or the environment
	// resolves to, when no --regions is given.
	ProfileRegion = ""
)

var (
	// GlobalServices are the services listed once, in
	// GlobalPseudoRegion, rather than in each region.
	GlobalServices = servicesOfScope(scopeGlobal)
	// EastOnlyServices are the services listed once, in
	// GlobalHomeRegion, rather than in each region.
	EastOnlyServices = servicesOfScope(scopeEastOnly)
)

// partitionGlobals are the pseudo-regions of the global services, one for
// each partition the SDK has global endpoints for, with the partition's
// home region: the region its provider block points at, and where what is
// global but tied to a region is kept. Credentials work in one partition
// only, so the global services of a GovCloud or China account need their
// partition's pseudo-region, which the SDK resolves to the endpoints of
// that partition (iam.us-gov.amazonaws.com, iam.cn-north-1.amazonaws.com.cn).
var partitionGlobals = map[string]struct{ global, home string }{
	"aws":        {GlobalPseudoRegion, GlobalHomeRegion},
	"aws-cn":     {"aws-cn-global", "cn-north-1"},
	"aws-us-gov": {"aws-us-gov-global", "us-gov-west-1"},
}

// GlobalRegionOf returns the pseudo-region of the global services of the
// partition the regions are in: the first of them whose partition has
// one, GlobalPseudoRegion where none does, as with no regions.
func GlobalRegionOf(regions []string) string {
	for _, r := range regions {
		if g, ok := partitionGlobals[partitionOf(r)]; ok {
			return g.global
		}
	}
	return GlobalPseudoRegion
}

// IsGlobalRegion reports whether region is the pseudo-region of the
// global services of a partition.
func IsGlobalRegion(region string) bool {
	for _, g := range partitionGlobals {
		if g.global == region {
			return true
		}
	}
	return false
}

// HomeRegionOf returns the home region of the partition whose global
// pseudo-region is region, such as us-east-1 for GlobalPseudoRegion, and
// region as it is for any other.
func HomeRegionOf(region string) string {
	for _, g := range partitionGlobals {
		if g.global == region {
			return g.home
		}
	}
	return region
}

// HomeRegionIn returns the home region of the partition regions are in
// (see GlobalRegionOf).
func HomeRegionIn(regions []string) string {
	return HomeRegionOf(GlobalRegionOf(regions))
}

// PartitionOfRegion returns the partition of region, as ARNs name it
// (aws, aws-cn or aws-us-gov, for instance): a region's name tells it, and
// so does a global pseudo-region's.
func PartitionOfRegion(region string) string {
	for partition, g := range partitionGlobals {
		if g.global == region {
			return partition
		}
	}
	return partitionOf(region)
}

// PartitionsOf returns the partitions of regions, each once, in the
// order of the regions.
func PartitionsOf(regions []string) []string {
	var partitions []string
	for _, r := range regions {
		if p := PartitionOfRegion(r); !slices.Contains(partitions, p) {
			partitions = append(partitions, p)
		}
	}
	return partitions
}
