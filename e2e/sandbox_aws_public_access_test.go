// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && sandbox && (!minimal || aws)

package e2e

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
)

// sandboxAWSPublicPorts are the ports the listeners of
// testdata/sandbox/aws-public are on.
var sandboxAWSPublicPorts = []int{8080, 8443}

// TestSandboxAWSPublicAccess creates testdata/sandbox/aws-public, instances
// of which one is open to everyone and the others are not, in a real AWS
// account as the fixture profile, and checks what discover aws
// --check-public-access answers as the read-only profile, once with the
// services of the network listed and once without, when the check lists
// them itself. TCP connections from where the test runs then prove that the
// answers it expects are true. The sandbox-aws workflow runs it
// (estate=public); see e2e/README.md.
func TestSandboxAWSPublicAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	s := newSandbox(ctx, t)

	estate := s.seed(ctx, t, "aws-public", "suffix="+s.engineName)
	// Terraform prints the public addresses when it destroys what has them.
	estate.tf.SetStdout(io.Discard)
	machines := sandboxAWSPublicMachines(t, estate.apply(ctx, t))

	t.Setenv("AWS_PROFILE", s.readonlyProfile)
	for _, run := range []struct{ name, services string }{
		{"network listed", "ec2_instance,sg,subnet,route_table,nacl"},
		{"network not listed", "ec2_instance"},
	} {
		t.Run(run.name, func(t *testing.T) {
			out := filepath.Join(s.out, run.services)
			root := cli.NewCmdRoot()
			root.SetArgs([]string{
				"discover", "aws", "--profile=" + s.readonlyProfile, "--regions=" + s.region, "--services=" + run.services,
				"--check-public-access", "--out=" + out, "--selection=" + filepath.Join(out, "selection.yaml"),
			})
			if err := root.ExecuteContext(ctx); err != nil {
				t.Fatal(err)
			}
			checkPublicAnswers(t, out, "aws_instance", machines)
		})
	}
	checkReachable(ctx, t, machines, 5*time.Minute)
}

// sandboxAWSPublicMachines returns the instances of the estate and what is
// true of each.
func sandboxAWSPublicMachines(t *testing.T, created []*tfjson.StateResource) []publicMachine {
	t.Helper()
	instances := map[string]map[string]any{}
	for _, r := range created {
		if r.Type == "aws_instance" {
			instances[r.Address] = r.AttributeValues
		}
	}
	no := func(name, address string) publicMachine {
		m := publicMachine{name: name, verdict: "no"}
		values, ok := instances[address]
		if !ok {
			t.Fatalf("the estate has no %s", address)
		}
		m.id, _ = values["id"].(string)
		m.address, _ = values["public_ip"].(string)
		return m
	}

	open := no("open", `aws_instance.main["open"]`)
	open.verdict, open.ports, open.open = "yes", []string{"tcp/8080", "tcp/8443"}, sandboxAWSPublicPorts
	restricted := no("restricted", `aws_instance.main["restricted"]`)
	restricted.closed = sandboxAWSPublicPorts
	denied := no("acl-denied", `aws_instance.main["acl_denied"]`)
	denied.closed = sandboxAWSPublicPorts
	private := no("private", `aws_instance.main["private"]`)
	if private.address != "" {
		t.Fatal("private: the instance has a public address")
	}
	stopped := no("stopped", "aws_instance.stopped")
	// The state holds the address it had before it was stopped, which is
	// no longer its own.
	stopped.verdict, stopped.why, stopped.address = "unknown", exposure.Stopped, ""

	return []publicMachine{open, restricted, denied, private, stopped}
}
