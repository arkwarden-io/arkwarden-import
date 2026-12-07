// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"strings"
	"testing"
)

// Text from the cloud stays on its line, mentions no one and hides
// nothing that follows it.
func TestMarkdownCloudText(t *testing.T) {
	const evil = "x`\n\n## Injected\n<!--\n@someone |"
	r := &Report{
		Tags:     []TagCount{{Key: "team", Value: evil, CoverageTotal: CoverageTotal{Discovered: 1}}},
		Excluded: []Excluded{{Type: "aws_s3_bucket", ID: evil, Reason: evil}},
		Warnings: []string{evil},
		Failures: []string{evil},
	}
	md := r.Markdown()
	for _, bad := range []string{"\n## Injected", "<!--\n", "\n@someone"} {
		if strings.Contains(md, bad) {
			t.Errorf("the report holds %q:\n%s", bad, md)
		}
	}
	for _, want := range []string{"\n## Excluded\n", "\n## Failures\n", "| ``x`  ## Injected <!-- @someone \\|`` | 1 |", "&lt;!-- @<!-- -->someone"} {
		if !strings.Contains(md, want) {
			t.Errorf("the report lacks %q:\n%s", want, md)
		}
	}
}

// The report says what the roots matched of the repository --match read
// and what they kept, and nothing for a run without it. The repository's
// directory and its text stay on their lines.
func TestMarkdownMatch(t *testing.T) {
	if md := (&Report{}).Markdown(); strings.Contains(md, "repository") {
		t.Errorf("a run without --match mentions a repository:\n%s", md)
	}
	r := &Report{Match: &Match{
		Dir:       "../terraform\n## Injected",
		Matched:   []MatchItem{{Aspect: "layout", Detail: "every resource in main.tf"}},
		Unmatched: []MatchItem{{Aspect: "provider", Detail: "kept ~> 6.67 | not ~> 5.0"}},
	}}
	md := r.Markdown()
	for _, want := range []string{"\n## Matched to your repository\n", "\n## Not matched to your repository\n", "- **layout**: every resource in main.tf\n", "- **provider**: kept ~&gt; 6.67 \\| not ~&gt; 5.0\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("the report lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "\n## Injected") {
		t.Errorf("the directory broke out of its line:\n%s", md)
	}
	if md := (&Report{Match: &Match{Dir: "repo"}}).Markdown(); !strings.Contains(md, "nothing in it applied") {
		t.Errorf("a repository that gave nothing isn't said so:\n%s", md)
	}
}
