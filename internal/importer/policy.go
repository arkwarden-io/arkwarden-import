// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// policyEngine judges the selection file's entries with the --policy
// directories (see policycheck); tests replace it.
var policyEngine policycheck.Engine = policycheck.Conftest{}

// resolveSelectionPolicies is resolvePolicies for the commands that judge
// the selection file's entries: discover and policy.
func resolveSelectionPolicies(dirs []string) ([]string, error) {
	return resolvePolicyDirs(dirs, "judging the selection file's entries against policies")
}

// verifyPolicies fails, with OPA's words, when the policies in dirs, which
// resolveSelectionPolicies returned, don't compile or have no rule in
// package inventory. It evaluates no resource.
func verifyPolicies(ctx context.Context, dirs []string) error {
	if err := policycheck.Verify(ctx, policyEngine, dirs); err != nil {
		return fmt.Errorf("--policy: %w", err)
	}
	return nil
}

// judgeSelection judges the entries of the selection file at path with
// the policies in dirs and writes the findings back into it, with the
// policy header: it loads the file as it was saved, so that the policies
// see what a reader of the file sees. The listing is not touched; no
// entry's include changes.
func judgeSelection(ctx context.Context, path string, dirs []string) (*report.DiscoveryPolicy, error) {
	f, err := selection.Load(path)
	if err != nil {
		return nil, err
	}
	summary, err := policycheck.Evaluate(ctx, policyEngine, f, dirs)
	if err != nil {
		return nil, err
	}
	if err := f.Save(path); err != nil {
		return nil, err
	}
	return summary, nil
}

// judgeTimeout bounds judging the listed selection: conftest's version
// and its run, each of which has the scanner time limit as well.
const judgeTimeout = 20 * time.Minute

// judgeListed judges what discover just wrote into the selection file
// (see judgeSelection), and says what the policies found: in a line of
// the log, and in the summary --format json prints. The findings are
// advice and the listing is done and written: a policy run that fails now
// (conftest or OPA failing at run time) is a warning and "could not judge"
// in the summary, and discover still succeeds. Policies that don't compile
// are caught before the listing (see verifyPolicies).
func (r *Run) judgeListed() {
	if len(r.options.Policies) == 0 {
		return
	}
	// The policies are local and bounded by a time limit of their own, and
	// don't take the interrupt's context, so that an interrupt, which still
	// writes the selection file, doesn't leave the file without them.
	ctx, cancel := context.WithTimeout(context.Background(), judgeTimeout)
	defer cancel()
	summary, err := judgeSelection(ctx, r.selectionPath(), r.options.Policies)
	if err != nil {
		logging.Warnf("--policy: could not judge the selection file's entries: %v", err)
		r.policy = &report.DiscoveryPolicy{Error: err.Error(), Findings: []report.DiscoveryPolicyFinding{}}
		logging.Info(r.policy.Line())
		return
	}
	r.policy = summary
	logging.Info(summary.Line())
}

// PolicyOptions are the options of the policy command.
type PolicyOptions struct {
	// Selection is the selection file to judge and update, DefaultSelectionFile
	// if empty.
	Selection string
	// Policies are the directories of the OPA policies.
	Policies []string
	// Format is FormatText, which prints the summary and the findings, or
	// FormatJSON, which prints the summary as JSON.
	Format string
	// Stdout is where the command prints: the command's output (nothing
	// is printed if nil).
	Stdout io.Writer
}

// Policy re-evaluates the policies on the entries of a selection file,
// offline: it lists nothing and calls no cloud, replaces the findings on
// the entries and the file's policy header, and prints what they say. The
// findings are advice: they change no entry's include and no exit code.
func Policy(ctx context.Context, options PolicyOptions) error {
	if len(options.Policies) == 0 {
		return errors.New("--policy is required: the directory of the OPA policies to judge the selection file's entries with")
	}
	switch options.Format {
	case "", FormatText, FormatJSON:
	default:
		return fmt.Errorf("--format must be %s or %s, not %q", FormatText, FormatJSON, options.Format)
	}
	path := options.Selection
	if path == "" {
		path = DefaultSelectionFile
	}
	dirs, err := resolveSelectionPolicies(options.Policies)
	if err != nil {
		return err
	}
	if err := verifyPolicies(ctx, dirs); err != nil {
		return err
	}
	summary, err := judgeSelection(ctx, path, dirs)
	if err != nil {
		return err
	}
	out := options.Stdout
	if out == nil {
		out = io.Discard
	}
	if options.Format == FormatJSON {
		return summary.WriteJSON(out)
	}
	if _, err := fmt.Fprintln(out, summary.Line()); err != nil {
		return err
	}
	for _, finding := range summary.Findings {
		if _, err := fmt.Fprintf(out, "  %-4s %s: [%s] %s\n", finding.Level, finding.Resource, finding.Rule, finding.Message); err != nil {
			return err
		}
	}
	return nil
}
