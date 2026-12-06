// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package cli is arkwarden-import's command line: the root command and its
// subcommands.
package cli

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

// verboseFlag is the name of the flag that makes the logs more detailed.
const verboseFlag = "verbose"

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
		PersistentPreRun: func(c *cobra.Command, _ []string) {
			verbose, _ := c.Flags().GetBool(verboseFlag)
			logging.SetVerbose(verbose)
		},
	}
	cmd.PersistentFlags().Bool(verboseFlag, false, "log more, such as the requests to the cloud's APIs")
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
		newMCPCmd(),
		newServicesCmd(),
		newVerifyCmd(),
		newDriftCmd(),
		newReportCmd(),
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

// Execute runs the command the process's arguments name, profiled as the
// environment asks (see startProfiles).
func Execute() error {
	stop, err := startProfiles(os.Getenv)
	if err != nil {
		return err
	}
	// Names and values read from a cloud reach the terminal in what the
	// commands print: escape sequences in them are shown, not sent (see
	// logging.Sanitize).
	root := NewCmdRoot()
	root.SetOut(logging.Sanitize(os.Stdout))
	root.SetErr(logging.Sanitize(os.Stderr))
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
