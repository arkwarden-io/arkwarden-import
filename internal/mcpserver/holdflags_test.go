// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"strings"
	"testing"
)

// A tool call's arguments can't set the flags of the release hold: the
// server refuses them, in the arguments it runs and in those it checks,
// before anything runs.
func TestToolCallsCannotSetTheHoldFlags(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		args    []string
		refused string // the flag named in the error, "" if the arguments are fine
	}{
		"lift":                      {[]string{"import", "aws", "--lift-hashicorp-hold"}, "lift-hashicorp-hold"},
		"lift with a value":         {[]string{"import", "aws", "--lift-hashicorp-hold=true"}, "lift-hashicorp-hold"},
		"lift off, still refused":   {[]string{"import", "aws", "--lift-hashicorp-hold=false"}, "lift-hashicorp-hold"},
		"no age":                    {[]string{"discover", "aws", "--min-release-age=0"}, "min-release-age"},
		"an age, apart":             {[]string{"discover", "aws", "--min-release-age", "0"}, "min-release-age"},
		"one dash":                  {[]string{"discover", "aws", "-min-release-age=0"}, "min-release-age"},
		"ordinary flags":            {[]string{"import", "aws", "--services=vpc", "--out=/tmp/x"}, ""},
		"as the value of a flag":    {[]string{"import", "aws", "--id=--lift-hashicorp-hold"}, ""},
		"after the flags end":       {[]string{"drift", "--format=json", "--", "--lift-hashicorp-hold"}, "lift-hashicorp-hold"},
		"-- as the value of a flag": {[]string{"drift", "--name", "--", "--lift-hashicorp-hold"}, "lift-hashicorp-hold"},
		"-- as a flag value, age":   {[]string{"drift", "--name=x", "--out", "--", "--min-release-age", "0"}, "min-release-age"},
		"after several --":          {[]string{"drift", "--", "--", "-lift-hashicorp-hold=true"}, "lift-hashicorp-hold"},
		"-- alone is fine":          {[]string{"drift", "--", "out"}, ""},
		"before the flags end":      {[]string{"drift", "--min-release-age=0", "--", "out"}, "min-release-age"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runner := &fakeRunner{}
			tools := newTools(runner, t.TempDir())
			_, _, _, runErr := tools.run(t.Context(), tc.args, nil)
			checkErr := tools.check(t.Context(), tc.args)
			for what, err := range map[string]error{"run": runErr, "check": checkErr} {
				if tc.refused == "" {
					if err != nil && strings.Contains(err.Error(), "release hold") {
						t.Errorf("%s refused %v: %v", what, tc.args, err)
					}
					continue
				}
				if err == nil || !strings.Contains(err.Error(), "--"+tc.refused) || !strings.Contains(err.Error(), "can't be set by a tool call") {
					t.Errorf("%s of %v: got %v, want it refused for --%s", what, tc.args, err, tc.refused)
				}
			}
			if tc.refused != "" && (len(runner.runs) != 0 || len(runner.checked) != 0) {
				t.Errorf("ran %v, checked %v: want neither", runner.runs, runner.checked)
			}
		})
	}
}
