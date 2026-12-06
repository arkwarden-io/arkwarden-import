// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
)

// dependenciesAccount is the account testdata/aws-dependencies creates its
// resources in, which no other test uses, and dependenciesProfile the
// profile the test imports it as.
const (
	dependenciesAccount = "141414141414"
	dependenciesProfile = "arkwarden-import-e2e-dependencies"
)

// selectionSubnets is a selection file that includes the fixture's subnets alone (the emulator's default VPC has subnets too).
const selectionSubnets = `version: 1
defaults:
  include: false
rules:
  - include: { type: aws_subnet, tags: { Name: "arkwarden-import-e2e-deps-*" } }
resources: []
`

// TestAWSSelectionWithDependencies imports the subnets of
// testdata/aws-dependencies through a selection file that includes nothing
// else. Without --with-dependencies the VPC they are in is left out, and
// the subnets read it through a data source; with it, that VPC is imported
// too, the subnets refer to it as a resource, the report says it added it,
// and the root plans as imports with no changes. The VPC comes from the
// listing alone: the idle VPC and the internet gateway, which no subnet
// refers to, stay out.
func TestAWSSelectionWithDependencies(t *testing.T) {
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
	seedApplied(ctx, t, "aws-dependencies", execPath, pluginCacheDir(cache))
	useAWSAccount(t, dependenciesAccount, dependenciesProfile)
	selectionFile := filepath.Join(t.TempDir(), "selection.yaml")
	if err := os.WriteFile(selectionFile, []byte(selectionSubnets), 0o644); err != nil {
		t.Fatal(err)
	}
	importSubnets := func(extra ...string) string {
		out := t.TempDir()
		runMovesImport(ctx, t, append([]string{
			"import", "aws",
			"--engine=" + engineName,
			"--terraform-path=" + execPath,
			"--profile=" + dependenciesProfile,
			"--regions=us-east-1",
			"--services=vpc,subnet,igw",
			"--modules=none",
			"--out=" + out,
			"--selection=" + selectionFile,
		}, extra...)...)
		return out
	}
	importedTypes := func(out string) map[string]int {
		imported := map[string]int{}
		for _, d := range coverageOf(t, out).Directories {
			for _, r := range d.Imported {
				imported[engine.AddressType(r.Address)]++
			}
		}
		return imported
	}
	configuration := func(out string) string {
		var all strings.Builder
		err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() && d.Name() == ".terraform" {
				return fs.SkipDir
			}
			if err == nil && !d.IsDir() && strings.HasSuffix(p, ".tf") {
				b, readErr := os.ReadFile(p)
				all.Write(b)
				err = readErr
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return all.String()
	}
	dataVPC := regexp.MustCompile(`(?m)^data "aws_vpc" `)
	resourceVPC := regexp.MustCompile(`(?m)vpc_id\s*=\s*aws_vpc\.\w+\.id`)

	// Without the option, as before: the VPC is left out, and read.
	out := importSubnets()
	checkCoverage(t, "without --with-dependencies", coverageOf(t, out), nil)
	if got := importedTypes(out); len(got) != 1 || got["aws_subnet"] != 2 {
		t.Errorf("without --with-dependencies: imported %v, want the two subnets alone", got)
	}
	if config := configuration(out); !dataVPC.MatchString(config) || resourceVPC.MatchString(config) {
		t.Errorf("without --with-dependencies: the subnets should read the VPC through a data source:\n%s", config)
	}

	// With it, the VPC they are in is imported, and referred to.
	out = importSubnets("--with-dependencies")
	coverage := coverageOf(t, out)
	checkCoverage(t, "--with-dependencies", coverage, nil)
	if got := importedTypes(out); len(got) != 2 || got["aws_subnet"] != 2 || got["aws_vpc"] != 1 {
		t.Errorf("--with-dependencies: imported %v, want the two subnets and their VPC", got)
	}
	if config := configuration(out); dataVPC.MatchString(config) || !resourceVPC.MatchString(config) {
		t.Errorf("--with-dependencies: the subnets should refer to the VPC as a resource:\n%s", config)
	}
	added := false
	for _, w := range coverage.Warnings {
		added = added || (strings.Contains(w, "--with-dependencies added 1 resources") && strings.Contains(w, "aws_vpc vpc-"))
	}
	if !added {
		t.Errorf("--with-dependencies: the report's warnings %q don't say it added the VPC", coverage.Warnings)
	}
}
