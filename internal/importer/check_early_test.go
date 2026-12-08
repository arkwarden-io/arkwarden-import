// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// typedProvider is a provider that lists vpcs and subnets by the services
// of the same names, and EC2 instances by ec2_instance.
type typedProvider struct {
	fakeProvider
}

func (*typedProvider) ServiceNames() []string {
	return []string{"ec2_instance", harvest.QueryService, "subnet", "vpc"}
}

func (*typedProvider) Profile() harvest.Profile {
	return harvest.Profile{ListedTypes: map[string]string{"fake_vpc": "vpc", "fake_subnet": "subnet", "fake_instance": "ec2_instance"}}
}

// The failures that otherwise come after the listing and the Terraform
// download are the check's: an --id of a type no service lists, an
// unknown service, a --skip that empties the list, an empty --out.
func TestCheckOptionsFailsEarly(t *testing.T) {
	for name, tc := range map[string]struct {
		options Options
		want    string
	}{
		"an --id by the prefixed type":        {Options{Mode: ModeAll, Services: []string{"vpc"}, IDFilters: []string{"fake_vpc=vpc-1"}}, "without the provider's prefix, as in vpc=<id>"},
		"an --id by a misspelt type":          {Options{Mode: ModeAll, Services: []string{"vpc"}, IDFilters: []string{"vcp=vpc-1"}}, "fake lists no resource type vcp (did you mean vpc?)"},
		"an --id by the wrong case":           {Options{Mode: ModeAll, Services: []string{"vpc"}, IDFilters: []string{"VPC=vpc-1"}}, "lists no resource type VPC"},
		"an --id by an unknown type":          {Options{Mode: ModeAll, Services: []string{"vpc"}, IDFilters: []string{"nothing=x"}}, "lists no resource type nothing"},
		"an --id by a type":                   {Options{Mode: ModeAll, Services: []string{"vpc"}, IDFilters: []string{"vpc=vpc-1", "subnet=s-1"}}, ""},
		"an --id by a type of the query":      {Options{Mode: ModeAll, Services: []string{"vpc", harvest.QueryService}, QueryTypes: []string{"fake_flow_log"}, IDFilters: []string{"flow_log=fl-1"}}, ""},
		"an unknown service, near others":     {Options{Mode: ModeAll, Services: []string{"ec2"}}, "--services: fake has no service ec2 (arkwarden-import services fake lists them); ec2: did you mean ec2_instance?"},
		"an unknown service, near nothing":    {Options{Mode: ModeAll, Services: []string{"zzzzzzzz"}}, "has no service zzzzzzzz (arkwarden-import services fake lists them)"},
		"a --skip that empties the list":      {Options{Mode: ModeAll, Services: []string{"vpc"}, Skip: []string{"vpc"}}, "--skip leaves no service to list"},
		"a --skip of * on every service":      {Options{Mode: ModeAll, Services: []string{"*"}, Skip: []string{"*"}}, "--skip leaves no service to list"},
		"a --skip that leaves some":           {Options{Mode: ModeAll, Services: []string{"*"}, Skip: []string{"vpc"}}, ""},
		"an empty --out":                      {Options{Mode: ModeAll, Services: []string{"vpc"}, Out: "-"}, "--out is empty"},
		"--managed-state=backend, no backend": {Options{Mode: ModeAll, Services: []string{"vpc"}, ManagedState: []string{"backend"}}, "--managed-state=backend needs an S3, GCS or azurerm backend"},
	} {
		options := tc.options
		switch options.Out {
		case "-":
			options.Out = ""
		case "":
			options.Out = "out"
		}
		err := NewRun().Import(context.Background(), Command{Options: options, Provider: &typedProvider{}, CheckOnly: true})
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

// --managed-state=backend with a backend in the configuration passes the
// check; discover with a selection file that doesn't parse fails it.
func TestCheckOptionsReadsWhatTheRunNeeds(t *testing.T) {
	run := NewRun()
	run.backend = &config.Backend{S3: &config.S3{Bucket: "state", Region: "eu-west-2", KeyPrefix: "roots"}}
	options := Options{Mode: ModeAll, Services: []string{"vpc"}, Out: "out", ManagedState: []string{"backend"}}
	if err := run.Import(context.Background(), Command{Options: options, Provider: &typedProvider{}, CheckOnly: true}); err != nil {
		t.Errorf("with a backend: %v", err)
	}

	file := filepath.Join(t.TempDir(), "selection.yaml")
	if err := os.WriteFile(file, []byte("version: 99\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	options = Options{Mode: ModeDiscover, Services: []string{"vpc"}, Out: "out", Selection: file}
	err := NewRun().Import(context.Background(), Command{Options: options, Provider: &typedProvider{}, CheckOnly: true})
	if err == nil || !strings.Contains(err.Error(), "the selection file discover updates") {
		t.Errorf("discover with a selection file that doesn't load: got %v", err)
	}
	options.Selection = filepath.Join(t.TempDir(), "none.yaml")
	if err := NewRun().Import(context.Background(), Command{Options: options, Provider: &typedProvider{}, CheckOnly: true}); err != nil {
		t.Errorf("discover with no selection file yet: %v", err)
	}
}

func TestNearest(t *testing.T) {
	known := []string{"ec2_instance", "ec2_volume", "s3", "vpc", "vpc_endpoint", "subnet", "iam_role"}
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"a prefix":     {"ec2", []string{"ec2_volume", "ec2_instance"}},
		"a misspell":   {"vcp", []string{"vpc"}},
		"a contained":  {"endpoint", []string{"vpc_endpoint"}},
		"a case":       {"VPC", []string{"vpc", "vpc_endpoint"}},
		"nothing near": {"qqqqqqqq", nil},
	} {
		got := nearest(tc.in, known)
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: nearest(%q) = %v, want %v", name, tc.in, got, tc.want)
		}
	}
}
