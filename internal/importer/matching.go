// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"github.com/arkwarden-io/arkwarden-import/internal/match"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// matchReport returns what the repository m was read from gave the roots,
// for the report: nil for a run without --match.
func matchReport(m *match.Match) *report.Match {
	if m == nil {
		return nil
	}
	matched, unmatched := m.Findings()
	out := &report.Match{Dir: m.Dir}
	for _, f := range matched {
		out.Matched = append(out.Matched, report.MatchItem{Aspect: f.Aspect, Detail: f.Detail})
	}
	for _, f := range unmatched {
		out.Unmatched = append(out.Unmatched, report.MatchItem{Aspect: f.Aspect, Detail: f.Detail})
	}
	return out
}
