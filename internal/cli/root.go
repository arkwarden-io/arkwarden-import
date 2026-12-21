// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package cli is arkwarden-import's command line: the root command and its
// subcommands.
package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
	"github.com/arkwarden-io/arkwarden-import/internal/stdinstop"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

// verboseFlag is the name of the flag that makes the logs more detailed.
const verboseFlag = "verbose"

// The flags, and the environment variables that set them where they aren't
// given, of the release hold (see holdlist).
const (
	liftHoldFlag      = "lift-hashicorp-hold"
	minReleaseAgeFlag = "min-release-age"
	liftHoldEnv       = "ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD"
	minReleaseAgeEnv  = "ARKWARDEN_IMPORT_MIN_RELEASE_AGE"
	// lockedEnv is set to 1 by the MCP server on the children it runs: they
	// take the hold from the server's environment (liftHoldEnv and
	// minReleaseAgeEnv) and ignore the hold's flags, which a tool call's
	// arguments could otherwise smuggle in.
	lockedEnv = "ARKWARDEN_IMPORT_HOLD_LOCKED"
)

// stopOnStdinCloseFlag and stopOnStdinCloseEnv are the flag, and the
// environment variable that sets it where it isn't given, that make a
// command stop as on the first Ctrl+C when its standard input closes (see
// watchStdin). A client library sets the variable, which a binary that
// doesn't have the option ignores.
const (
	stopOnStdinCloseFlag = "stop-on-stdin-close"
	stopOnStdinCloseEnv  = "ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE"
)

// The groups of the root's commands in its help: the providers, whose
// command is the import itself, and the rest.
const (
	providerGroup = "providers"
	commandGroup  = "commands"
)

// awsCommands make the root's commands only a build with AWS has, such
// as cfn: each file that makes one carries the build constraint
// `!minimal || aws`, as the AWS provider command does (see package
// providers), and adds its constructor from init(), so that a build
// without AWS has no such command.
var awsCommands []func() *cobra.Command

// NewCmdRoot returns a new tree of arkwarden-import's commands.
func NewCmdRoot() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "arkwarden-import",
		Short: "Import existing infrastructure into Terraform code",
		Long: "arkwarden-import lists the resources that already exist in a cloud account and\n" +
			"generates Terraform code for them: roots with import blocks, ready for\n" +
			"Terraform or OpenTofu to plan and take over. Name the provider to import from:\n" +
			"\n" +
			"  arkwarden-import aws --services=vpc,sg,s3 --regions=eu-west-2\n" +
			"\n" +
			"Or start with discover to review what would be imported.",
		Version: version.Version,
		// main logs the error, and the exit code says what kind it is, so
		// cobra prints neither the error nor the usage.
		SilenceUsage:  true,
		SilenceErrors: true,
		// --verbose is the flag of every command: it logs at Debug. The
		// provider commands have a flag of that name of their own too
		// (-v), which a configuration file can set (see
		// providers.BaseFlags), and which wins on them.
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			verbose, _ := c.Flags().GetBool(verboseFlag)
			logging.SetVerbose(verbose)
			policy, err := holdPolicy(c, os.Getenv)
			if err != nil {
				return err
			}
			// The command's own, on its context: nothing a command
			// does changes what another runs under.
			ctx := c.Context()
			if ctx == nil {
				ctx = context.Background()
			}
			ctx = holdlist.WithPolicy(ctx, policy)
			stopOnClose, err := stopOnStdinClose(c, os.Getenv)
			if err != nil {
				return err
			}
			if stopOnClose {
				ctx = stdinstop.Reserve(ctx)
			}
			c.SetContext(ctx)
			return nil
		},
	}
	cmd.PersistentFlags().Bool(verboseFlag, false, "log more, such as the requests to the cloud's APIs")
	cmd.PersistentFlags().Bool(liftHoldFlag, false, "use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also "+liftHoldEnv+"=true; see "+providers.DocsURL+"versions/)")
	cmd.PersistentFlags().Duration(minReleaseAgeFlag, holdlist.DefaultMinAge, "how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also "+minReleaseAgeEnv+"; see "+providers.DocsURL+"versions/)")
	cmd.PersistentFlags().Bool(stopOnStdinCloseFlag, false, "stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also "+stopOnStdinCloseEnv+"=true; not for mcp, which serves on standard input)")
	cmd.AddGroup(
		&cobra.Group{ID: providerGroup, Title: "Providers (import from one):"},
		&cobra.Group{ID: commandGroup, Title: "Commands:"},
	)
	cmd.SetHelpCommandGroupID(commandGroup)
	cmd.SetCompletionCommandGroupID(commandGroup)
	// The default usage line says [command] only; the root's first use is
	// a provider.
	cmd.SetUsageTemplate(strings.Replace(cmd.UsageTemplate(), "{{.CommandPath}} [command]",
		"{{if .HasParent}}{{.CommandPath}} [command]{{else}}{{.CommandPath}} <provider> [flags]\n  {{.CommandPath}} <command> [flags]{{end}}", 1))
	cmd.AddCommand(newProviderCmds()...)
	others := []*cobra.Command{
		newImportCmd(),
		newDiscoverCmd(),
		newPickCmd(),
		newPolicyCmd(),
		newMCPCmd(),
		newServicesCmd(),
		newVerifyCmd(),
		newDriftCmd(),
		newReportCmd(),
		newEstateCmd(),
		newExportCmd(),
		newBootstrapCmd(),
		newFoldCmd(),
		newVersionCmd(),
	}
	for _, newCmd := range awsCommands {
		others = append(others, newCmd())
	}
	for _, c := range others {
		c.GroupID = commandGroup
	}
	cmd.AddCommand(others...)
	return cmd
}

