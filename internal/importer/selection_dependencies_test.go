// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// listedWithDependencies is a network listed in full: an instance in a
// subnet in a VPC, a second VPC no one is in, and the cloud's default VPC,
// with a subnet in it.
func listedWithDependencies() map[string][]harvest.Resource {
	return map[string][]harvest.Resource{
		"vpc": {
			harvest.RecordBare("vpc-shop", "shop", "aws_vpc", "aws"),
			harvest.RecordBare("vpc-idle", "idle", "aws_vpc", "aws"),
			harvest.RecordBare("vpc-default", "default", "aws_vpc", "aws"),
		},
		"subnet": {
			harvest.Record("subnet-shop", "shop-a", "aws_subnet", "aws", map[string]string{"vpc_id": "vpc-shop"}),
			harvest.Record("subnet-default", "default-a", "aws_subnet", "aws", map[string]string{"vpc_id": "vpc-default"}),
			harvest.Record("subnet-gone", "gone", "aws_subnet", "aws", map[string]string{"vpc_id": "vpc-not-listed"}),
		},
		"ec2": {
			harvest.Record("i-1", "web", "aws_instance", "aws", map[string]string{"subnet_id": "subnet-shop", "cpu_options": "default"}),
		},
	}
}

// onlyInclude is a selection file with nothing included by default but
// the entries of the types and IDs it is given.
func onlyInclude(ids ...string) *selection.File {
	f := &selection.File{Version: selection.Version}
	for _, id := range ids {
		typ := "aws_subnet"
		if strings.HasPrefix(id, "i-") {
			typ = "aws_instance"
		}
		f.Resources = append(f.Resources, selection.Resource{Type: typ, ID: id, Include: true})
	}
	return f
}

