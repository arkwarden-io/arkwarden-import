// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

// The MCP server checks tool calls at the same time, each through a tree
// of commands of its own (see CheckRun): the trees share no command or
// flag, as the race detector checks, and each prints to its own output.
func TestRootsBuiltConcurrently(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	// A build with -tags minimal checks only the providers it includes.
	var checks [][]string
	for _, check := range [][]string{
		{"aws", "--services=vpc", "--all", "--out=" + out},
		{"discover", "azure", "--services=resource_graph", "--subscriptions=one", "--out=" + out},
		{"import", "google", "--services=iam", "--all", "--projects=one", "--out=" + out},
	} {
		provider := check[1]
		if check[0] != "import" && check[0] != "discover" {
			provider = check[0]
		}
		if slices.Contains(providers.Names(), provider) {
			checks = append(checks, check)
		}
	}
	if len(checks) == 0 {
		t.Skip("no provider is built in")
	}
	var wg sync.WaitGroup
	for i := range 9 {
		wg.Go(func() {
			if err := CheckRun(t.Context(), checks[i%len(checks)]); err != nil {
				t.Errorf("check %v: %v", checks[i%len(checks)], err)
			}
		})
		wg.Go(func() {
			cmd := NewCmdRoot()
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetArgs([]string{"version"})
			if err := cmd.Execute(); err != nil {
				t.Errorf("version: %v", err)
			}
			if want := "arkwarden-import " + version.Version + "\n"; stdout.String() != want {
				t.Errorf("version printed %q, want %q", stdout.String(), want)
			}
		})
	}
	wg.Wait()
}

// A command only a build with AWS has, such as cfn, is compiled out of a
// build without it: the file that adds it to awsCommands carries the
// build constraint the AWS provider command does.
func TestAWSCommandsHaveBuildConstraint(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), "awsCommands = append(") {
			continue
		}
		found = true
		if !strings.Contains(string(src), "\n//go:build !minimal || aws\n") {
			t.Errorf("%s: missing //go:build !minimal || aws", f)
		}
	}
	if !found {
		t.Error("no file adds an AWS command, but cfn is one")
	}
}

// The flags of the commands that run Terraform or OpenTofu on the roots
// mean the same in each, so they have the same help and default, but
// --format, --catalogue and --environment, which say what the command does
// with them.
func TestEngineFlagsAlike(t *testing.T) {
	commands := [][]string{{"verify"}, {"drift"}}
	for _, name := range providers.Names() {
		commands = append(commands, []string{name}, []string{"import", name}, []string{"discover", name})
	}
	first := map[string]string{}
	for _, args := range commands {
		cmd, _, err := NewCmdRoot().Find(args)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		for _, name := range []string{"engine", "terraform-path", "engine-timeout", "engine-parallelism", "force-unlock"} {
			f := cmd.Flag(name)
			if f == nil {
				t.Errorf("%v has no --%s", args, name)
				continue
			}
			got := f.DefValue + " " + f.Usage
			if want, ok := first[name]; ok && got != want {
				t.Errorf("%v --%s: got %q, want %q as the other commands have it", args, name, got, want)
			}
			first[name] = got
		}
	}
}

