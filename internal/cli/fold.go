// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/fold"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// foldReport is what fold --json prints, one JSON document: the groups
// folded, the moved blocks, what stays as it is, and the files the fold
// changes or adds, relative to the directory. Its arrays are never null.
type foldReport struct {
	Groups []foldGroup `json:"groups"`
	Moves  []foldMove  `json:"moves"`
	Notes  []string    `json:"notes"`
	Files  []string    `json:"files"`
}

// foldGroup is a group of resources folded into one.
type foldGroup struct {
	// Address is where the folded resource is, such as
	// aws_sqs_queue.sqs_queues, the one --only takes.
	Address string   `json:"address"`
	Type    string   `json:"type"`
	Name    string   `json:"name"`
	File    string   `json:"file"`
	Keys    []string `json:"keys"`
	Fields  []string `json:"fields"`
}

// foldMove is a moved block: what was at From is at To.
type foldMove struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func newFoldCmd() *cobra.Command {
	var jsonOut, dryRun bool
	var only []string
	cmd := &cobra.Command{
		Use:   "fold <directory>",
		Short: "Fold similar resources of a Terraform directory into one with a for_each",
		Long: "Fold the resources of the .tf files of a directory that are alike, three or\n" +
			"more of one type, in one file, whose blocks differ only in literal values, into\n" +
			"one resource with a for_each, as import --fold for_each does. The files are\n" +
			"rewritten in place: the references to the resources follow, a locals.tf has\n" +
			"what each key sets, and a moves.tf has a moved block for each resource, so a\n" +
			"plan shows the moves alone and state follows. Nothing is imported.\n" +
			"--dry-run writes nothing. --json prints one JSON document: the groups, with\n" +
			"the address of each, such as aws_sqs_queue.sqs_queues, the moved blocks, what\n" +
			"stays as it is and why, and the files changed or added, relative to the\n" +
			"directory. --only folds the groups at the addresses given, as a dry run prints\n" +
			"them, and leaves the others; an address means the same with or without it.\n" +
			"A directory that is a symbolic link is refused, and so are .tf files that are:\n" +
			"they are skipped, with a note. Nothing folding is not an error.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFold(cmd.OutOrStdout(), args[0], foldOptions{JSON: jsonOut, DryRun: dryRun, Only: only})
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "print what is folded as one JSON document: groups, moves, notes and files")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "write nothing; print what would be folded")
	cmd.Flags().StringSliceVar(&only, "only", nil, "fold only the groups at these addresses, as a dry run prints them, such as aws_sqs_queue.sqs_queues (default: every group)")
	return cmd
}

// foldOptions are what fold is asked.
type foldOptions struct {
	JSON, DryRun bool
	Only         []string
}

// runFold folds the .tf files of dir, writes them unless asked not to, and
// prints what it did to w.
func runFold(w io.Writer, dir string, opts foldOptions) error {
	files, skipped, err := readFoldDir(dir)
	if err != nil {
		return err
	}
	var only []string
	for _, a := range opts.Only {
		if a = strings.TrimSpace(a); a != "" {
			only = append(only, a)
		}
	}
	res, err := fold.Files(files, fold.Options{Only: only})
	if err != nil {
		return err
	}
	names := make([]string, 0, len(res.Files))
	for name := range res.Files {
		// The files fold makes are in dir, and only there: it knows a
		// file by its name. One that is something else, such as a
		// symbolic link to a file elsewhere, isn't written to.
		if name != filepath.Base(name) {
			return fmt.Errorf("fold would write %s outside %s", name, dir)
		}
		if err := fsutil.CheckFile(filepath.Join(dir, name)); err != nil {
			return err
		}
		names = append(names, name)
	}
	slices.Sort(names)
	if !opts.DryRun {
		if err := res.Write(dir); err != nil {
			return err
		}
	}
	notes := slices.Concat(skipped, res.Notes)
	if opts.JSON {
		return printFoldJSON(w, res, notes, names)
	}
	printFoldText(w, dir, res, notes, names, opts.DryRun)
	return nil
}

// readFoldDir reads the regular .tf files of dir, by name, and says in
// skipped which it left, being links. It fails on a dir that is a link, or
// isn't a directory.
func readFoldDir(dir string) (files map[string][]byte, skipped []string, err error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("%s is a symbolic link: fold works on a directory, not a link to one", dir)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	files = map[string][]byte{}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".tf") || e.IsDir() {
			continue
		}
		if !e.Type().IsRegular() {
			skipped = append(skipped, name+" is not a regular file, so it is not read or changed")
			continue
		}
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, nil, err
		}
		files[name] = content
	}
	return files, skipped, nil
}

// printFoldJSON prints res as the document foldReport is.
func printFoldJSON(w io.Writer, res *fold.Result, notes, names []string) error {
	out := foldReport{
		Groups: make([]foldGroup, 0, len(res.Groups)),
		Moves:  make([]foldMove, 0, len(res.Moves)),
		Notes:  nonNil(notes),
		Files:  nonNil(names),
	}
	for _, g := range res.Groups {
		out.Groups = append(out.Groups, foldGroup{
			Address: g.Address(), Type: g.Type, Name: g.Name, File: g.File,
			Keys: nonNil(g.Keys), Fields: nonNil(g.Fields),
		})
	}
	for _, m := range res.Moves {
		out.Moves = append(out.Moves, foldMove{From: m.From, To: m.To})
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return errors.New("print the fold: " + err.Error())
	}
	return nil
}

// nonNil returns s, or an empty slice for none, so that it is [] in JSON.
func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// printFoldText prints a short summary of what was folded, and what stays.
func printFoldText(w io.Writer, dir string, res *fold.Result, notes, names []string, dryRun bool) {
	if len(res.Groups) == 0 {
		fmt.Fprintf(w, "Nothing to fold in %s.\n", dir)
	}
	for _, line := range res.Summary() {
		fmt.Fprintln(w, line)
	}
	for _, n := range notes {
		fmt.Fprintln(w, "note: "+n)
	}
	if len(names) == 0 {
		return
	}
	verb := "Changed"
	if dryRun {
		verb = "Would change"
	}
	fmt.Fprintf(w, "%s %s, with %d moved blocks.\n", verb, strings.Join(names, ", "), len(res.Moves))
}
