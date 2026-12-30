// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A profile reads the cloud with another identity than the server's own,
// and discover shows what it lists to the agent, so the user confirms the
// run first; one that names no profile asks for nothing.
func TestDiscoverConfirmsAProfile(t *testing.T) {
	needProviders(t, "aws")
	for name, tc := range map[string]struct {
		answer   string
		profile  string
		wantAsk  bool
		wantRuns int
	}{
		"a profile, confirmed": {"accept", "prod", true, 1},
		"a profile, declined":  {"decline", "prod", true, 0},
		"no profile":           {"decline", "", false, 1},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{}
			dir := t.TempDir()
			var asked string
			session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked = req.Params.Message
				return &mcp.ElicitResult{Action: tc.answer}, nil
			})
			input := map[string]any{"provider": "aws", "services": []string{"vpc"}, "selection": filepath.Join(dir, "selection.yaml")}
			if tc.profile != "" {
				input["profile"] = tc.profile
			}

			call(t, session, "discover", input)

			if (asked != "") != tc.wantAsk || tc.wantAsk && !strings.Contains(asked, `"prod"`) {
				t.Errorf("asked %q, want a question naming the profile: %v", asked, tc.wantAsk)
			}
			if len(runner.runs) != tc.wantRuns {
				t.Errorf("ran %v, want %d runs", runner.runs, tc.wantRuns)
			}
		})
	}
}

// A wider scope than the credentials' own, named in the input or in the
// configuration file, is confirmed like a profile; the default scope isn't.
func TestDiscoverConfirmsAWiderScope(t *testing.T) {
	needProviders(t, "aws")
	for name, tc := range map[string]struct {
		input   map[string]any
		config  string
		wantAsk string
	}{
		"the default scope":    {input: map[string]any{}},
		"accounts":             {input: map[string]any{"accounts": []string{"111122223333", "999988887777"}}, wantAsk: "111122223333"},
		"accounts in the file": {config: "version: 1\nproviders:\n  aws:\n    accounts: [\"444455556666\"]\n", wantAsk: "444455556666"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, answer := range []string{"accept", "decline"} {
				runner := &fakeRunner{}
				dir := t.TempDir()
				var asked string
				session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
					asked = req.Params.Message
					return &mcp.ElicitResult{Action: answer}, nil
				})
				input := map[string]any{"provider": "aws", "services": []string{"vpc"}, "selection": filepath.Join(dir, "selection.yaml")}
				maps.Copy(input, tc.input)
				if tc.config != "" {
					if err := os.WriteFile(filepath.Join(dir, "arkwarden-import.yaml"), []byte(tc.config), 0o644); err != nil {
						t.Fatal(err)
					}
					input["config"] = "arkwarden-import.yaml"
				}

				call(t, session, "discover", input)

				if (asked != "") != (tc.wantAsk != "") || !strings.Contains(asked, tc.wantAsk) {
					t.Errorf("%s: asked %q, want a question naming %q", answer, asked, tc.wantAsk)
				}
				wantRuns := 1
				if tc.wantAsk != "" && answer == "decline" {
					wantRuns = 0
				}
				if len(runner.runs) != wantRuns {
					t.Errorf("%s: ran %v, want %d runs", answer, runner.runs, wantRuns)
				}
			}
		})
	}
}

func TestWiderScope(t *testing.T) {
	t.Setenv("ARM_SUBSCRIPTION_ID", "sub-own")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	t.Setenv("GOOGLE_PROJECT", "")
	t.Setenv("CLOUDSDK_CORE_PROJECT", "")
	for name, tc := range map[string]struct {
		scope Scope
		want  bool
	}{
		"nothing":                    {Scope{}, false},
		"regions and services":       {Scope{Regions: []string{"eu-west-1"}, Services: []string{"s3"}}, false},
		"the subscription's own":     {Scope{Subscriptions: []string{"sub-own"}}, false},
		"another subscription":       {Scope{Subscriptions: []string{"sub-other"}}, true},
		"two subscriptions":          {Scope{Subscriptions: []string{"sub-own", "sub-other"}}, true},
		"one project, no default":    {Scope{Projects: []string{"p1"}}, true},
		"one subscription":           {Scope{Subscriptions: []string{"s1"}}, true},
		"two projects":               {Scope{Projects: []string{"p1", "p2"}}, true},
		"an organization":            {Scope{Organization: "123"}, true},
		"folders":                    {Scope{Folders: []string{"456"}}, true},
		"a management group":         {Scope{ManagementGroup: "mg"}, true},
		"accounts":                   {Scope{Accounts: []string{"111122223333"}}, true},
		"a profile":                  {Scope{Profile: "prod"}, true},
		"resource groups, narrowing": {Scope{ResourceGroups: []string{"rg"}}, false},
	} {
		if got := widerScope(tc.scope) != ""; got != tc.want {
			t.Errorf("%s: widerScope = %q, want wider: %v", name, widerScope(tc.scope), tc.want)
		}
	}
	t.Setenv("GOOGLE_CLOUD_PROJECT", "p-own")
	if widerScope(Scope{Projects: []string{"p-own"}}) != "" || widerScope(Scope{Projects: []string{"p-other"}}) == "" {
		t.Error("a project is wider only if it isn't the environment's")
	}
}
