// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// clustersAccount is the account testdata/aws-clusters creates its
// resources in, which no other test uses.
const clustersAccount = "808080808080"

// TestAWSClusters imports an EKS cluster with its node group, Fargate
// profile and access entry with its policy, and ElastiCache's cluster,
// replication group, parameter group and subnet group, from an account of
// the emulator: each is imported once, by the ID Terraform documents, and
// the root plans as imports with no changes.
func TestAWSClusters(t *testing.T) {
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
	seed(ctx, t, "aws-clusters", execPath, plugins)
	createDefaultGroupRules(ctx, t, clustersAccount, "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", clustersAccount)

	out := t.TempDir()
	root := cli.NewCmdRoot()
	root.SetArgs([]string{
		"import", "aws",
		"--engine=" + engineName,
		"--terraform-path=" + execPath,
		"--regions=us-east-1",
		"--services=eks,elasticache,iam,sg,subnet,vpc",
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
	dir := filepath.Join(out, "aws", clustersAccount, "us-east-1")
	imported := checkNoChanges(ctx, t, dir, execPath, plugins, nil)
	for _, typ := range []string{
		"aws_eks_access_entry", "aws_eks_access_policy_association", "aws_eks_cluster", "aws_eks_fargate_profile", "aws_eks_node_group",
		"aws_elasticache_cluster", "aws_elasticache_parameter_group", "aws_elasticache_replication_group", "aws_elasticache_subnet_group",
	} {
		if imported[typ] != 1 {
			t.Errorf("%s: imported %v, want one %s", dir, imported, typ)
		}
	}
}
