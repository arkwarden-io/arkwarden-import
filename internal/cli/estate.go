// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/estate"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func newEstateCmd() *cobra.Command {
	var (
		out       string
		selection string
		format    string
		scopes    []string
		top       int
	)
	cmd := &cobra.Command{
		Use:   "estate [output-directory]",
		Short: "Rank what nothing manages, from what discover listed (default directory: " + report.DefaultOut + ")",
		Long: "Rank the resources no Terraform state or other tool manages, from what discover\n" +
			"already listed: the selection file (--selection; default selection.yaml in the\n" +
			"output directory, else in the current directory) and the inventories discover\n" +
			"saved in the output directory (default: " + report.DefaultOut + "). It makes no cloud call and\n" +
			"no network call, and reads no attribute of a resource.\n" +
			"For each scope (provider, account and region) it counts the resources listed, by\n" +
			"what manages them, and says how much Terraform covers, and whether the listing\n" +
			"was whole. It then ranks the unmanaged resources by what their type is: access\n" +
			"and keys first, then network edge and secrets, then data, then what runs code, then\n" +
			"the rest. The same listing always gives the same order.\n" +
			"--scope limits it to scopes that match a pattern, * standing for any text, such as\n" +
			"'aws/123456789012/*'; --top keeps that many of the ranking (0 keeps all);\n" +
			"--format json prints it as JSON. Resources the selection file excludes by hand,\n" +
			"and the cloud's own, are not counted as unmanaged.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := outDir(cmd, args, out)
			if err != nil {
				return err
			}
			if top < 0 {
				return fmt.Errorf("--top %d: give a number of resources, or 0 for all", top)
			}
			if !slices.Contains(estate.Formats, format) {
				return fmt.Errorf("unknown --format %q: use %s", format, strings.Join(estate.Formats, " or "))
			}
			path, err := estateSelection(dir, selection)
			if err != nil {
				return err
			}
			in, err := estate.Load(path, dir)
			if err != nil {
				return err
			}
			return estate.Build(in, estate.Options{Scopes: scopes, Top: top, Provider: estateProvider}).Write(cmd.OutOrStdout(), format)
		},
	}
	addOutFlag(cmd, &out)
	cmd.Flags().StringVar(&selection, "selection", "", "selection file discover wrote (default: selection.yaml in the output directory, else in the current directory)")
	cmd.Flags().StringVar(&format, "format", estate.FormatMarkdown, "markdown prints the ranking as Markdown; json as JSON")
	cmd.Flags().StringSliceVar(&scopes, "scope", nil, "scope to rank, such as aws/123456789012/eu-west-2, with * for any text; repeat or comma-separate for several (default: all)")
	cmd.Flags().IntVar(&top, "top", estate.DefaultTop, "how many of the ranking to keep, 0 for all")
	return cmd
}

// estateSelection returns the selection file estate reads: --selection,
// which must be there, else selection.yaml in the output directory, else in
// the current directory, where discover writes it by default.
func estateSelection(out, flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	candidates := []string{filepath.Join(out, importer.DefaultSelectionFile), importer.DefaultSelectionFile}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("no selection file: run discover first, or name one with --selection (looked for %s)", strings.Join(candidates, " and "))
}

// estateProvider returns what the provider a saved inventory names can
// list, nil if this build has no such provider.
func estateProvider(name string) *estate.ProviderInfo {
	provider := providers.New(name)
	if provider == nil {
		// An inventory names a provider as its Terraform provider, such as
		// azurerm, which its command, azure, doesn't.
		for _, command := range providers.Names() {
			if p := providers.New(command); p != nil && p.Name() == name {
				provider = p
				break
			}
		}
	}
	if provider == nil {
		return nil
	}
	cat, err := catalogue.Builtin(strings.SplitN(provider.Name(), "-", 2)[0])
	if err != nil {
		return nil
	}
	info := &estate.ProviderInfo{Services: importer.Services(provider), ServiceOf: provider.Profile().ListedTypes, Types: cat.Types()}
	if p, ok := provider.(harvest.ProviderWithServiceScope); ok {
		info.ScopeOf = p.ScopeOfService
	}
	return info
}
