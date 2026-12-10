// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// planDiagnostic is what a failed init or plan returns: a long diagnostic
// over many lines.
func planDiagnostic() string {
	return "terraform init: exit status 1\n" + strings.Repeat("Error: Failed to query available provider packages\n", 100)
}

func TestQuoteError(t *testing.T) {
	long := strings.Repeat("x", maxLine+10)
	for name, tt := range map[string]struct{ in, want string }{
		"empty":     {"", ""},
		"one line":  {"remote backends aren't supported", "remote backends aren't supported"},
		"trailing":  {"one line\n", "one line"},
		"many":      {"first\nsecond\nthird", "first [cut: verify.json has it all]"},
		"too long":  {long, strings.Repeat("x", maxLine) + " [cut: verify.json has it all]"},
		"long many": {long + "\nmore", strings.Repeat("x", maxLine) + " [cut: verify.json has it all]"},
	} {
		if got := quoteError(tt.in, "verify.json"); got != tt.want {
			t.Errorf("%s: quoteError = %q, want %q", name, got, tt.want)
		}
	}
}

// The error of a root that couldn't be checked is quoted by its first line,
// in the structure and in the text.
func TestVerifyResultQuotesRootErrors(t *testing.T) {
	roots := []verifiedRoot{{Path: "aws/1/a", Error: planDiagnostic()}}

	r := verifyResult(roots, report.ExitIncomplete, "out")
	text := verifyText(r)

	want := "terraform init: exit status 1 [cut: verify.json has it all]"
	if r.Roots[0].Error != want || !strings.Contains(text, "aws/1/a couldn't be checked: "+want) || strings.Contains(text, "Failed to query") {
		t.Errorf("error %q, text %q", r.Roots[0].Error, text)
	}
}

// A drift result lists the first failed roots, each by the first line of
// its error, and counts the rest.
func TestDriftResultBoundsFailedRoots(t *testing.T) {
	d := &report.Drift{}
	for i := range maxResultList + 7 {
		d.Roots = append(d.Roots, report.DriftRoot{Path: fmt.Sprintf("aws/%d/eu-west-2", i), Error: planDiagnostic()})
	}

	r := driftResult(d, report.ExitCouldNotRun, "generated")

	if len(r.FailedRoots) != maxResultList+1 || r.FailedRoots[maxResultList] != "and 7 more in drift.md" {
		t.Fatalf("failed roots: %d, last %q", len(r.FailedRoots), r.FailedRoots[len(r.FailedRoots)-1])
	}
	if got := r.FailedRoots[0]; !strings.HasSuffix(got, "terraform init: exit status 1 [cut: drift.md has it all]") || strings.Contains(got, "\n") {
		t.Errorf("first failed root: %q", got)
	}
}

// An import's lists are as long as maxResultList, with a count of the rest.
func TestImportResultBoundsTheLists(t *testing.T) {
	r := &report.Report{}
	for i := range maxResultList + 3 {
		r.Failures = append(r.Failures, fmt.Sprintf("failure %d\n%s", i, "detail\n"))
		r.Warnings = append(r.Warnings, fmt.Sprintf("warning %d", i))
		r.NotInCloud = append(r.NotInCloud, report.NotInCloud{Path: "aws/1", Address: "aws_sqs_queue.q", ID: fmt.Sprint(i)})
		r.Moved = append(r.Moved, report.Move{Type: "aws_sqs_queue", ID: fmt.Sprint(i)})
	}
	r.Departed = []report.Move{{Type: "aws_sqs_queue", ID: "1"}}

	got := importResult("out", r, 0)

	if len(got.NotInCloud) != maxResultList || got.MoreNotInCloud != 3 || len(got.Moved) != maxResultList || got.MoreMoved != 3 || len(got.Departed) != 1 || got.MoreDeparted != 0 {
		t.Errorf("lists: %d (+%d) not in cloud, %d (+%d) moved, %d (+%d) departed", len(got.NotInCloud), got.MoreNotInCloud, len(got.Moved), got.MoreMoved, len(got.Departed), got.MoreDeparted)
	}
	for name, list := range map[string][]string{"failures": got.Failures, "warnings": got.Warnings} {
		if len(list) != maxResultList+1 || list[maxResultList] != "and 3 more in report.md" {
			t.Errorf("%s: %d, last %q", name, len(list), list[len(list)-1])
		}
	}
	if want := "failure 0 [cut: report.md has it all]"; got.Failures[0] != want {
		t.Errorf("first failure %q, want %q", got.Failures[0], want)
	}
}
