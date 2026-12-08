// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// holdFlags are the flags that change the release hold (see holdlist): the
// server's own start-up flags and environment decide it, never a tool call.
var holdFlags = []string{"lift-hashicorp-hold", "min-release-age"}

// checkHoldFlags rejects args that set a flag of the release hold, in any
// form (--flag, --flag=value, -flag). Every argument is scanned, past any --:
// a -- can be the value of a flag (--name -- --lift-hashicorp-hold), so it
// ends nothing, and the child ignores the flags too (see lockedEnv).
func checkHoldFlags(args []string) error {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if slices.Contains(holdFlags, name) {
			return fmt.Errorf("--%s can't be set by a tool call: the release hold on HashiCorp releases is the server's, set when it is started", name)
		}
	}
	return nil
}

// refuseHoldFlags returns run, but failing, without running, for args that
// set a flag of the release hold: a call that lifted it would lift it for
// every tool of the server.
func refuseHoldFlags(run Runner) Runner {
	return func(ctx context.Context, args []string, progress func(line string)) ([]byte, []byte, int, error) {
		if err := checkHoldFlags(args); err != nil {
			return nil, nil, 0, err
		}
		return run(ctx, args, progress)
	}
}

// refuseHoldFlagsInChecks is refuseHoldFlags for check.
func refuseHoldFlagsInChecks(check Checker) Checker {
	if check == nil {
		return nil
	}
	return func(ctx context.Context, args []string) error {
		if err := checkHoldFlags(args); err != nil {
			return err
		}
		return check(ctx, args)
	}
}