func leftOutIDs(run *Run) []string {
	var ids []string
	for _, e := range run.report.Excluded {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestSelectWithDependencies(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	defaults := map[string]string{"aws_vpc vpc-default": "default VPC"}

	// Without the option, a subnet's VPC is left out, for a data source.
	run := NewRun()
	selected, leftOut := run.selectResources(listed, sourcesOf(t, listed, defaults), onlyInclude("subnet-shop"), "aws/1/eu-west-2", "", importIDForSelection)
	if want := []string{"subnet-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("without the option: selected %v, want %v", selectedIDs(selected), want)
	}
	if len(leftOut) != 6 || len(run.report.Warnings) != 0 {
		t.Errorf("without the option: left out %d, warnings %v", len(leftOut), run.report.Warnings)
	}

	// With it, the VPC comes in, and nothing the subnet doesn't refer to.
	run = NewRun()
	selected, leftOut = run.selectWithDependencies(listed, sourcesOf(t, listed, defaults), onlyInclude("subnet-shop"), "aws/1/eu-west-2", "", importIDForSelection, &dependencyCase{})
	if want := []string{"subnet-shop", "vpc-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("selected %v, want %v", selectedIDs(selected), want)
	}
	if len(leftOut) != 5 {
		t.Errorf("left out %d resources, want 5: %v", len(leftOut), leftOut)
	}
	for _, id := range leftOutIDs(run) {
		if id == "vpc-shop" {
			t.Errorf("the VPC the subnet is in is reported as left out")
		}
	}
	if run.discovered["aws_vpc"] != 2 {
		t.Errorf("the VPC added counts as imported, not discovered: %v", run.discovered)
	}
	if len(run.report.Warnings) != 1 || !strings.Contains(run.report.Warnings[0], "added 1 resources") || !strings.Contains(run.report.Warnings[0], "aws_vpc vpc-shop") {
		t.Errorf("warnings %v: want one that says what was added", run.report.Warnings)
	}
}

func TestSelectWithDependenciesIsTransitive(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	run := NewRun()
	selected, _ := run.selectWithDependencies(listed, sourcesOf(t, listed, nil), onlyInclude("i-1"), "", "", importIDForSelection, &dependencyCase{})
	if want := []string{"i-1", "subnet-shop", "vpc-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("selected %v, want %v", selectedIDs(selected), want)
	}
}

// What the selection left out for another reason than choice stays out,
// and so does what the run didn't list.
func TestSelectWithDependenciesKeepsWhatOthersOwn(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	defaults := map[string]string{"aws_vpc vpc-default": "default VPC"}
	f := onlyInclude("subnet-default", "subnet-shop", "subnet-gone")
	f.Rules = []selection.Rule{{Exclude: &selection.Match{Type: selection.Patterns{"aws_vpc"}, ID: selection.Patterns{"vpc-shop"}}}}

	run := NewRun()
	selected, leftOut := run.selectWithDependencies(listed, sourcesOf(t, listed, defaults), f, "", "", importIDForSelection, &dependencyCase{})
	// The default VPC is the cloud's, the shop's VPC is named by an exclude
	// rule, and vpc-not-listed was never listed: all three stay as they were.
	if want := []string{"subnet-default", "subnet-gone", "subnet-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("selected %v, want %v", selectedIDs(selected), want)
	}
	if len(leftOut) != 4 {
		t.Errorf("left out %d, want 4", len(leftOut))
	}
	// The exclude rule is reported as why the shop's VPC stays out.
	if len(run.report.Warnings) != 1 || !strings.Contains(run.report.Warnings[0], "kept out 1 resources") || !strings.Contains(run.report.Warnings[0], "aws_vpc vpc-shop") {
		t.Errorf("warnings %v: want one that says the excluded VPC was kept out", run.report.Warnings)
	}
}

// An entry of the selection file that excludes a resource wins over
// --with-dependencies, as a rule does, and the report says so.
func TestSelectWithDependenciesKeepsWhatAnEntryExcludes(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	f := onlyInclude("subnet-shop")
	f.Resources = append(f.Resources, selection.Resource{Type: "aws_vpc", ID: "vpc-shop", Include: false})

	run := NewRun()
	selected, _ := run.selectWithDependencies(listed, sourcesOf(t, listed, nil), f, "", "", importIDForSelection, &dependencyCase{})
	if want := []string{"subnet-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("selected %v, want %v", selectedIDs(selected), want)
	}
	if len(run.report.Warnings) != 1 || !strings.Contains(run.report.Warnings[0], "excludes them: aws_vpc vpc-shop") {
		t.Errorf("warnings %v: want one that names the excluded VPC", run.report.Warnings)
	}
	found := false
	for _, e := range run.report.Excluded {
		if e.ID == "vpc-shop" && e.Reason == report.ReasonSelectionEntry {
			found = true
		}
	}
	if !found {
		t.Errorf("the VPC is not reported as excluded in the selection file: %v", run.report.Excluded)
	}
}

func TestSelectWithDependenciesStopsAtTheLimit(t *testing.T) {
	var subnets, vpcs []harvest.Resource
	for i := 0; i < selection.MaxDependencies+5; i++ {
		id := "vpc-" + strings.Repeat("x", 1) + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		vpcs = append(vpcs, harvest.RecordBare(id, id, "aws_vpc", "aws"))
		subnets = append(subnets, harvest.Record("subnet-"+id, id, "aws_subnet", "aws", map[string]string{"vpc_id": id}))
	}
	listed := listing{resources: map[string][]harvest.Resource{"vpc": vpcs, "subnet": subnets}}
	f := &selection.File{Version: selection.Version, Rules: []selection.Rule{{Include: &selection.Match{Type: selection.Patterns{"aws_subnet"}}}}}

	run := NewRun()
	selected, leftOut := run.selectWithDependencies(listed, sourcesOf(t, listed, nil), f, "", "", importIDForSelection, &dependencyCase{})
	if want := len(subnets) + selection.MaxDependencies; len(selectedIDs(selected)) != want {
		t.Errorf("selected %d, want %d", len(selectedIDs(selected)), want)
	}
	if len(leftOut) != 5 {
		t.Errorf("left out %d, want the 5 over the limit", len(leftOut))
	}
	if len(run.report.Warnings) != 2 || !strings.Contains(run.report.Warnings[1], "stopped at") {
		t.Errorf("warnings %v: want what was added, and that it stopped", run.report.Warnings)
	}
}
