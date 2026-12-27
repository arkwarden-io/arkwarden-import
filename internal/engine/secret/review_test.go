// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import "testing"

func TestValuesThatLookLikeFlags(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"-Xy9abc", "--Abc123", "-9", "--x_y"} {
		if _, reason := splitSecret([]string{"--password", v}, 1); reason == "" {
			t.Errorf("--password %s: not found", v)
		}
	}
	for _, entries := range [][]string{
		{"--password-stdin", "registry.example.com"}, {"--no-password", "appdb"},
		{"--password", "--host"}, {"--password", "--port=5432"}, {"--password", "-h"},
	} {
		if _, reason := splitSecret(entries, 1); reason != "" {
			t.Errorf("%q: %s", entries, reason)
		}
	}
}

func TestShortAssignmentsFollowedByText(t *testing.T) {
	t.Parallel()
	for _, script := range []string{
		"DB_PASSWORD = 'abc' then run",
		"export DB_PASSWORD= abc run.sh",
		"set DB_PASSWORD =abc now",
		"$env:DB_PASSWORD = abc now",
		"password = abc # the admin's",
		"password = abc; ./run.sh",
		"password = abc && ./run.sh",
		"password = abc | cat",
	} {
		if scriptSecret(script) == "" {
			t.Errorf("scriptSecret(%q) finds nothing", script)
		}
	}
	if got := scriptSecret("token = see the vault"); got != "" {
		t.Errorf("prose: %s", got)
	}
}