// A provider is a command of its own, such as arkwarden-import aws, which
// takes what import aws takes: the same flags, and the same checks. import
// stays, hidden, as the older way.
func TestProviderIsACommand(t *testing.T) {
	for _, name := range providers.Names() {
		root := NewCmdRoot()
		direct, _, err := root.Find([]string{name})
		if err != nil || direct.Name() != name || direct.Parent() != root {
			t.Fatalf("%s: found %v, %v; want the root's own command", name, direct, err)
		}
		alias, _, err := root.Find([]string{"import", name})
		if err != nil || alias.Name() != name {
			t.Fatalf("import %s: found %v, %v", name, alias, err)
		}
		if direct.Hidden {
			t.Errorf("%s is hidden", name)
		}
		want := map[string]string{}
		alias.Flags().VisitAll(func(f *pflag.Flag) { want[f.Name] = f.Value.Type() + " " + f.DefValue + " " + f.Usage })
		got := map[string]string{}
		direct.Flags().VisitAll(func(f *pflag.Flag) { got[f.Name] = f.Value.Type() + " " + f.DefValue + " " + f.Usage })
		if !maps.Equal(got, want) {
			t.Errorf("%s has other flags than import %s: got %v, want %v", name, name, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
		}
		if direct.Flag("config") == nil {
			t.Errorf("%s has no --config", name)
		}
	}
}

// import is hidden: the help lists the providers, and says how to run one.
func TestHelpListsProviders(t *testing.T) {
	root := NewCmdRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := out.String()
	for _, want := range []string{"arkwarden-import <provider> [flags]", "arkwarden-import <command> [flags]", "Providers"} {
		if !strings.Contains(help, want) {
			t.Errorf("the help doesn't say %q:\n%s", want, help)
		}
	}
	for _, name := range providers.Names() {
		if !strings.Contains(help, "\n  "+name+" ") {
			t.Errorf("the help doesn't list %s:\n%s", name, help)
		}
	}
	if strings.Contains(help, "\n  import ") {
		t.Errorf("the help lists import, which is hidden:\n%s", help)
	}
	// A command's own help keeps the usual usage line.
	out.Reset()
	root = NewCmdRoot()
	root.SetOut(&out)
	root.SetArgs([]string{"discover", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "arkwarden-import discover [command]") {
		t.Errorf("discover's help lost its usage line:\n%s", out.String())
	}
}

// Both ways to run a provider check the same: a flag the provider has no
// service for fails alike.
func TestProviderAndImportCheckAlike(t *testing.T) {
	for _, name := range providers.Names() {
		direct := CheckRun(t.Context(), []string{name, "--services=nothing-of-the-kind", "--all"})
		alias := CheckRun(t.Context(), []string{"import", name, "--services=nothing-of-the-kind", "--all"})
		if direct == nil || alias == nil || direct.Error() != alias.Error() {
			t.Errorf("%s: got %v, want the error import %s gives, %v", name, direct, name, alias)
		}
	}
}

// The release hold is on, with a minimum age of seven days, unless a flag
// or the environment says otherwise; a command that gives neither keeps the
// policy its context has (the MCP server's own, for the checks it runs).
func TestHoldPolicy(t *testing.T) {
	t.Parallel()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for name, tc := range map[string]struct {
		args    []string
		env     map[string]string
		before  holdlist.Policy
		want    holdlist.Policy
		wantErr string
	}{
		"nothing given":               {nil, nil, holdlist.Default(), holdlist.Default(), ""},
		"nothing given keeps":         {nil, nil, holdlist.Policy{Lifted: true, MinAge: time.Hour}, holdlist.Policy{Lifted: true, MinAge: time.Hour}, ""},
		"flag lifts":                  {[]string{"--lift-hashicorp-hold"}, nil, holdlist.Default(), holdlist.Policy{Lifted: true, MinAge: holdlist.DefaultMinAge}, ""},
		"flag age":                    {[]string{"--min-release-age=72h"}, nil, holdlist.Default(), holdlist.Policy{MinAge: 72 * time.Hour}, ""},
		"flag no age":                 {[]string{"--min-release-age=0"}, nil, holdlist.Default(), holdlist.Policy{}, ""},
		"env lifts":                   {nil, map[string]string{liftHoldEnv: "true"}, holdlist.Default(), holdlist.Policy{Lifted: true, MinAge: holdlist.DefaultMinAge}, ""},
		"env age":                     {nil, map[string]string{minReleaseAgeEnv: "24h"}, holdlist.Default(), holdlist.Policy{MinAge: 24 * time.Hour}, ""},
		"flag beats env":              {[]string{"--lift-hashicorp-hold=false"}, map[string]string{liftHoldEnv: "true"}, holdlist.Default(), holdlist.Default(), ""},
		"bad env":                     {nil, map[string]string{liftHoldEnv: "maybe"}, holdlist.Default(), holdlist.Default(), "not true or false"},
		"bad age env":                 {nil, map[string]string{minReleaseAgeEnv: "a week"}, holdlist.Default(), holdlist.Default(), "not a duration"},
		"negative age":                {[]string{"--min-release-age=-1h"}, nil, holdlist.Default(), holdlist.Default(), "negative"},
		"locked ignores the flag":     {[]string{"--lift-hashicorp-hold"}, map[string]string{lockedEnv: "1", liftHoldEnv: "false", minReleaseAgeEnv: "168h0m0s"}, holdlist.Default(), holdlist.Default(), ""},
		"locked ignores the age":      {[]string{"--min-release-age=0"}, map[string]string{lockedEnv: "1", liftHoldEnv: "false", minReleaseAgeEnv: "168h0m0s"}, holdlist.Default(), holdlist.Default(), ""},
		"locked ignores both":         {[]string{"--lift-hashicorp-hold=true", "--min-release-age=0"}, map[string]string{lockedEnv: "1", liftHoldEnv: "false", minReleaseAgeEnv: "72h"}, holdlist.Default(), holdlist.Policy{MinAge: 72 * time.Hour}, ""},
		"locked uses the servers":     {nil, map[string]string{lockedEnv: "1", liftHoldEnv: "true", minReleaseAgeEnv: "1h"}, holdlist.Default(), holdlist.Policy{Lifted: true, MinAge: time.Hour}, ""},
		"locked without a policy":     {[]string{"--lift-hashicorp-hold"}, map[string]string{lockedEnv: "1"}, holdlist.Policy{MinAge: time.Hour}, holdlist.Policy{MinAge: time.Hour}, ""},
		"locked, bad env":             {nil, map[string]string{lockedEnv: "1", liftHoldEnv: "maybe"}, holdlist.Default(), holdlist.Default(), "not true or false"},
		"not locked by another value": {[]string{"--lift-hashicorp-hold"}, map[string]string{lockedEnv: "0"}, holdlist.Default(), holdlist.Policy{Lifted: true, MinAge: holdlist.DefaultMinAge}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := NewCmdRoot()
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			cmd.SetContext(holdlist.WithPolicy(t.Context(), tc.before))
			got, err := holdPolicy(cmd, env(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Lifted != tc.want.Lifted || got.MinAge != tc.want.MinAge {
				t.Errorf("policy %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The policy is the command's own, on its context: a command that lifts the
// hold doesn't lift it for the next, nor for the context it ran under (the
// MCP server's), which no tool call's arguments can change.
func TestHoldPolicyIsPerCommand(t *testing.T) {
	t.Parallel()
	server := holdlist.WithPolicy(t.Context(), holdlist.Default())
	run := func(ctx context.Context, args ...string) holdlist.Policy {
		t.Helper()
		var got holdlist.Policy
		cmd := NewCmdRoot()
		cmd.AddCommand(&cobra.Command{Use: "probe", RunE: func(c *cobra.Command, _ []string) error {
			got = holdlist.From(c.Context())
			return nil
		}})
		cmd.SetArgs(append([]string{"probe"}, args...))
		if err := cmd.ExecuteContext(ctx); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run(server, "--lift-hashicorp-hold", "--min-release-age=0"); !got.Lifted || got.MinAge != 0 {
		t.Errorf("the flags: %+v, want the hold lifted and no age", got)
	}
	if got := run(server); got.Lifted || got.MinAge != holdlist.DefaultMinAge {
		t.Errorf("the next command: %+v, want the default policy", got)
	}
	if got := holdlist.From(server); got.Lifted || got.MinAge != holdlist.DefaultMinAge {
		t.Errorf("the server's context: %+v, want the default policy", got)
	}
	// A check the MCP server runs under its own policy keeps it.
	lifted := holdlist.WithPolicy(t.Context(), holdlist.Policy{Lifted: true, MinAge: time.Hour})
	if got := run(lifted); !got.Lifted || got.MinAge != time.Hour {
		t.Errorf("under the server's policy: %+v", got)
	}
}

// --stop-on-stdin-close, or its environment variable where the flag isn't
// given, makes a command stop when its standard input closes; the flag wins.
func TestStopOnStdinClose(t *testing.T) {
	t.Parallel()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	for name, tc := range map[string]struct {
		args    []string
		env     map[string]string
		want    bool
		wantErr string
	}{
		"nothing given": {nil, nil, false, ""},
		"flag":          {[]string{"--stop-on-stdin-close"}, nil, true, ""},
		"env":           {nil, map[string]string{stopOnStdinCloseEnv: "true"}, true, ""},
		"env 1":         {nil, map[string]string{stopOnStdinCloseEnv: "1"}, true, ""},
		"env false":     {nil, map[string]string{stopOnStdinCloseEnv: "false"}, false, ""},
		"flag off wins": {[]string{"--stop-on-stdin-close=false"}, map[string]string{stopOnStdinCloseEnv: "true"}, false, ""},
		"flag on wins":  {[]string{"--stop-on-stdin-close"}, map[string]string{stopOnStdinCloseEnv: "false"}, true, ""},
		"bad env":       {nil, map[string]string{stopOnStdinCloseEnv: "maybe"}, false, "not true or false"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := NewCmdRoot()
			if err := cmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}
			got, err := stopOnStdinClose(cmd, env(tc.env))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
