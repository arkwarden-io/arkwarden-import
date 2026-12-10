// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Level is how serious a finding is: what the rule that made it is.
type Level string

const (
	// Deny is a finding of a deny rule.
	Deny Level = "deny"
	// Warn is a finding of a warn rule.
	Warn Level = "warn"
)

// StageInventory is the stage of findings about the selection file's
// entries, before any provider read. The generated configuration's
// findings will have their own.
const StageInventory = "inventory"

// Finding is one thing a policy says about a selected resource.
type Finding struct {
	// Rule is the rule's name: the rule key of the object the policy
	// returns, else the namespace.
	Rule  string `json:"rule"`
	Level Level  `json:"level"`
	// Message is the policy's.
	Message string `json:"message"`
	// Resource is the key of the entry it is about (see Resource.Key).
	Resource string `json:"resource"`
	Stage    string `json:"stage"`
}

// sortFindings puts findings in the order that keeps reports and diffs
// stable: by resource, rule, level (deny first), then message.
func sortFindings(findings []Finding) {
	slices.SortStableFunc(findings, func(a, b Finding) int {
		return cmp.Or(
			cmp.Compare(a.Resource, b.Resource),
			cmp.Compare(a.Rule, b.Rule),
			cmp.Compare(a.Level, b.Level), // "deny" sorts before "warn"
			cmp.Compare(a.Message, b.Message),
		)
	})
}

// inputFile names the file of the entry at index i, which conftest
// reports its results by.
func inputFile(i int) string {
	return fmt.Sprintf("%08d.json", i)
}

// parseReport reads conftest's JSON report of the files inputFile names:
// a result per file and namespace, whose failures (deny rules) and
// warnings (warn rules) are findings about keys[i], the entry of file i.
// A rule that returns an object, such as {"msg": ..., "rule": "owner"},
// has its keys besides msg in the result's metadata, where the rule's name
// is.
func parseReport(out []byte, keys []string) ([]Finding, error) {
	type result struct {
		Msg      string         `json:"msg"`
		Metadata map[string]any `json:"metadata"`
	}
	var results []struct {
		Filename  string   `json:"filename"`
		Successes int      `json:"successes"`
		Warnings  []result `json:"warnings"`
		Failures  []result `json:"failures"`
	}
	if err := json.Unmarshal(out, &results); err != nil {
		return nil, fmt.Errorf("conftest output: %w", err)
	}
	var findings []Finding
	add := func(file string, level Level, r result) error {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		i, err := strconv.Atoi(name)
		if err != nil || i < 0 || i >= len(keys) || inputFile(i) != filepath.Base(file) {
			return fmt.Errorf("conftest output: a result for %q, which is not an input file", file)
		}
		rule := Namespace
		if named, ok := r.Metadata["rule"].(string); ok && strings.TrimSpace(named) != "" {
			rule = strings.TrimSpace(named)
		}
		findings = append(findings, Finding{Rule: rule, Level: level, Message: cleanMessage(r.Msg), Resource: keys[i], Stage: StageInventory})
		return nil
	}
	// No rule of the namespace evaluated, such as a policy in another
	// package: conftest passes, but nothing was checked.
	evaluated := 0
	for _, r := range results {
		evaluated += r.Successes + len(r.Failures) + len(r.Warnings)
	}
	if len(keys) > 0 && evaluated == 0 {
		return nil, fmt.Errorf("%w: check the policies' package name", ErrNoRule)
	}
	for _, r := range results {
		for _, f := range r.Failures {
			if err := add(r.Filename, Deny, f); err != nil {
				return nil, err
			}
		}
		for _, w := range r.Warnings {
			if err := add(r.Filename, Warn, w); err != nil {
				return nil, err
			}
		}
	}
	sortFindings(findings)
	return findings, nil
}

// maxMessageRunes caps a finding's message: a policy's text lands in the
// selection file and the summary.
const maxMessageRunes = 1000

// cleanMessage returns a policy's message with every control character
// (U+0000 to U+001F, U+007F) removed, so that it can't move the cursor or
// start a line of its own in a terminal or in the file, and cut to
// maxMessageRunes.
func cleanMessage(msg string) string {
	var b strings.Builder
	n := 0
	for _, r := range msg {
		if r <= 0x1f || r == 0x7f {
			continue
		}
		if n == maxMessageRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// ErrNoRule is why a check finds no rule of the policies in package
// inventory to evaluate: policies that are in another package, or have
// none. A command whose --policy also checks the generated roots, as
// import does, can tell policies written for those from a typo.
var ErrNoRule = errors.New("no rule in package " + Namespace + " evaluated")
