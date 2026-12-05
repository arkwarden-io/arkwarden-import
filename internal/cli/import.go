// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
)

// configFlag is the name of the flag that names the configuration file.
const configFlag = "config"

// newProviderCmds returns the root's import commands: one per provider
// compiled in, such as arkwarden-import aws --services=vpc, sorted by
// name. Each takes the flags the provider has, and --config.
func newProviderCmds() []*cobra.Command {
	commands := providerCommands(importer.Options{})
	for _, c := range commands {
		c.PersistentFlags().String(configFlag, "", "configuration file, which sets flags not given on the command line and the state backend of the generated roots")
		c.GroupID = providerGroup
	}
	return commands
}

// newImportCmd returns import, the older way to run a provider command,
// arkwarden-import import aws: the same commands, with the same flags,
// under a hidden command, so that what runs it still works.
func newImportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "import",
		Short: "Generate Terraform configuration for existing cloud resources",
		Long: "The same as running the provider's command, such as arkwarden-import aws. Kept\n" +
			"so that what runs arkwarden-import import <provider> keeps working.",
		SilenceUsage: true,
		Hidden:       true,
	}
	cmd.PersistentFlags().String(configFlag, "", "configuration file, which sets flags not given on the command line and the state backend of the generated roots")
	for _, c := range providerCommands(importer.Options{}) {
		cmd.AddCommand(c)
	}
	return cmd
}

// providerCommands returns the command of every provider compiled in,
// sorted by name, each with options of its own and running in a run of
// the importer (see withEngineRun). The provider commands of the root,
// of import and of discover differ only in the options they pass.
func providerCommands(options importer.Options) []*cobra.Command {
	names := providers.Names()
	commands := make([]*cobra.Command, 0, len(names))
	for _, name := range names {
		c, runE := providers.Command(name, options)
		if runE != nil {
			c.RunE = withEngineRun(runE)
		}
		commands = append(commands, c)
	}
	return commands
}
