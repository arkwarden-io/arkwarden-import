// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
)

// --app and --app-dependents scope the selection file discover writes, so
// only discover's provider commands have them: an import follows that file.
func TestAppFlagsAreDiscoversAlone(t *testing.T) {
	for _, name := range providers.Names() {
		for _, tc := range []struct {
			args []string
			want bool
		}{{[]string{"discover", name}, true}, {[]string{name}, false}} {
			cmd, _, err := NewCmdRoot().Find(tc.args)
			if err != nil {
				t.Fatalf("%v: %v", tc.args, err)
			}
			for _, flag := range []string{"app", "app-dependents"} {
				if got := cmd.Flag(flag) != nil; got != tc.want {
					t.Errorf("%v has --%s: %v, want %v", tc.args, flag, got, tc.want)
				}
			}
		}
	}
}
