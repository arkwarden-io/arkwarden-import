// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

// versionInfo is what version --format json prints. Its keys are part of
// the command-line contract (see version.Contract): a program that drives
// arkwarden-import reads Contract to tell whether it speaks this binary's
// commands and outputs.
type versionInfo struct {
	// Version is arkwarden-import's version, such as v0.1.0.
	Version string `json:"version"`
	// Cloud lists the clouds this build has, by the name of their
	// command: one for a release build, which has a cloud each.
	Cloud []string `json:"cloud"`
	// EngineSupport says which releases of Terraform and OpenTofu the
	// generated configuration works with, by engine.
	EngineSupport map[string]engineSupport `json:"engine_support"`
	// Contract is version.Contract.
	Contract int `json:"contract"`
	// Commit is the commit the binary was built from, or "unknown".
	Commit string `json:"commit"`
}

// engineSupport is the releases of an engine arkwarden-import works with.
type engineSupport struct {
	// Minimum is the oldest release it runs.
	Minimum string `json:"minimum"`
	// Tested is the newest release it is tested with; absent for an
	// engine it isn't tested against.
	Tested string `json:"tested,omitempty"`
}

// currentVersionInfo returns the version information of this build.
func currentVersionInfo() versionInfo {
	return versionInfo{
		Version: version.Version,
		Cloud:   providers.Names(),
		EngineSupport: map[string]engineSupport{
			"terraform": {Minimum: tfrun.TerraformBinary.Minimum.String(), Tested: tfrun.TerraformBinary.Tested.String()},
			"opentofu":  {Minimum: tfrun.TofuBinary.Minimum.String(), Tested: tfrun.TofuBinary.Tested.String()},
		},
		Contract: version.Contract,
		Commit:   version.Commit(),
	}
}

// newVersionCmd returns the version command, a new one for each tree of
// commands: adding a command to a root sets its parent, and the MCP server
// builds roots at the same time (see CheckRun).
func newVersionCmd() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print which version of arkwarden-import this is",
		Long: "Print which version of arkwarden-import this is. --format json prints it as JSON\n" +
			"with the clouds this build has, the Terraform and OpenTofu releases it works\n" +
			"with, the commit it was built from and the version of its command-line\n" +
			"contract, which programs that drive arkwarden-import check.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch format {
			case importer.FormatText:
				fmt.Fprintln(cmd.OutOrStdout(), "arkwarden-import "+version.Version)
			case importer.FormatJSON:
				content, err := json.MarshalIndent(currentVersionInfo(), "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\n", content)
			default:
				return fmt.Errorf("--format must be %s or %s, not %q", importer.FormatText, importer.FormatJSON, format)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", importer.FormatText, "text prints the version; json prints it with the clouds, engines, commit and contract version as JSON")
	return cmd
}
