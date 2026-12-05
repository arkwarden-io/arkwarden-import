// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"strings"
	"testing"
)

// TestMatcherFindsEscapedForms checks that the secrets check (G6) finds a
// value where a generated file writes it escaped: in a quoted string, with
// a template sequence doubled, and in a heredoc.
func TestMatcherFindsEscapedForms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		value   string
		content string
	}{
		{"quote and backslash", `pa"ss\word1`, `url = "jdbc:x://h/db?pw=pa\"ss\\word1"` + "\n"},
		{"line break", "line-one-secret\nline-two-secret", `note = "line-one-secret\nline-two-secret"` + "\n"},
		{"template sequences", "tok-${var.x}-%{if}-end", `note = "tok-$${var.x}-%%{if}-end"` + "\n"},
		{"heredoc", "tok-${var.x}\nsecond-line-1", "note = <<-EOT\ntok-$${var.x}\nsecond-line-1\nEOT\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := NewMatcher([]string{tt.value})
			if !m.in(tt.content) {
				t.Errorf("value not found in %q", tt.content)
			}
			found := InFile(m, "main.tf", tt.content)
			if len(found) == 0 || !strings.Contains(found[0], "contains a value the provider marks sensitive") {
				t.Errorf("InFile = %q, want the sensitive value finding", found)
			}
		})
	}
	if NewMatcher([]string{`pa"ss\word1`}).in(`description = "unrelated-text-here"`) {
		t.Error("a matcher found a value that is not there")
	}
}
