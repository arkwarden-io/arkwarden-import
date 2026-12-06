// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestOwnerOf(t *testing.T) {
	t.Parallel()
	for reason, want := range map[string]string{
		"":                                  "",
		TerraformPrefix + " (prod.tfstate)": OwnerTerraformState,
		TerraformPrefix + " (backend)":      OwnerTerraformState,
		TerraformPrefix + " (Terraform elsewhere, per its tag ManagedBy=terraform; --include-owned imports it)": OwnerTerraformTag,
		"managed by CloudFormation stack app": OwnerCloudFormation,
		"managed by CloudFormation stack app (per its tag aws:cloudformation:stack-name; --include-owned imports it)": OwnerCloudFormation,
		"managed by Pulumi (per its tag ManagedBy=pulumi; --include-owned imports it)":                                OwnerOtherTool,
		"default VPC, which AWS creates in every region":                                                              OwnerCloud,
		"shared by account 111122223333 through AWS RAM, which manages it":                                            OwnerCloud,
		ReasonSelectionEntry:    OwnerSelection,
		ReasonSelectionRule:     OwnerSelection,
		ReasonSelectionDefaults: OwnerSelection,
	} {
		if got := OwnerOf(reason); got != want {
			t.Errorf("%q: got %q, want %q", reason, got, want)
		}
	}
}

func TestDiscovery(t *testing.T) {
	t.Parallel()
	const prod, dev = "aws/1/eu-west-2", "aws/2/eu-west-2"
	d := NewDiscovery("audit.yaml", []string{"team", "team"}, nil)
	d.Add(prod, "aws_s3_bucket", "", map[string]string{"team": "web"})
	d.Add(prod, "aws_s3_bucket", TerraformPrefix+" (prod.tfstate)", map[string]string{"team": "web"})
	d.Add(prod, "aws_s3_bucket", TerraformPrefix+" (Terraform elsewhere, per its tag ManagedBy=terraform; --include-owned imports it)", nil)
	d.Add(prod, "aws_s3_bucket", "managed by CloudFormation stack app", nil)
	d.Add(dev, "aws_s3_bucket", "managed by Pulumi (per its tag ManagedBy=pulumi; --include-owned imports it)", nil)
	d.Add(dev, "aws_vpc", "default VPC", map[string]string{"team": "net"})
	d.Failures = []string{"service iam: denied"}

	var out bytes.Buffer
	if err := d.WriteJSON(&out); err != nil {
		t.Fatal(err)
	}
	var got Discovery
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}

	want := Discovery{
		SchemaVersion:  SchemaVersion,
		Selection:      "audit.yaml",
		DiscoveryCount: DiscoveryCount{Listed: 6, Included: 1, Excluded: 5, TerraformState: 1, TerraformTag: 1, CloudFormation: 1, OtherTool: 1, Cloud: 1},
		Types: []DiscoveryType{
			{Type: "aws_s3_bucket", DiscoveryCount: DiscoveryCount{Listed: 5, Included: 1, Excluded: 4, TerraformState: 1, TerraformTag: 1, CloudFormation: 1, OtherTool: 1}},
			{Type: "aws_vpc", DiscoveryCount: DiscoveryCount{Listed: 1, Excluded: 1, Cloud: 1}},
		},
		Scopes: []DiscoveryScope{
			{Scope: prod, DiscoveryCount: DiscoveryCount{Listed: 4, Included: 1, Excluded: 3, TerraformState: 1, TerraformTag: 1, CloudFormation: 1}},
			{Scope: dev, DiscoveryCount: DiscoveryCount{Listed: 2, Excluded: 2, OtherTool: 1, Cloud: 1}},
		},
		Tags: []DiscoveryTag{
			{Key: "team", Value: "", DiscoveryCount: DiscoveryCount{Listed: 3, Excluded: 3, TerraformTag: 1, CloudFormation: 1, OtherTool: 1}},
			{Key: "team", Value: "net", DiscoveryCount: DiscoveryCount{Listed: 1, Excluded: 1, Cloud: 1}},
			{Key: "team", Value: "web", DiscoveryCount: DiscoveryCount{Listed: 2, Included: 1, Excluded: 1, TerraformState: 1}},
		},
		Owners: []DiscoveryOwner{
			{Owner: "", DiscoveryCount: DiscoveryCount{Listed: 3, Excluded: 3, TerraformTag: 1, CloudFormation: 1, OtherTool: 1}},
			{Owner: "net", DiscoveryCount: DiscoveryCount{Listed: 1, Excluded: 1, Cloud: 1}},
			{Owner: "web", DiscoveryCount: DiscoveryCount{Listed: 2, Included: 1, Excluded: 1, TerraformState: 1}},
		},
		Failures: []string{"service iam: denied"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestStatusOf(t *testing.T) {
	t.Parallel()
	for owner, want := range map[string][2]string{
		OwnerTerraformState: {StatusManaged, BasisState},
		OwnerTerraformRoot:  {StatusManaged, BasisState},
		OwnerTerraformTag:   {StatusManaged, BasisTag},
		OwnerCloudFormation: {StatusOtherIaC, BasisTag},
		OwnerOtherTool:      {StatusOtherIaC, BasisTag},
		OwnerCloud:          {StatusUnmanaged, BasisNone},
		OwnerSelection:      {StatusUnmanaged, BasisNone},
		"":                  {StatusUnmanaged, BasisNone},
		"something new":     {StatusUnmanaged, BasisNone},
	} {
		if status, basis := StatusOf(owner); status != want[0] || basis != want[1] {
			t.Errorf("%q: got %s/%s, want %s/%s", owner, status, basis, want[0], want[1])
		}
	}
}

// The summary counts by who owns the resources, as the owner keys say, ""
// for those with none, and has no owners when no listed resource has one.
func TestDiscoveryOwners(t *testing.T) {
	t.Parallel()
	const scope = "aws/1/eu-west-2"
	d := NewDiscovery("audit.yaml", nil, []string{"cost-centre", "owner"})
	d.Add(scope, "aws_s3_bucket", "", map[string]string{"owner": "web", "team": "x"})
	d.Add(scope, "aws_s3_bucket", "managed by CloudFormation stack app", map[string]string{"cost-centre": "data"})
	d.Add(scope, "aws_s3_bucket", "", map[string]string{"owner": "data"})
	d.Add(scope, "aws_vpc", "default VPC", nil)
	d.Finish()
	want := []DiscoveryOwner{
		{Owner: "", DiscoveryCount: DiscoveryCount{Listed: 1, Excluded: 1, Cloud: 1}},
		{Owner: "data", DiscoveryCount: DiscoveryCount{Listed: 2, Included: 1, Excluded: 1, CloudFormation: 1}},
		{Owner: "web", DiscoveryCount: DiscoveryCount{Listed: 1, Included: 1}},
	}
	if !reflect.DeepEqual(d.Owners, want) {
		t.Errorf("owners = %+v\nwant %+v", d.Owners, want)
	}

	for name, tags := range map[string]map[string]string{"no tags": nil, "no owner tag": {"env": "prod"}} {
		none := NewDiscovery("audit.yaml", nil, nil)
		none.Add(scope, "aws_vpc", "", tags)
		var out bytes.Buffer
		if err := none.WriteJSON(&out); err != nil {
			t.Fatal(err)
		}
		if none.Owners != nil || strings.Contains(out.String(), `"owners"`) {
			t.Errorf("%s: owners = %+v in\n%s", name, none.Owners, out.String())
		}
	}
}
