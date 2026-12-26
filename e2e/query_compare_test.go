// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/internal/tfquery"
)

// queryComparison is what reportListersAgainstQuery compares on one
// emulator.
type queryComparison struct {
	emulator string
	// types are types a lister lists that Terraform has list resources of
	// too, by the service that lists each.
	types map[string]string
	// command and scope are the provider's command and the flags that say
	// where its listers list.
	command string
	scope   []string
	// request lists through Terraform's list resources in the same scope:
	// its provider block, name and scope, without the types.
	request tfquery.Request
}

// reportListersAgainstQuery lists c's types with their listers and through
// Terraform's list resources, and writes what each found that the other
// didn't to the job summary, to show gaps in the listers. It only reports:
// it fails nothing, since the difference may be the emulator's. It takes
// the calls a second time, which no user run does.
func reportListersAgainstQuery(ctx context.Context, t *testing.T, execPath, plugins string, c queryComparison) {
	t.Helper()
	types := slices.Sorted(maps.Keys(c.types))
	var services []string
	for _, typ := range types {
		services = append(services, c.types[typ])
	}
	slices.Sort(services)
	services = slices.Compact(services)

	file := filepath.Join(t.TempDir(), "selection.yaml")
	root := cli.NewCmdRoot()
	root.SetArgs(slices.Concat([]string{"discover", c.command, "--pick=false", "--out=" + t.TempDir(), "--selection=" + file,
		"--services=" + strings.Join(services, ",")}, c.scope))
	title := fmt.Sprintf("### Listers against terraform query (%s)\n\n", c.emulator)
	if err := root.ExecuteContext(ctx); err != nil {
		writeSummary(t, title+fmt.Sprintf("Not compared, discover failed: %v\n", err))
		return
	}
	listed, err := selection.Load(file)
	if err != nil {
		writeSummary(t, title+fmt.Sprintf("Not compared: %v\n", err))
		return
	}
	req := c.request
	req.ExecPath, req.PluginCacheDir, req.Parent, req.Types = execPath, plugins, t.TempDir(), types
	queried, err := tfquery.List(ctx, req)
	summary := &strings.Builder{}
	summary.WriteString(title)
	if err != nil {
		fmt.Fprintf(summary, "The query was partial or failed: %v\n\n", err)
	}

	summary.WriteString("| Type | Lister | Query | Only the lister | Only the query |\n|---|---:|---:|---|---|\n")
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
			i := slices.IndexFunc(ids, func(id string) bool { return sameResource(id, r.Observed.Identity) })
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

// sameResource reports whether identity, which Terraform listed, is of the
// resource a lister recorded as id: one of its attributes is the whole ID,
// or all are segments of it, whatever their case, as Azure's ARM IDs and
// Google's resource names hold them. The attributes that say where the
// resource is, which most IDs don't repeat, are left out.
func sameResource(id string, identity map[string]string) bool {
	segments := strings.Split(strings.ToLower(id), "/")
	named, inID := 0, 0
	for k, v := range identity {
		switch k {
		case "account_id", "region", "project", "subscription_id":
			continue
		}
		if strings.EqualFold(v, id) {
			return true
		}
		named++
		if slices.Contains(segments, strings.ToLower(v)) {
			inID++
		}
	}
	return named > 0 && named == inID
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
