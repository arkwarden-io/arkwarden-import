// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/picker"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/internal/stdinstop"
)

// errNoTerminal is returned when the picker can't run.
var errNoTerminal = errors.New("the picker needs a terminal: edit the selection file instead")

func newPickCmd() *cobra.Command {
	path := importer.DefaultSelectionFile
	var ownerKeys []string
	cmd := &cobra.Command{
		Use:   "pick",
		Short: "Choose in the terminal what a selection file imports",
		Long: "Open a selection file from arkwarden-import discover in the terminal: a tree of its\n" +
			"resources by account, region and type, to include or exclude one at a time or a\n" +
			"group at once, with each resource's owner, a search by it (owner:name),\n" +
			"and a summary of what an import of it would bring under\n" +
			"Terraform. A resource that policies found fault with shows deny or warn and the rules\n" +
			"(see Policy before import in the usage guide). s saves the file; q leaves it as it was.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return pick(cmd.Context(), path, ownerKeys)
		},
	}
	cmd.Flags().StringVar(&path, "selection", importer.DefaultSelectionFile, "selection file to edit, from arkwarden-import discover")
	cmd.Flags().StringSliceVar(&ownerKeys, "owner-keys", nil, "tag or label keys, tried in order, whose value says who owns a resource, to show it and search by it (default: owner, Owner, team, Team; labels on Google Cloud are lowercase)")
	return cmd
}

// pick opens the picker on the selection file at path.
func pick(ctx context.Context, path string, ownerKeys []string) error {
	if !interactive(ctx) {
		return errNoTerminal
	}
	f, err := selection.Load(path)
	if err != nil {
		return err
	}
	f.OwnerKeys = ownerKeys
	saved, err := picker.Run(path, f, adapters.Builtin())
	if err != nil {
		return err
	}
	if saved {
		logging.Infof("saved %s", path)
	} else {
		logging.Infof("left %s as it was", path)
	}
	return nil
}

// interactive reports whether arkwarden-import runs in a terminal someone can
// use: standard input and output both are one, and standard input isn't
// reserved for the stop request (see stdinstop).
func interactive(ctx context.Context) bool {
	if stdinstop.Reserved(ctx) {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}
