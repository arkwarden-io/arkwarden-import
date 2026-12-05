// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"strings"
	"testing"
)

// The findings section holds an import ID, an address and a scanner's
// message, which come from the cloud: report.md becomes a pull request body,
// so none of them can break out of its code span, add a link, an image or a
// mention, or end its list item with a line break.
func TestFindingsMarkdownEscapesCloudText(t *testing.T) {
	t.Parallel()
	findings := []Finding{{
		Root:        "aws`<b>",
		Environment: "dev@team",
		Address:     "aws_iam_policy.p[\"`[x](https://example.invalid)\"]",
		Type:        "aws_iam_policy",
		ID:          "arn:aws:iam::1:policy/`<img src=x>[a](https://example.invalid)@team/`p",
		Service:     "iam`@x",
		Scanner:     "conftest",
		Rule:        "r",
		Message:     "name <script> [x](https://example.invalid) @team\n# forged\n- item",
	}}
	got := ListFindings(findings)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "- ") || !strings.HasPrefix(lines[1], "  - conftest: ") {
		t.Fatalf("a finding is more than its heading and one line:\n%s", got)
	}
	// The ID, with its backticks, is one code span: a fence longer than any
	// run in it.
	if want := "``" + findings[0].ID + "``"; !strings.Contains(lines[0], want) {
		t.Errorf("the ID is not one code span, %s:\n%s", want, lines[0])
	}
	// What is not in a code span: no HTML, link, image or mention.
	for _, bad := range []string{"<script", "[x](", "@team"} {
		if strings.Contains(lines[1], bad) {
			t.Errorf("the message holds %q:\n%s", bad, lines[1])
		}
	}
	if strings.Contains(lines[0], "dev@team") {
		t.Errorf("the environment mentions someone:\n%s", lines[0])
	}
}
