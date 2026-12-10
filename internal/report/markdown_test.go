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

// The section of the policies' findings on the selection says whether the
// import stopped for them, quotes what comes from outside, and has no
// section without --policy.
func TestMarkdownPolicyBeforeImport(t *testing.T) {
	findings := []DiscoveryPolicyFinding{
		{Resource: "aws/1/eu-west-2 aws_s3_bucket logs", Rule: "owner", Level: "deny", Message: "no owner tag @team [x](http://e)", Stage: "inventory"},
		{Resource: "aws/1/us-east-1 aws_s3_bucket scratch", Rule: "region", Level: "warn", Message: "outside eu-west-2", Stage: "inventory"},
	}
	d := DiscoveryPolicy{Selected: 5, Breaking: 2, Failures: 1, Warnings: 1, Findings: findings}
	if got := (&Report{}).Markdown(); strings.Contains(got, "Policy before import") {
		t.Errorf("a report without policies has the section:\n%s", got)
	}
	for name, tc := range map[string]struct {
		failOn string
		reused bool
		want   []string
	}{
		"stopped": {failOn: PolicyFailOnFailure, want: []string{"`--policy-fail-on=failure` stopped the import", "nothing was read from the cloud or generated", "2 of 5 selected resources break policy (1 failure, 1 warning)", "(failure) [owner]: no owner tag @<!-- -->team \\[x\\](http://e)", "(warning) [region]: outside eu-west-2"}},
		"advice":  {failOn: PolicyFailOnNever, want: []string{"advice", "2 of 5 selected resources break policy"}},
		"went on": {failOn: PolicyFailOnWarning, want: nil},
		"reused":  {failOn: PolicyFailOnNever, reused: true, want: []string{"stored in the selection file", "didn't run again"}},
	} {
		t.Run(name, func(t *testing.T) {
			dd := d
			if name == "went on" {
				dd = DiscoveryPolicy{Selected: 5}
			}
			r := &Report{Policy: NewImportPolicy(dd, tc.failOn, tc.reused)}
			got := r.Markdown()
			if name == "went on" {
				tc.want = []string{"No finding reached `--policy-fail-on=warning`", "none of 5 selected resources breaks policy"}
				if r.Policy.Stopped {
					t.Error("stopped without findings")
				}
			} else if !strings.Contains(got, "## Policy before import") {
				t.Fatalf("no section:\n%s", got)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("report lacks %q:\n%s", w, got)
				}
			}
		})
	}
}

// Whether findings reach --policy-fail-on: failure takes denies alone,
// warning any finding, never none.
func TestImportPolicyReaches(t *testing.T) {
	for _, tc := range []struct {
		d      DiscoveryPolicy
		failOn string
		want   bool
	}{
		{DiscoveryPolicy{Selected: 2, Breaking: 1, Warnings: 1}, PolicyFailOnFailure, false},
		{DiscoveryPolicy{Selected: 2, Breaking: 1, Warnings: 1}, PolicyFailOnWarning, true},
		{DiscoveryPolicy{Selected: 2, Breaking: 1, Failures: 1}, PolicyFailOnFailure, true},
		{DiscoveryPolicy{Selected: 2, Breaking: 1, Failures: 1}, PolicyFailOnNever, false},
		{DiscoveryPolicy{Selected: 2, Breaking: 1, Failures: 1}, "", false},
		{DiscoveryPolicy{Selected: 2}, PolicyFailOnWarning, false},
	} {
		if got := NewImportPolicy(tc.d, tc.failOn, false).Stopped; got != tc.want {
			t.Errorf("%+v with %q: stopped %v, want %v", tc.d, tc.failOn, got, tc.want)
		}
	}
}
