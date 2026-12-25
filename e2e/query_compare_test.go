// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/internal/tfquery"
)

// comparedTypes are types a lister lists that floci answers Terraform's list
// resources of too, by the service that lists each.
var comparedTypes = map[string]string{
	"aws_cloudwatch_log_group": "logs",
	"aws_iam_role":             "iam",
	"aws_vpc":                  "vpc",
}

// reportListersAgainstQuery lists comparedTypes in the query test's account
// with their listers and through Terraform's list resources, and writes what
// each found that the other didn't to the job summary, to show gaps in the
// listers. It only reports: it fails nothing, since the difference may be
// the emulator's. It takes the calls a second time, which no user run does.
func reportListersAgainstQuery(ctx context.Context, t *testing.T, execPath, plugins, profile string) {
	t.Helper()
	types := slices.Sorted(func(yield func(string) bool) {
		for typ := range comparedTypes {
			if !yield(typ) {
				return
			}
		}
	})
	var services []string
	for _, typ := range types {
		services = append(services, comparedTypes[typ])
	}

	// Without --regions, a call lists the global services, such as IAM, with
	// the regional ones of its region.
	t.Setenv("AWS_REGION", queryRegion)
	t.Setenv("AWS_DEFAULT_REGION", queryRegion)
	file := filepath.Join(t.TempDir(), "selection.yaml")
	root := cli.NewCmdRoot()
	root.SetArgs([]string{"discover", "aws", "--pick=false", "--out=" + t.TempDir(), "--selection=" + file,
		"--services=" + strings.Join(services, ","), "--profile=" + profile})
	if err := root.ExecuteContext(ctx); err != nil {
		writeSummary(t, fmt.Sprintf("Listers against terraform query: not compared, discover failed: %v\n", err))
		return
	}
	listed, err := selection.Load(file)
	if err != nil {
		writeSummary(t, fmt.Sprintf("Listers against terraform query: not compared: %v\n", err))
		return
	}
	queried, err := tfquery.List(ctx, tfquery.Request{
		ExecPath:       execPath,
		PluginCacheDir: plugins,
		Parent:         t.TempDir(),
		Provider: rootfile.Provider{
			Name: "aws", Source: "hashicorp/aws", Version: "6.75.0",
			Config: map[string]interface{}{"region": queryRegion, "skip_credentials_validation": true},
		},
		ProviderName: "aws",
		Types:        types,
	})
	if err != nil {
		writeSummary(t, fmt.Sprintf("Listers against terraform query: the query was partial or failed: %v\n", err))
	}

	summary := &strings.Builder{}
	summary.WriteString("### Listers against terraform query (floci)\n\n| Type | Lister | Query | Only the lister | Only the query |\n|---|---:|---:|---|---|\n")
	for _, typ := range types {
		var ids []string
		for _, r := range listed.Resources {
			if r.Type == typ {
				ids = append(ids, r.ID)
			}
		}
		found, matched := 0, map[string]bool{}
		var onlyQuery []string
		for _, r := range queried {
			if r.Address.Type != typ {
				continue
			}
			found++
			i := slices.IndexFunc(ids, func(id string) bool {
				for k, v := range r.Observed.Identity {
					if k != "account_id" && k != "region" && v == id {
						return true
					}
				}
				return false
			})
			if i < 0 {
				onlyQuery = append(onlyQuery, r.Observed.ID)
			} else {
				matched[ids[i]] = true
			}
		}
		onlyLister := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return matched[id] })
		fmt.Fprintf(summary, "| `%s` | %d | %d | %s | %s |\n", typ, len(ids), found, strings.Join(onlyLister, "<br>"), strings.Join(onlyQuery, "<br>"))
	}
	writeSummary(t, summary.String())
}

// writeSummary logs text, and adds it to the job summary where there is one.
func writeSummary(t *testing.T, text string) {
	t.Helper()
	t.Log(text)
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Log(err)
		return
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Log(err)
	}
}
