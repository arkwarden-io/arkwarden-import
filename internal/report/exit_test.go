// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExitCode(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{nil, ExitOK},
		{errors.New("no"), ExitCouldNotRun},
		{&ExitError{Code: ExitPartial, Err: errors.New("partial")}, ExitPartial},
		{fmt.Errorf("wrapped: %w", &ExitError{Code: ExitIncomplete, Err: errors.New("x")}), ExitIncomplete},
	} {
		if got := ExitCode(tt.err); got != tt.want {
			t.Errorf("ExitCode(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}

// TestExitCodesAreTheDocumentedOnes pins the exit codes, which programs
// that drive arkwarden-import read (see docs/reference/stability.md), and checks
// that the stability page lists each and that report.json's schema allows
// the ones an import ends with.
func TestExitCodesAreTheDocumentedOnes(t *testing.T) {
	t.Parallel()
	codes := map[string]int{
		"ExitOK": ExitOK, "ExitIncomplete": ExitIncomplete, "ExitCouldNotRun": ExitCouldNotRun, "ExitPartial": ExitPartial,
		"ExitDrift": ExitDrift, "ExitDriftRejected": ExitDriftRejected, "ExitInterrupted": ExitInterrupted, "ExitTerminated": ExitTerminated,
	}
	want := map[string]int{
		"ExitOK": 0, "ExitIncomplete": 1, "ExitCouldNotRun": 2, "ExitPartial": 3,
		"ExitDrift": 4, "ExitDriftRejected": 5, "ExitInterrupted": 130, "ExitTerminated": 143,
	}
	if !reflect.DeepEqual(codes, want) {
		t.Errorf("exit codes are %v, want %v: they are part of the command-line contract, so change them only with the version of the contract", codes, want)
	}
	page, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "stability.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{0, 1, 2, 3, 4, 5, 130, 143} {
		if !strings.Contains(string(page), fmt.Sprintf("\n| %d |", code)) {
			t.Errorf("docs/reference/stability.md has no row for exit code %d", code)
		}
	}
	// An import's report records the code it ends with.
	schema := schemaOf(t, "report-v1.schema.json")
	for _, code := range []int{ExitOK, ExitIncomplete, ExitCouldNotRun, ExitPartial, ExitInterrupted, ExitTerminated} {
		r := &Report{}
		r.Finish(nil, nil, false)
		r.SetExitCode(code)
		if err := validateJSON(t, schema, marshalReport(t, r)); err != nil {
			t.Errorf("a report with exit code %d: %v", code, err)
		}
	}
}
