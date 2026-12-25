// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"fmt"

	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// What a selection file made from the ranking holds.
const (
	// DefaultBatch is how many of the ranking a selection file takes unless
	// asked for another number: small enough to review in one pull request.
	DefaultBatch = 50
	// MaxBatch is the most a selection file takes.
	MaxBatch = 500
	// SelectionNote is the note on each entry, for the people who review it.
	SelectionNote = "from estate ranking"
)

// CheckBatch fails if n isn't a number of resources a selection file may
// take, 1 to MaxBatch.
func CheckBatch(n int) error {
	if n < 1 || n > MaxBatch {
		return fmt.Errorf("--select-top %d: give a number of resources from 1 to %d", n, MaxBatch)
	}
	return nil
}

// Selection returns the selection file that imports the resources of the
// ranking and nothing else: its defaults leave out whatever it doesn't
// name, and each resource has an entry that includes it, by type, ID and
// scope as the selection file discover wrote has them. Nothing of the
// resource but that is in it; the naming convention of the file it was
// ranked from is kept. Make the ranking with Options.Top set to the
// batch (see CheckBatch); the file is in the order of the ranking, which
// Save sorts again, so the same ranking always gives the same file.
func (r *Report) Selection() *selection.File {
	f := &selection.File{Version: selection.Version, Defaults: selection.Defaults{Include: false}, Naming: r.naming}
	for _, x := range r.Ranking {
		if x.undecided {
			continue
		}
		f.Resources = append(f.Resources, selection.Resource{Type: x.Type, ID: x.ID, Scope: x.Scope, Include: true, Note: SelectionNote})
	}
	return f
}
