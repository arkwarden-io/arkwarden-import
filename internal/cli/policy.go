// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
)

func newPolicyCmd() *cobra.Command {
	options := importer.PolicyOptions{Selection: importer.DefaultSelectionFile, Format: importer.FormatText}
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Judge a selection file's entries against your OPA policies, offline",
		Long: "Judge the entries of a selection file against your own OPA policies (Rego, package\n" +
			"inventory) again, after you edited the policies or the file, and write what they\n" +
			"say into the file: a policy list on each entry, and a digest of the policies and\n" +
			"the conftest and OPA releases in its header. It lists nothing and calls no cloud.\n" +
			"The findings are advice: they change include only with --policy-exclude, and the exit code stays\n" +
			"the same whatever they say (2 only if the policies can't run). Needs conftest on\n" +
			"PATH (see " + providers.DocsURL + "usage/#policy-before-import).",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := interruptContext(cmd.Context())
			defer stop()
			options.Stdout = cmd.OutOrStdout()
			return importer.Interrupted(ctx, importer.Policy(ctx, options))
		},
	}
	cmd.Flags().StringVar(&options.Selection, "selection", importer.DefaultSelectionFile, "selection file to judge and update, from arkwarden-import discover")
	cmd.Flags().StringSliceVar(&options.Policies, "policy", nil, "directory of your own OPA policies (Rego, package inventory) to judge the entries with; repeat or comma-separate for several (required)")
	cmd.Flags().StringVar(&options.Exclude, "policy-exclude", "", "failure leaves out the resources that break a deny rule: include: false, with the rule in the entry's reason; off by default")
	cmd.Flags().StringVar(&options.Format, "format", importer.FormatText, "text prints the summary and each finding; json prints the summary and the findings as JSON")
	return cmd
}
