// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"slices"
	"testing"
)

// The global services of each partition have a pseudo-region the SDK
// resolves to that partition's endpoints, and a home region its provider
// block names.
func TestGlobalRegions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		regions      []string
		global, home string
		partition    string
	}{
		{nil, "aws-global", "us-east-1", "aws"},
		{[]string{"eu-west-2", "us-east-1"}, "aws-global", "us-east-1", "aws"},
		{[]string{"us-gov-west-1"}, "aws-us-gov-global", "us-gov-west-1", "aws-us-gov"},
		{[]string{"us-gov-east-1", "us-gov-west-1"}, "aws-us-gov-global", "us-gov-west-1", "aws-us-gov"},
		{[]string{"cn-northwest-1"}, "aws-cn-global", "cn-north-1", "aws-cn"},
	} {
		global := GlobalRegionOf(tc.regions)
		if global != tc.global || HomeRegionOf(global) != tc.home || HomeRegionIn(tc.regions) != tc.home || PartitionOfRegion(global) != tc.partition || !IsGlobalRegion(global) {
			t.Errorf("%v: global %q, home %q, partition %q; want %q, %q, %q", tc.regions, global, HomeRegionOf(global), PartitionOfRegion(global), tc.global, tc.home, tc.partition)
		}
	}
	if IsGlobalRegion("us-east-1") || IsGlobalRegion("") || HomeRegionOf("eu-west-2") != "eu-west-2" {
		t.Error("a region is not a pseudo-region")
	}
	if got := PartitionsOf([]string{"us-east-1", "eu-west-2", "cn-north-1", "us-gov-west-1"}); !slices.Equal(got, []string{"aws", "aws-cn", "aws-us-gov"}) {
		t.Errorf("partitions %v", got)
	}
}

// The provider block of the global services names the home region of
// their partition, so that the plan reaches the account's own partition.
func TestProviderBlockOfGlobalServicesNamesThePartitionsHomeRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_PROFILE", "")
	for region, want := range map[string]string{
		"aws-global":        "us-east-1",
		"aws-us-gov-global": "us-gov-west-1",
		"aws-cn-global":     "cn-north-1",
		"us-gov-east-1":     "us-gov-east-1",
	} {
		p := &Provider{}
		if err := p.Init(t.Context(), Settings{Region: region, Profile: "default"}); err != nil {
			t.Fatal(err)
		}
		config := p.ProviderBlock()["provider"].(map[string]interface{})["aws"].(map[string]interface{})
		if config["region"] != want {
			t.Errorf("%s: provider region %v, want %s", region, config["region"], want)
		}
	}
}
