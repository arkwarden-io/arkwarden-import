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
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/estate"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func newEstateCmd() *cobra.Command {
	var (
		out          string
		selection    string
		format       string
		scopes       []string
		top          int
		selectTop    int
		outSelection string
	)
	cmd := &cobra.Command{
		Use:   "estate [output-directory]",
		Short: "Rank what nothing manages, from what discover listed (default directory: " + report.DefaultOut + ")",
		Long: "Rank the resources no Terraform state or other tool manages, from what discover\n" +
			"already listed: the selection file (--selection; default selection.yaml in the\n" +
			"output directory, or, if no output directory is given, in the current directory)\n" +
			"and the inventories discover saved in the output directory (default: " + report.DefaultOut + ").\n" +
			"It makes no cloud call and no network call, and reads no attribute of a resource.\n" +
			"For each scope (provider, account and region) it counts the resources listed, by\n" +
			"what manages them, and says how much Terraform covers, and whether the listing\n" +
			"was whole. It then ranks the unmanaged resources by what their type is: by tier,\n" +
			"then by kind (access, keys, network edge and secrets in the critical tier; then data,\n" +
			"compute, messaging, network, observability, DNS, other), then taking each scope in\n" +
			"turn within a kind, so that --top does not hide whole clouds or accounts, then by type\n" +
			"and ID. The same listing always gives the same order.\n" +
			"--scope limits it to scopes that match a pattern, * standing for any text, such as\n" +
			"'aws/123456789012/*'; a pattern that matches none is an error that lists the scopes\n" +
			"there are. --top keeps that many of the ranking (0 keeps all); --format json prints\n" +
			"it as JSON. Resources the selection file excludes by hand, and the cloud's own, are\n" +
			"not counted as unmanaged.\n" +
			"--out-selection <file> also writes a selection file that imports the highest of\n" +
			"the ranking and nothing else, for review, then import --selection <file>: the first\n" +
			"--select-top resources (default " + strconv.Itoa(estate.DefaultBatch) + ", most " + strconv.Itoa(estate.MaxBatch) + ") of the ranking, in its order, of the scopes --scope names.\n" +
			"It never overwrites a file.",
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
			batch, err := estateBatch(cmd.Flags().Changed("select-top"), selectTop, outSelection)
			if err != nil {
				return err
			}
			path, err := estateSelection(dir, selection, len(args) > 0 || cmd.Flags().Changed("out"))
			if err != nil {
				return err
			}
			logging.Infof("estate: reading the selection file %s", path)
			in, err := estate.Load(path, dir)
			if err != nil {
				return err
			}
			if err := estate.CheckScopes(in, scopes); err != nil {
				return err
			}
			if outSelection != "" {
				if err := writeEstateSelection(in, scopes, batch, outSelection); err != nil {
					return err
				}
			}
			return estate.Build(in, estate.Options{Scopes: scopes, Top: top, Provider: estateProvider}).Write(cmd.OutOrStdout(), format)
		},
	}
	addOutFlag(cmd, &out)
	cmd.Flags().StringVar(&selection, "selection", "", "selection file discover wrote (default: selection.yaml in the output directory, or in the current directory if no output directory is given)")
	cmd.Flags().StringVar(&format, "format", estate.FormatMarkdown, "markdown prints the ranking as Markdown; json as JSON")
	cmd.Flags().StringSliceVar(&scopes, "scope", nil, "scope to rank, such as aws/123456789012/eu-west-2, with * for any text; repeat or comma-separate for several (default: all)")
	cmd.Flags().IntVar(&top, "top", estate.DefaultTop, "how many of the ranking to keep, 0 for all")
	cmd.Flags().IntVar(&selectTop, "select-top", 0, "with --out-selection, how many of the ranking the selection file takes, 1 to "+strconv.Itoa(estate.MaxBatch)+" (default "+strconv.Itoa(estate.DefaultBatch)+")")
	cmd.Flags().StringVar(&outSelection, "out-selection", "", "write a selection file that imports the highest of the ranking, and nothing else, to this file, which must not exist yet, to review and import with --selection")
	return cmd
}

// estateBatch returns how many of the ranking the selection file takes:
// selectTop if it was given (given), else the default batch. --select-top
// needs --out-selection to say where the file goes.
func estateBatch(given bool, selectTop int, outSelection string) (int, error) {
	if given && outSelection == "" {
		return 0, errors.New("--select-top needs --out-selection, the file to write the selection to")
	}
	if outSelection == "" {
		return 0, nil
	}
	if !given {
		return estate.DefaultBatch, nil
	}
	return selectTop, estate.CheckBatch(selectTop)
}

// writeEstateSelection writes to path the selection file that imports the
// first batch resources of the ranking of in's scopes, with the selection
// package's writer. It leaves a file that is there alone, as it may hold
// decisions people made, such as discover's selection file; and it writes
// nothing where no unmanaged resource is left to take.
func writeEstateSelection(in *estate.Input, scopes []string, batch int, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return fmt.Errorf("--out-selection %s: the file exists; give a new one, or remove it", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	picked := estate.Build(in, estate.Options{Scopes: scopes, Top: batch})
	if len(picked.Ranking) == 0 {
		return errors.New("--out-selection: no unmanaged resource to select in the scopes ranked")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// Written beside it, then linked into place: a link, unlike a rename,
	// fails if a file appeared at path since the check above.
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := picked.Selection().Save(tmp); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("--out-selection %s: the file exists; give a new one, or remove it", path)
		}
		return err
	}
	logging.Infof("wrote %s with %d of the %d unmanaged resources, for review; then import with --selection %s", path, len(picked.Ranking), picked.Totals.Unmanaged, path)
	return nil
}

// estateSelection returns the selection file estate reads: --selection,
// which must be there, else selection.yaml in the output directory, and, only
// where no output directory was given (outGiven is false), else the one in the
// current directory, where discover writes it by default. A file in the
// current directory is not the one of an output directory the user named.
func estateSelection(out, flag string, outGiven bool) (string, error) {
	if flag != "" {
		return flag, nil
	}
	candidates := []string{filepath.Join(out, importer.DefaultSelectionFile)}
	if !outGiven {
		candidates = append(candidates, importer.DefaultSelectionFile)
	}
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

// estateView is the estate ranking discover --report prints: the same view
// the estate command makes of the selection file path and the inventories
// saved in out, with its defaults. It reads files and calls nothing.
func estateView(path, out string) (importer.EstateView, error) {
	in, err := estate.Load(path, out)
	if err != nil {
		return nil, err
	}
	return estate.Build(in, estate.Options{Top: estate.DefaultTop, Provider: estateProvider}), nil
}
