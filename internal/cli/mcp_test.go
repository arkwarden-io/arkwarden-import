// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
)

// TestHelperLogs is the child process of TestExecRunnerKeepsTheLastLines:
// it logs 50 lines and prints a report. It does nothing in a normal test
// run.
func TestHelperLogs(t *testing.T) {
	if os.Getenv("ARKWARDEN_IMPORT_TEST_LOGS") == "" {
		t.Skip("a helper for TestExecRunnerKeepsTheLastLines")
	}
	for i := range 50 {
		fmt.Fprintf(os.Stderr, "step %d\n", i)
	}
	fmt.Print(`{"done":true}`)
	os.Exit(1)
}

// The runner returns the child's report, its exit code and only the last
// lines it logged, and passes each line to progress as it comes.
func TestExecRunnerKeepsTheLastLines(t *testing.T) {
	t.Setenv("ARKWARDEN_IMPORT_TEST_LOGS", "1")
	var lines []string
	stdout, stderr, code, err := execRunner(os.Args[0], holdlist.Default())(t.Context(), []string{"-test.run=^TestHelperLogs$"}, func(line string) { lines = append(lines, line) })
	if err != nil || code != 1 {
		t.Fatalf("got code %d, %v", code, err)
	}
	if !strings.HasPrefix(string(stdout), `{"done":true}`) {
		t.Errorf("stdout: %q", stdout)
	}
	kept := strings.Split(strings.TrimSpace(string(stderr)), "\n")
	if len(kept) != 20 || kept[0] != "step 30" || kept[19] != "step 49" {
		t.Errorf("stderr kept: %q", kept)
	}
	if len(lines) != 50 || lines[0] != "step 0" {
		t.Errorf("progress got %d lines", len(lines))
	}
}

// TestHelperSleeps is the child process of TestExecRunnerKilled: it sleeps
// until killed. It does nothing in a normal test run.
func TestHelperSleeps(t *testing.T) {
	if os.Getenv("ARKWARDEN_IMPORT_TEST_SLEEP") == "" {
		t.Skip("a helper for TestExecRunnerKilled")
	}
	time.Sleep(time.Minute)
}

// A child killed when the context ends has no exit code to report: the
// runner returns the context's error.
func TestExecRunnerKilled(t *testing.T) {
	t.Setenv("ARKWARDEN_IMPORT_TEST_SLEEP", "1")
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	_, _, code, err := execRunner(os.Args[0], holdlist.Default())(ctx, []string{"-test.run=^TestHelperSleeps$"}, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got code %d, %v; want %v", code, err, context.DeadlineExceeded)
	}
}

// A tool's child doesn't profile itself into the server's profile files,
// and runs under the server's release hold: the policy the server was
// started with replaces what the environment says, as the arguments of a
// tool call, which can't set it, don't.
func TestChildEnvLeavesOutProfiles(t *testing.T) {
	t.Parallel()
	env := []string{"PATH=/usr/bin", "ARKWARDEN_IMPORT_CPU_PROFILE=cpu.out", "ARKWARDEN_IMPORT_MEM_PROFILE=mem.out", "ARKWARDEN_IMPORT_GOROUTINELEAK_PROFILE=leak.out", "AWS_PROFILE=prod", liftHoldEnv + "=true", minReleaseAgeEnv + "=0s", lockedEnv + "=0"}
	for name, tc := range map[string]struct {
		policy holdlist.Policy
		want   []string
	}{
		"the default": {holdlist.Default(), []string{"PATH=/usr/bin", "AWS_PROFILE=prod", liftHoldEnv + "=false", minReleaseAgeEnv + "=168h0m0s", lockedEnv + "=1"}},
		"lifted":      {holdlist.Policy{Lifted: true, MinAge: time.Hour}, []string{"PATH=/usr/bin", "AWS_PROFILE=prod", liftHoldEnv + "=true", minReleaseAgeEnv + "=1h0m0s", lockedEnv + "=1"}},
		"no age":      {holdlist.Policy{}, []string{"PATH=/usr/bin", "AWS_PROFILE=prod", liftHoldEnv + "=false", minReleaseAgeEnv + "=0s", lockedEnv + "=1"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := childEnv(env, tc.policy); !slices.Equal(got, tc.want) {
				t.Errorf("child environment: %v, want %v", got, tc.want)
			}
		})
	}
}

// mcp serves on standard input, which the option would read and discard:
// it refuses the option, by its flag or its environment variable, before it
// serves anything.
func TestMCPRefusesStopOnStdinClose(t *testing.T) {
	for name, set := range map[string]func(t *testing.T) []string{
		"flag": func(*testing.T) []string { return []string{"mcp", "--stop-on-stdin-close"} },
		"env": func(t *testing.T) []string {
			t.Setenv(stopOnStdinCloseEnv, "true")
			return []string{"mcp"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := NewCmdRoot()
			cmd.SetArgs(set(t))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			if err := cmd.ExecuteContext(t.Context()); !errors.Is(err, errMCPStopOnStdinClose) {
				t.Errorf("got %v, want %v", err, errMCPStopOnStdinClose)
			}
		})
	}
}