// holdPolicy returns the policy of the release hold (see holdlist) the
// command c runs under, from its flags, and from the environment for those
// not given. A setting neither gives is the policy c's context has, the default
// without one: the checks the MCP server runs for a tool call keep what the
// server was started with, which the arguments of a call can't change (the
// server refuses them).
func holdPolicy(c *cobra.Command, getenv func(string) string) (holdlist.Policy, error) {
	ctx := c.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	policy := holdlist.From(ctx)
	inherited := policy
	flags := c.Flags()
	// Under an MCP server the policy is the server's alone: the flags of
	// the call are ignored, not trusted to have been filtered out.
	locked := getenv(lockedEnv) == "1"
	if locked {
		if flags.Changed(liftHoldFlag) || flags.Changed(minReleaseAgeFlag) {
			logging.Warnf("--%s and --%s are ignored: the release hold is the MCP server's", liftHoldFlag, minReleaseAgeFlag)
		}
	}
	if flags.Changed(liftHoldFlag) && !locked {
		policy.Lifted, _ = flags.GetBool(liftHoldFlag)
	} else if env := getenv(liftHoldEnv); env != "" {
		lifted, err := strconv.ParseBool(env)
		if err != nil {
			return inherited, fmt.Errorf("%s: %q is not true or false", liftHoldEnv, env)
		}
		policy.Lifted = lifted
	}
	if flags.Changed(minReleaseAgeFlag) && !locked {
		policy.MinAge, _ = flags.GetDuration(minReleaseAgeFlag)
	} else if env := getenv(minReleaseAgeEnv); env != "" {
		age, err := time.ParseDuration(env)
		if err != nil {
			return inherited, fmt.Errorf("%s: %q is not a duration such as 168h", minReleaseAgeEnv, env)
		}
		policy.MinAge = age
	}
	if policy.MinAge < 0 {
		return inherited, fmt.Errorf("the minimum release age %s is negative", policy.MinAge)
	}
	if policy.Lifted && !inherited.Lifted {
		logging.Warnf("the hold on HashiCorp releases published after %s is lifted", holdlist.Incident)
	}
	return policy, nil
}

// stopOnStdinClose reports whether the command c stops when its standard
// input closes, from its flag, or from the environment where the flag isn't given.
func stopOnStdinClose(c *cobra.Command, getenv func(string) string) (bool, error) {
	if c.Flags().Changed(stopOnStdinCloseFlag) {
		on, _ := c.Flags().GetBool(stopOnStdinCloseFlag)
		return on, nil
	}
	env := getenv(stopOnStdinCloseEnv)
	if env == "" {
		return false, nil
	}
	on, err := strconv.ParseBool(env)
	if err != nil {
		return false, fmt.Errorf("%s: %q is not true or false", stopOnStdinCloseEnv, env)
	}
	return on, nil
}

// Execute runs the command the process's arguments name, profiled as the
// environment asks (see startProfiles).
func Execute() error {
	stop, err := startProfiles(os.Getenv)
	if err != nil {
		return err
	}
	// Names and values read from a cloud reach the terminal in what the
	// commands print: escape sequences in them are shown, not sent (see
	// logging.Sanitize), and so are the credentials in them.
	root := NewCmdRoot()
	root.SetOut(logging.SanitizeWith(os.Stdout, secretdetect.RedactDocument))
	root.SetErr(logging.SanitizeWith(os.Stderr, secretdetect.RedactDocument))
	err = root.Execute()
	if stopErr := stop(); stopErr != nil {
		if err == nil {
			return stopErr
		}
		// The command's error matters more; the profile's is only logged.
		logging.Warnf("writing the profiles: %v", stopErr)
	}
	return err
}
