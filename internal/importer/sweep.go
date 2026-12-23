// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/sweep"
)

// sweepOutput is the last look at what a command wrote beside the roots the
// verification gate checked: the report directory, the checkpoints, the
// files of extra (the selection file, the directories of the roots), for a
// credential (see the sweep package). It replaces what it finds in them and
// warns, by file and format and never by value. A credential it can't
// replace, in configuration, fails the command: that is the one place a
// secret is never to be left.
func sweepOutput(out string, extra ...string) error {
	paths := []string{
		filepath.Join(out, report.Dir),
		rootCheckpoints.base(out),
		mergeCheckpoints.base(out),
	}
	// A root's file of secret values is left as the gate leaves it: only
	// where git ignores it and doesn't track it.
	var leave []string
	for _, p := range extra {
		if p == "" {
			continue
		}
		paths = append(paths, p)
		if verdict, ok := gate.DecideSecretsFile(context.Background(), p); ok && verdict.Exempt {
			leave = append(leave, filepath.Join(p, gate.SecretsFile))
		}
	}
	findings, err := sweep.Paths(out, paths, nil, leave...)
	if err != nil {
		return fmt.Errorf("looking through the output for secrets: %w", err)
	}
	var left []string
	for _, f := range findings {
		logging.Warnf("%s", f)
		if !f.Scrubbed {
			left = append(left, f.File)
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("a credential is left in %s: remove it and run again", strings.Join(left, ", "))
	}
	return nil
}

// sweepRoots returns the directories of the roots r's report lists, for
// sweepOutput.
func (r *Run) sweepRoots() []string {
	roots := make([]string, 0, len(r.report.Directories))
	for _, d := range r.report.Directories {
		roots = append(roots, filepath.Join(r.options.Out, filepath.FromSlash(d.Path)))
	}
	return roots
}

// writeSelectionSwept writes the selection file (see writeSelection) and
// sweeps it for credentials.
func (r *Run) writeSelectionSwept(partial bool) error {
	if err := r.writeSelection(partial); err != nil {
		return err
	}
	return sweepOutput(r.options.Out, r.selectionPath())
}

// writeReportSwept writes r's report and sweeps it and the roots it lists
// for credentials.
func (r *Run) writeReportSwept() error {
	if err := r.report.WriteFiles(r.options.Out); err != nil {
		return err
	}
	return sweepOutput(r.options.Out, r.sweepRoots()...)
}

// writeDriftSwept writes d's files to out and sweeps them for credentials.
func writeDriftSwept(d *report.Drift, out string) error {
	if err := d.WriteFiles(out); err != nil {
		return err
	}
	return sweepOutput(out)
}
