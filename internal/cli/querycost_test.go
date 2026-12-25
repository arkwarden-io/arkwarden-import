// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// --check works out the query service's list calls from the flags alone:
// one for each type, account and region, and none planned where only the
// cloud knows the accounts.
func TestCheckQueryListCallsFromTheFlags(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		args []string
		want report.QueryCost
	}{
		"regions and accounts": {[]string{"--regions=eu-west-1,eu-west-2", "--accounts=111111111111,222222222222"},
			report.QueryCost{Types: 2, Scopes: 4, ListCalls: 8}},
		"default region": {nil, report.QueryCost{Types: 2, Scopes: 1, ListCalls: 2}},
		"organization":   {[]string{"--organization"}, report.QueryCost{Types: 2, ScopesFrom: "--organization"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := NewCmdRoot()
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(append([]string{"import", "aws", "--check", "--all", "--format=json", "--out=" + t.TempDir(),
				"--services=query", "--query-types=aws_flow_log,aws_cloudwatch_log_stream"}, tc.args...))
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			var got struct {
				Query report.QueryCost `json:"query"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatalf("%v: %s", err, stdout.String())
			}
			if got.Query != tc.want {
				t.Errorf("got %+v, want %+v", got.Query, tc.want)
			}
		})
	}
}

// --query-types=@catalogued names no type a service lists, so --check takes
// it, and counts the preset's types.
func TestCheckCataloguedPreset(t *testing.T) {
	t.Parallel()
	cmd := NewCmdRoot()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"import", "aws", "--check", "--all", "--format=json", "--out=" + t.TempDir(), "--services=query", "--query-types=@catalogued"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Query report.QueryCost `json:"query"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Query.Types == 0 || got.Query.ListCalls != got.Query.Types {
		t.Errorf("got %+v", got.Query)
	}
}
