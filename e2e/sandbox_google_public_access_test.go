// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && sandbox && (!minimal || google)

package e2e

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// TestSandboxGooglePublicAccess creates testdata/sandbox/google-public,
// instances of which some are open to everyone and the others are not, in a
// real project as the fixture service account, and checks what discover
// google --check-public-access answers as the read-only one, which has what
// permissions/google grants: once with every service and once with
// cloud_asset, which lists the instances, alone. TCP connections from where
// the test runs then prove that the answers it expects are true. The
// sandbox-google workflow runs it (estate=public); see e2e/README.md.
func TestSandboxGooglePublicAccess(t *testing.T) {
	// Cloud Asset Inventory can take half an hour to find the instances.
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	s := newGoogleSandbox(ctx, t)

	estate := seedSandbox(ctx, t, "google-public", s.fixtureDir, s.execPath, s.plugins,
		map[string]string{"GOOGLE_APPLICATION_CREDENTIALS": s.fixtureCredentials},
		"suffix="+s.engineName, "project="+s.project, "region="+s.region)
	// Terraform prints the external addresses as it creates and destroys
	// what has them.
	estate.tf.SetStdout(io.Discard)
	created := estate.apply(ctx, t)
	machines := sandboxGooglePublicMachines(t, created)
	name := estateName(ctx, t, estate)

	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", s.readonlyCredentials)
	instances := slices.DeleteFunc(slices.Clone(created), func(r *tfjson.StateResource) bool { return r.Type != "google_compute_instance" })
	waitForInventory(ctx, t, s.project, instances, name)

	for _, run := range []struct{ name, services string }{
		{"every service", "*"},
		{"instance service alone", "cloud_asset"},
	} {
		t.Run(run.name, func(t *testing.T) {
			out := filepath.Join(s.out, strings.ReplaceAll(run.name, " ", "-"))
			root := cli.NewCmdRoot()
			root.SetArgs([]string{
				"discover", "google", "--pick=false", "--allow-partial", "--projects=" + s.project, "--regions=" + s.region, "--services=" + run.services,
				"--check-public-access", "--out=" + out, "--selection=" + filepath.Join(out, "selection.yaml"),
			})
			if err := root.ExecuteContext(ctx); importer.ExitCode(err) != report.ExitOK && importer.ExitCode(err) != report.ExitPartial {
				t.Fatal(err)
			}
			checkPublicAnswers(t, out, "google_compute_instance", machines)
		})
	}
	checkReachable(ctx, t, machines, 5*time.Minute)
}

// sandboxGooglePublicMachines returns the instances of the estate and what
// is true of each.
func sandboxGooglePublicMachines(t *testing.T, created []*tfjson.StateResource) []publicMachine {
	t.Helper()
	instances := map[string]map[string]any{}
	for _, r := range created {
		if r.Type == "google_compute_instance" {
			instances[r.Address] = r.AttributeValues
		}
	}
	machine := func(name, verdict string) publicMachine {
		values := instances[`google_compute_instance.main["`+name+`"]`]
		m := publicMachine{name: name, verdict: verdict}
		m.id, _ = values["id"].(string)
		if nics, _ := values["network_interface"].([]any); len(nics) == 1 {
			nic, _ := nics[0].(map[string]any)
			if configs, _ := nic["access_config"].([]any); len(configs) == 1 {
				config, _ := configs[0].(map[string]any)
				m.address, _ = config["nat_ip"].(string)
			}
		}
		if m.id == "" || (m.address == "") != (name == "private") {
			t.Fatalf("%s: the estate has no instance, or an external address where there should be none, or none where there should be one", name)
		}
		return m
	}
	open := func(name string) publicMachine {
		m := machine(name, "yes")
		m.ports, m.open = []string{"tcp/8080", "tcp/8443"}, sandboxPublicPorts
		return m
	}
	closed := func(name string) publicMachine {
		m := machine(name, "no")
		m.closed = sandboxPublicPorts
		return m
	}
	byRegion := machine("by_region", "unknown")
	byRegion.why, byRegion.record = exposure.UnsupportedRule, sandboxPublicPorts

	return []publicMachine{
		open("vpc_allowed"), open("region_allowed"), open("global_denied"),
		closed("restricted"), closed("vpc_denied"), closed("before"),
		machine("private", "no"),
		byRegion,
	}
}
