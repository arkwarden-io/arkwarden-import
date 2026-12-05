// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// Without --finished-at, exporting the same input again says the same
// generated_at: the time the input was written, not the time of the export.
func TestGeneratedAtFollowsTheInputWithoutFinishedAt(t *testing.T) {
	t.Parallel()
	wrote := time.Date(2026, 11, 3, 9, 37, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		doc   string
		out   func(*testing.T) string
		input string
	}{
		{"graph", DocGraph, writeGraphOut, reportFile},
		{"drift summary", DocDriftSummary, writeDrift, report.DriftJSONFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := tc.out(t)
			if err := os.Chtimes(filepath.Join(out, report.Dir, tc.input), wrote, wrote); err != nil {
				t.Fatal(err)
			}
			first := string(build(t, Options{Out: out, Document: tc.doc}))
			time.Sleep(1100 * time.Millisecond)
			if second := string(build(t, Options{Out: out, Document: tc.doc})); second != first {
				t.Errorf("exporting unchanged input again gave another document:\n%s\n%s", first, second)
			}
			if got := generatedAt(Options{}, filepath.Join(out, report.Dir, tc.input)); !got.Equal(wrote) {
				t.Errorf("generated_at is %s, want when the input was written, %s", got, wrote)
			}
		})
	}
}

// --finished-at and Now still win over the input's time, and an input that
// can't be read gives the time of the export.
func TestGeneratedAtPrecedence(t *testing.T) {
	t.Parallel()
	input := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(input, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	finished := time.Date(2026, 11, 3, 9, 37, 0, 0, time.UTC)
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	if got := generatedAt(Options{FinishedAt: finished, Now: func() time.Time { return now }}, input); !got.Equal(finished) {
		t.Errorf("with FinishedAt: %s", got)
	}
	if got := generatedAt(Options{Now: func() time.Time { return now }}, input); !got.Equal(now) {
		t.Errorf("with Now: %s", got)
	}
	if got := generatedAt(Options{}, filepath.Join(t.TempDir(), "missing")); time.Since(got) > time.Minute {
		t.Errorf("without the input: %s, want about now", got)
	}
}
