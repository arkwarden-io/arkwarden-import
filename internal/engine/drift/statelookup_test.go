// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

const gcsRoot = `terraform {
  backend "gcs" {
    bucket = "state-bucket"
    prefix = "/roots/app"
  }
}
`

// checkLookup runs Check on a root of files, whose backend's state exists or
// not, and returns what was asked of Terraform and of the lookup.
func checkLookup(t *testing.T, files map[string]string, opts Options, exists bool, lookupErr error) (calls []string, asked []BackendState, result *Result, err error) {
	t.Helper()
	dir, staging := driftRoot(t, map[string]string{})
	writeFiles(t, dir, files)
	tf := &fakeDriftTerraform{name: "root", calls: &calls}
	opts.Backends = []string{"gcs"}
	opts.StateLookups = map[string]StateLookup{"gcs": func(_ context.Context, s BackendState) (bool, error) {
		asked = append(asked, s)
		return exists, lookupErr
	}}
	result, err = Check(context.Background(), tf, dir, staging, func(string) (tfrun.DriftTerraform, error) {
		return nil, errors.New("no staged run in this test")
	}, opts)
	return calls, asked, result, err
}

// Initialising a backend that writes a missing state creates one: drift
// looks first, and leaves Terraform be.
func TestMissingStateIsNotApplied(t *testing.T) {
	t.Parallel()
	calls, asked, result, err := checkLookup(t, map[string]string{"backend.tf": gcsRoot}, Options{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Errorf("Terraform ran: %q", calls)
	}
	want := []BackendState{{Settings: map[string]cty.Value{"bucket": cty.StringVal("state-bucket"), "prefix": cty.StringVal("/roots/app")}, Workspace: "default"}}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %#v", asked)
	}
	if result == nil || result.Backend != "gcs" || result.Resources != 0 {
		t.Errorf("result %+v", result)
	}
}

func TestExistingStateIsPulled(t *testing.T) {
	t.Parallel()
	calls, _, _, err := checkLookup(t, map[string]string{"backend.tf": gcsRoot}, Options{}, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"root:init", "root:state-pull"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q, want %q", calls, want)
	}
}

func TestLookupTakesTheEnvironmentAndWorkspace(t *testing.T) {
	t.Parallel()
	_, asked, _, err := checkLookup(t, map[string]string{
		"backend.tf":                 "terraform {\n  backend \"gcs\" {\n    prefix = \"shared\"\n  }\n}\n",
		"vars/prod/backend.hcl":      "bucket = \"prod-bucket\"\nprefix = \"app\"\n",
		"vars/prod/terraform.tfvars": "",
		".terraform/environment":     "blue\n",
	}, Options{Environment: "prod"}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []BackendState{{Settings: map[string]cty.Value{"bucket": cty.StringVal("prod-bucket"), "prefix": cty.StringVal("app")}, Workspace: "blue"}}
	if !reflect.DeepEqual(asked, want) {
		t.Errorf("asked %#v", asked)
	}
}

// What can't be told for certain stops drift before Terraform opens the
// backend.
func TestLookupRefusals(t *testing.T) {
	t.Parallel()
	backend := func(body string) string { return "terraform {\n  backend \"gcs\" {\n" + body + "  }\n}\n" }
	for name, c := range map[string]struct {
		files map[string]string
		err   error
		want  string
	}{
		"not a literal":    {files: map[string]string{"backend.tf": backend("bucket = var.bucket\n")}, want: "bucket"},
		"override file":    {files: map[string]string{"backend.tf": gcsRoot, "override.tf": backend("bucket = \"other\"\n")}, want: "override.tf"},
		"override alone":   {files: map[string]string{"a_override.tf": backend("bucket = \"other\"\n")}, want: "a_override.tf"},
		"json file":        {files: map[string]string{"backend.tf.json": `{"terraform":{"backend":{"gcs":{"bucket":"b"}}}}`}, want: "backend.tf.json"},
		"tofu file":        {files: map[string]string{"backend.tofu": gcsRoot}, want: "backend.tofu"},
		"the lookup fails": {files: map[string]string{"backend.tf": gcsRoot}, err: errors.New("403 forbidden"), want: "403 forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			calls, _, _, err := checkLookup(t, c.files, Options{}, false, c.err)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v, want one naming %q", err, c.want)
			}
			if len(calls) != 0 {
				t.Errorf("Terraform ran: %q", calls)
			}
		})
	}
}

// The Terraform drift runs doesn't get the process's TF_DATA_DIR (see
// tfrun.New), so the workspace it opens is the one the root's own
// .terraform records.
func TestLookupIgnoresTheProcessDataDir(t *testing.T) {
	other := t.TempDir()
	writeFiles(t, other, map[string]string{"environment": "other\n"})
	t.Setenv("TF_DATA_DIR", other)
	_, asked, _, err := checkLookup(t, map[string]string{"backend.tf": gcsRoot, ".terraform/environment": "blue\n"}, Options{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0].Workspace != "blue" {
		t.Errorf("asked %#v, want the workspace blue", asked)
	}
}
