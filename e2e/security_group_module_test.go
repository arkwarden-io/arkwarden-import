// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// securityGroupAccount is the account testdata/aws-security-group creates
// its resources in, which no other test uses.
const securityGroupAccount = "909090909090"

// TestAWSSecurityGroupModule imports two security groups of an account of
// the emulator: one whose rules all have a Name tag, which the
// security-group module's call replaces, with its rules, where the plan
// stays the same; and one whose rule has none, which stays in the root,
// the report saying why. The root plans as imports with no changes.
func TestAWSSecurityGroupModule(t *testing.T) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	if endpoint == "" {
		skipUnconfigured(t, "AWS_ENDPOINT_URL is not set; start the emulator in e2e/compose.yaml")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("AWS_ENDPOINT_URL=%s: the test creates resources, so it only runs against a local emulator", endpoint)
	}
	isolateAWSConfig(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cache := t.TempDir()
	engineName, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugins := pluginCacheDir(cache)
	seed(ctx, t, "aws-security-group", execPath, plugins)
	revokeCreatedEgressRules(ctx, t, securityGroupAccount, "us-east-1", "arkwarden-import-e2e-web", "arkwarden-import-e2e-plain")
	createDefaultGroupRules(ctx, t, securityGroupAccount, "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", securityGroupAccount)

	out := t.TempDir()
	root := cli.NewCmdRoot()
	root.SetArgs([]string{
		"import", "aws",
		"--engine=" + engineName,
		"--terraform-path=" + execPath,
		"--regions=us-east-1",
		"--services=sg,vpc",
		"--out=" + out,
		"--all",
	})
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("arkwarden-import import: %v", err)
	}

	var coverage report.Report
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(out, report.Dir, "report.json"))), &coverage); err != nil {
		t.Fatal(err)
	}
	if len(coverage.Failures) != 0 || coverage.Totals.LeftOut != 0 {
		t.Errorf("report.json: %+v, failures %v", coverage.Totals, coverage.Failures)
	}
	dir := filepath.Join(out, "aws", securityGroupAccount, "us-east-1")
	var called, kept *report.Module
	for _, d := range coverage.Directories {
		for i, m := range d.Modules {
			if m.Source != adapters.SecurityGroup().Source {
				continue
			}
			switch {
			case m.Declined == "" && slices.Contains(m.Resources, "aws_security_group.arkwarden_import_e2e_web"):
				called = &d.Modules[i]
			case m.Declined != "" && slices.Contains(m.Resources, "aws_security_group.arkwarden_import_e2e_plain"):
				kept = &d.Modules[i]
			}
		}
	}
	switch {
	case called == nil:
		t.Errorf("the group whose rules have a Name tag isn't in a module call: %+v", coverage.Directories)
	case called.Version != adapters.SecurityGroup().Version || len(called.Resources) != 4:
		t.Errorf("the call: %+v, want version %s and the group with its three rules", called, adapters.SecurityGroup().Version)
	}
	if kept == nil || !strings.Contains(kept.Declined, "no Name tag") {
		t.Errorf("the group whose rule has no Name tag: %+v, want it declined for that", kept)
	}
	if generated := configuration(t, dir); !strings.Contains(generated, `source  = "`+adapters.SecurityGroup().Source+`"`) || !strings.Contains(generated, `referenced_security_group_id = "self"`) {
		t.Errorf("%s has no call of the security-group module with a rule from its own group:\n%s", dir, generated)
	}
	imported := checkNoChanges(ctx, t, dir, execPath, plugins, nil)
	if imported["aws_security_group"] != 2 || imported["aws_vpc_security_group_ingress_rule"] != 3 || imported["aws_vpc_security_group_egress_rule"] != 1 {
		t.Errorf("%s: imported %v, want the two groups, three ingress rules and an egress rule", dir, imported)
	}
}
