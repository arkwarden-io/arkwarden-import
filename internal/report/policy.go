// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/report/mdtext"
)

// Values of --policy-fail-on, and of ImportPolicy.FailOn.
const (
	// PolicyFailOnNever lists the findings and never stops the import.
	PolicyFailOnNever = "never"
	// PolicyFailOnFailure stops the import before it generates anything when a
	// selected resource has a finding of a deny rule.
	PolicyFailOnFailure = "failure"
	// PolicyFailOnWarning stops it for a finding of a warn rule too.
	PolicyFailOnWarning = "warning"
)

// ImportPolicy is what the --policy directories said about the entries of
// the selection file that include a resource, before the import read
// anything from the cloud, or about what it listed (see AfterListing):
// the inventory stage of the policy checks. It
// is the same judgement discover --policy and the policy command make
// (see DiscoveryPolicy); the import adds whether it stopped for it.
type ImportPolicy struct {
	// FailOn is --policy-fail-on: failure, warning or never.
	FailOn string `json:"fail_on"`
	// FailOnUnjudged is --policy-fail-on-unjudged.
	FailOnUnjudged bool `json:"fail_on_unjudged,omitempty"`
	// Stopped says the findings reached FailOn, or that there are Unjudged
	// entries with FailOnUnjudged, so that the import ended
	// with exit code 6 before it generated anything.
	Stopped bool `json:"stopped"`
	// AfterListing says the judgement is of what the selection keeps of
	// the listing, made once everything was listed: a gated import judges
	// the file's entries first, and only one that passes lists.
	AfterListing bool `json:"after_listing,omitempty"`
	// Digest and Engine are the policy files and the conftest and OPA
	// releases the findings are of (see DiscoveryPolicy).
	Digest string `json:"digest"`
	Engine string `json:"engine"`
	// Selected counts the entries that include a resource, and Breaking
	// those of them with a finding. Failures counts the breaking entries
	// with a deny finding, Warnings those with warn findings alone.
	Selected int `json:"selected"`
	Breaking int `json:"breaking"`
	Failures int `json:"failures"`
	Warnings int `json:"warnings"`
	// Unjudged counts the selected entries whose tags weren't read (see
	// DiscoveryPolicy).
	Unjudged int `json:"unjudged,omitempty"`
	// Findings are the findings on the selected entries, by resource (its
	// scope, type and ID), rule and message.
	Findings []DiscoveryPolicyFinding `json:"findings"`
}

// NewImportPolicy returns what d, the judgement of the selection file's
// entries, means for an import with --policy-fail-on set to failOn and
// --policy-fail-on-unjudged to failOnUnjudged, and whether it stopped it.
func NewImportPolicy(d DiscoveryPolicy, failOn string, failOnUnjudged bool) *ImportPolicy {
	p := &ImportPolicy{
		FailOn: failOn, FailOnUnjudged: failOnUnjudged, Unjudged: d.Unjudged,
		Digest: d.Digest, Engine: d.Engine,
		Selected: d.Selected, Breaking: d.Breaking, Failures: d.Failures, Warnings: d.Warnings,
		Findings: d.Findings,
	}
	if p.Findings == nil {
		p.Findings = []DiscoveryPolicyFinding{}
	}
	p.Stopped = p.Reaches() || (failOnUnjudged && p.Unjudged > 0)
	return p
}

// Reaches reports whether the findings are at or above FailOn: a failure
// for failure, any finding for warning, none for never. A resource the
// policies say nothing about, such as one whose tags weren't read, has no
// finding, so only --policy-fail-on-unjudged stops the import for it.
func (p *ImportPolicy) Reaches() bool {
	switch p.FailOn {
	case PolicyFailOnFailure:
		return p.Failures > 0
	case PolicyFailOnWarning:
		return p.Breaking > 0
	}
	return false
}

// Line is the summary of p in one line, as DiscoveryPolicy.Line says it.
func (p *ImportPolicy) Line() string {
	return DiscoveryPolicy{Selected: p.Selected, Breaking: p.Breaking, Failures: p.Failures, Warnings: p.Warnings, Unjudged: p.Unjudged}.Line()
}

// policyMarkdown writes the section of what the policies said about the
// selection before the import, ahead of the findings of the generated
// roots.
func (r *Report) policyMarkdown(b *strings.Builder) {
	p := r.Policy
	if p == nil {
		return
	}
	b.WriteString("\n## Policy before import\n\n")
	judged, before := "the selection file's entries before anything was read from the cloud: they saw what the file says about each resource", "nothing was read from the cloud or generated"
	if p.AfterListing {
		judged, before = "what the selection takes in of the listing, before any root was generated: they saw what a selection file says about each resource", "nothing was generated"
	}
	b.WriteString("Your policies (`--policy`, `package inventory`) judged " + judged + ", not its attributes, which `Findings by resource` has once the roots are generated. ")
	switch {
	case p.Stopped && !p.Reaches():
		b.WriteString("`--policy-fail-on-unjudged` stopped the import because the tags of selected resources weren't read, so " + before + ".\n\n")
	case p.Stopped:
		fmt.Fprintf(b, "`--policy-fail-on=%s` stopped the import on these findings, so %s.\n\n", p.FailOn, before)
	case p.FailOn == PolicyFailOnNever || p.FailOn == "":
		b.WriteString("The findings are advice: without `--policy-fail-on` they don't change what is imported or the exit code.\n\n")
	default:
		fmt.Fprintf(b, "No finding reached `--policy-fail-on=%s`, so the import went on.\n\n", p.FailOn)
	}
	b.WriteString(strings.TrimPrefix(p.Line(), "policy: ") + ".\n")
	if len(p.Findings) == 0 {
		return
	}
	b.WriteString("\n")
	for _, f := range p.Findings {
		level := f.Level
		switch level {
		case "deny":
			level = "failure"
		case "warn":
			level = "warning"
		}
		// The resource, rule and message come from the cloud's names and
		// the user's policies.
		fmt.Fprintf(b, "- %s (%s) [%s]: %s\n", mdtext.Code(f.Resource), level, mdtext.Prose(f.Rule), mdtext.Prose(f.Message))
	}
}
