// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// StageGenerated is the stage of findings about the generated
// configuration of a resource, which import --policy-preview puts on its
// entry.
const StageGenerated = "generated"

// Preview judges the entries of f as Evaluate does, and adds to them what
// the policies said about the generated configuration, found: the findings
// of the verification gate's conftest, on each entry of the resource one is
// about, with stage generated. It replaces what an earlier judgement left
// on the entries and in f's header, and changes no entry's include. It
// returns the findings no entry is of, such as one about a resource that
// follows another, or about no resource in particular.
func Preview(ctx context.Context, engine Engine, f *selection.File, policies []string, found []report.Finding) ([]report.Finding, error) {
	if _, err := Evaluate(ctx, engine, f, policies); err != nil {
		// Policies for the generated configuration alone have no rule in
		// package inventory: only the header is left to write.
		if !errors.Is(err, ErrNoRule) {
			return nil, err
		}
		version, err := engine.Version(ctx)
		if err != nil {
			return nil, err
		}
		digest, err := Digest(version, policies)
		if err != nil {
			return nil, err
		}
		inputs, err := InputsDigest(f)
		if err != nil {
			return nil, err
		}
		Apply(f, nil, selection.PolicyRun{Digest: digest, Inputs: inputs, Engine: version})
	}
	var unmatched []report.Finding
	for _, finding := range found {
		entries := entriesOf(f, finding)
		finding.Message = cleanMessage(finding.Message)
		if len(entries) == 0 {
			unmatched = append(unmatched, finding)
			continue
		}
		level := Deny
		if finding.Severity == "warning" {
			level = Warn
		}
		for _, i := range entries {
			f.Resources[i].Policy = append(f.Resources[i].Policy, selection.PolicyFinding{
				Rule: finding.Rule, Level: string(level), Message: finding.Message, Stage: StageGenerated,
			})
		}
	}
	for i := range f.Resources {
		slices.SortFunc(f.Resources[i].Policy, compareFindings)
		f.Resources[i].Policy = slices.Compact(f.Resources[i].Policy)
	}
	return unmatched, nil
}

// entriesOf returns the indices of the entries of f that finding is about:
// those of its type and ID in its scope, else, for a resource the file
// keeps under another scope of the same account, such as a global one that
// a regional call listed, the one entry of that account.
func entriesOf(f *selection.File, finding report.Finding) []int {
	if finding.Type == "" || finding.ID == "" {
		return nil
	}
	var exact, account []int
	for i, r := range f.Resources {
		if r.Type != finding.Type || r.ID != finding.ID {
			continue
		}
		switch {
		case r.Scope == finding.Scope:
			exact = append(exact, i)
		case r.Scope == "" || accountOf(r.Scope) == accountOf(finding.Scope):
			account = append(account, i)
		}
	}
	if len(exact) == 0 && len(account) == 1 {
		return account
	}
	return exact
}

// accountOf is the provider and account of a scope such as
// aws/123456789012/eu-west-2.
func accountOf(scope string) string {
	parts := strings.SplitN(scope, "/", 3)
	return strings.Join(parts[:min(len(parts), 2)], "/")
}

// compareFindings orders the findings of an entry.
func compareFindings(a, b selection.PolicyFinding) int {
	return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Message, b.Message), cmp.Compare(a.Level, b.Level), cmp.Compare(a.Stage, b.Stage))
}
