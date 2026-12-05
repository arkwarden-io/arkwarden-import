// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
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
