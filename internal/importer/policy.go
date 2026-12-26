// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
// see what a reader of the file sees. The listing is not touched, and no
// entry's include changes unless exclude, --policy-exclude, asks for it:
// then the entries that break a deny rule are left out, and returned.
func judgeSelection(ctx context.Context, path string, dirs []string, exclude string) (*report.DiscoveryPolicy, []selection.Resource, error) {
	f, err := selection.Load(path)
	if err != nil {
		return nil, nil, err
	}
	summary, err := policycheck.Evaluate(ctx, policyEngine, f, dirs)
	if err != nil {
		return nil, nil, err
	}
	var excluded []selection.Resource
	if exclude == report.PolicyFailOnFailure {
		if excluded, err = policycheck.Exclude(f); err != nil {
			return nil, nil, err
		}
		summary.Excluded = len(excluded)
	}
	if err := f.Save(path); err != nil {
		return nil, nil, err
	}
	return summary, excluded, nil
}

// checkPolicyExclude rejects a --policy-exclude that isn't failure, or that
// has no policies to judge with.
func checkPolicyExclude(exclude string, policies []string) error {
	switch {
	case exclude == "":
		return nil
	case exclude != report.PolicyFailOnFailure:
		return fmt.Errorf("--policy-exclude must be %s, not %q", report.PolicyFailOnFailure, exclude)
	case len(policies) == 0:
		return errors.New("--policy-exclude needs --policy: the directories of the OPA policies that judge the selection file's entries")
	}
	return nil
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
// are caught before the listing (see verifyPolicies). With
// --policy-exclude it is an error: the file would include what the user
// asked to have left out.
func (r *Run) judgeListed() error {
	if len(r.options.Policies) == 0 {
		return nil
	}
	// The policies are local and bounded by a time limit of their own, and
	// don't take the interrupt's context, so that an interrupt, which still
	// writes the selection file, doesn't leave the file without them.
	ctx, cancel := context.WithTimeout(context.Background(), judgeTimeout)
	defer cancel()
	summary, excluded, err := judgeSelection(ctx, r.selectionPath(), r.options.Policies, r.options.PolicyExclude)
	if err != nil && r.options.PolicyExclude != "" {
		return fmt.Errorf("--policy-exclude: could not judge the selection file's entries, so none was left out of %s: %w", r.selectionPath(), err)
	}
	if err != nil {
		logging.Warnf("--policy: could not judge the selection file's entries: %v", err)
		r.policy = &report.DiscoveryPolicy{Error: err.Error(), Findings: []report.DiscoveryPolicyFinding{}}
		logging.Info(r.policy.Line())
		return nil
	}
	r.policy = summary
	// The summary of what was listed counts them as left out.
	reasons := map[string]string{}
	for _, e := range excluded {
		reasons[e.Scope+"\n"+e.Type+" "+e.ID] = e.Reason
	}
	for i := range r.listed {
		l := &r.listed[i]
		if reason := reasons[l.Scope+"\n"+l.Type+" "+l.ID]; reason != "" {
			l.Include, l.Reason = false, reason
		}
	}
	logging.Info(summary.Line())
	return nil
}

// PolicyOptions are the options of the policy command.
type PolicyOptions struct {
	// Selection is the selection file to judge and update, DefaultSelectionFile
	// if empty.
	Selection string
	// Policies are the directories of the OPA policies.
	Policies []string
	// Exclude is --policy-exclude (see Options.PolicyExclude).
	Exclude string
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
// findings are advice: they change no exit code, and no entry's include
// unless --policy-exclude asks for it.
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
	if err := checkPolicyExclude(options.Exclude, options.Policies); err != nil {
		return err
	}
	dirs, err := resolveSelectionPolicies(options.Policies)
	if err != nil {
		return err
	}
	if err := verifyPolicies(ctx, dirs); err != nil {
		return err
	}
	summary, _, err := judgeSelection(ctx, path, dirs, options.Exclude)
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

// checkPolicyFailOn rejects a --policy-fail-on that isn't failure, warning
// or never, or that, like --policy-fail-on-unjudged, has nothing to judge: it needs --policy, which says
// the rules, and --selection, whose entries they judge. Discover and the
// policy command only report, so discover has no such flag.
func checkPolicyFailOn(options Options) error {
	switch options.PolicyFailOn {
	case "", report.PolicyFailOnNever, report.PolicyFailOnFailure, report.PolicyFailOnWarning:
	default:
		return fmt.Errorf("--policy-fail-on must be %s, %s or %s, not %q", report.PolicyFailOnFailure, report.PolicyFailOnWarning, report.PolicyFailOnNever, options.PolicyFailOn)
	}
	if !options.gated() {
		return nil
	}
	flag, _, _ := strings.Cut(options.gateFlag(), "=")
	switch {
	case options.discovers():
		return fmt.Errorf("%s is for import: discover and the policy command only report what the policies find", flag)
	case len(options.Policies) == 0:
		return fmt.Errorf("%s needs --policy: the directories of the OPA policies that judge the selection file's entries", flag)
	case options.Selection == "":
		return fmt.Errorf("%s needs --selection: the policies judge the entries of a selection file, and --all has none", flag)
	}
	return nil
}

// judgesSelection reports whether an import checks the selection file's
// entries against --policy before it reads anything: it has a selection
// file and policies. The same --policy directories also check the
// generated roots in the verification gate (G5), where the rules of other
// packages than inventory apply; this is the first stage of the same
// policies.
func (o Options) judgesSelection() bool {
	return !o.discovers() && o.Selection != "" && len(o.Policies) > 0
}

// gated reports whether findings or unjudged entries can stop the import:
// --policy-fail-on is failure or warning, or --policy-fail-on-unjudged is set.
func (o Options) gated() bool {
	return o.failsOnFindings() || o.PolicyFailOnUnjudged
}

func (o Options) failsOnFindings() bool {
	return o.PolicyFailOn == report.PolicyFailOnFailure || o.PolicyFailOn == report.PolicyFailOnWarning
}

// gateFlag is the flag that gates the import, as messages name it.
func (o Options) gateFlag() string {
	if o.failsOnFindings() {
		return "--policy-fail-on=" + o.PolicyFailOn
	}
	return "--policy-fail-on-unjudged"
}

// verifyImportPolicies checks, before anything is listed, that the --policy
// directories can judge the selection file's entries: conftest runs and the
// policies compile (see verifyPolicies). It says whether they have a rule in
// package inventory. Without one, the policies are written for the
// generated roots alone, which --policy has always been for on an import,
// so an import without --policy-fail-on goes on and checks only those (and
// logs it); with --policy-fail-on it is an error, as it is for discover,
// since a gate that judges nothing would pass everything.
func verifyImportPolicies(ctx context.Context, options Options) (judge bool, err error) {
	err = verifyPolicies(ctx, options.Policies)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, policycheck.ErrNoRule) && !options.gated() {
		logging.Info("--policy: no rule in package inventory, so the selection file's entries aren't judged before the import; the policies check the generated roots (G5)")
		return false, nil
	}
	return false, err
}

// judgeBeforeImport is the first stage of the policy checks on an import:
// before the run reads anything from the cloud, it judges the entries of
// the selection file that include a resource with the --policy directories
// (see policycheck.Evaluate: always afresh, never from the findings the file
// stores, which anyone who edits the file can change), puts what they found
// into the report, and, with --policy-fail-on, stops the
// run with exit code 6 when a selected resource has a finding at or above
// the level: nothing is listed, read or generated. Findings never change
// what is imported by themselves, and a resource the policies say nothing
// about, such as one whose tags weren't read, never stops it. The selection
// file is only read: the judgement goes into the report. A gated import
// judges again once it has listed (see judgeDecided).
func (r *Run) judgeBeforeImport(ctx context.Context, options Options, foldCase []string) error {
	f, err := selection.Load(options.Selection)
	if err != nil {
		return fmt.Errorf("--selection: %w", err)
	}
	// A gated import judges again what it takes in, so what the ignore list
	// keeps out doesn't stop it here; what a root has stays in, and is
	// judged then.
	if options.gated() {
		r.dropIgnored(f, foldCase)
	}
	return r.judge(ctx, options, f, false)
}

// judgeDecided is the second stage of a gated import: once everything is
// listed and before any root is generated, it judges what the selection
// keeps of the listing, which takes in what the file's include rules, its
// defaults and --with-dependencies add to its entries, with the tags the
// resources have now. Its judgement replaces that of the entries in the
// report. The resources that come with a selected one, such as a bucket's
// versioning, are not judged: they follow it, as they have no entry.
func (r *Run) judgeDecided(ctx context.Context, options Options, scopes []*listedScope) error {
	f := &selection.File{Version: selection.Version}
	// A global resource can be listed by more than one call.
	seen := map[[3]string]bool{}
	for _, s := range scopes {
		for _, c := range s.calls {
			if c == nil {
				continue
			}
			for _, e := range c.decided {
				if key := [3]string{e.Scope, e.Type, e.ID}; !seen[key] {
					seen[key] = true
					f.Resources = append(f.Resources, e)
				}
			}
		}
	}
	return r.judge(ctx, options, f, true)
}

// judge judges the entries of f, those of the selection file or, after the
// listing, what the selection keeps of it, records the judgement in the
// report, and returns the error that stops the import where the gate says.
func (r *Run) judge(ctx context.Context, options Options, f *selection.File, afterListing bool) error {
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	summary, err := policycheck.Evaluate(ctx, policyEngine, f, options.Policies)
	if err != nil {
		what := "the selection file's entries"
		if afterListing {
			what = "the selected resources"
		}
		return fmt.Errorf("--policy: could not judge %s: %w", what, err)
	}
	failOn := options.PolicyFailOn
	if failOn == "" {
		failOn = report.PolicyFailOnNever
	}
	judged := report.NewImportPolicy(*summary, failOn, options.PolicyFailOnUnjudged)
	judged.AfterListing = afterListing
	// Whatever follows, the run has something to report.
	if !r.used {
		r.used = true
		r.options = options
	}
	r.report.Policy = judged
	logging.Info(judged.Line())
	if !judged.Stopped {
		return nil
	}
	return &ExitError{Code: report.ExitPolicy, Err: policyStop(judged, options)}
}

// decidedEntries are the resources the call c listed and selected, l, as
// selection file entries, which is what the policies read: what discover
// would write for each, included.
func decidedEntries(c *callContext, l *callListing) []selection.Resource {
	var entries []selection.Resource
	for service, resources := range l.selected {
		for _, res := range resources {
			id, importable := c.importID(res)
			if !importable {
				continue
			}
			entries = append(entries, selection.Resource{
				Type:    res.Address.Type,
				ID:      id,
				Name:    res.RawName,
				Scope:   l.listed.selectionScope(service, c.scope),
				Service: service,
				Tags:    l.listed.tagsOf(res),
				Include: true,
				Reason:  l.defaults.Reason(res),
			})
		}
	}
	return entries
}

// importGated imports the scopes of plan behind the policy gate: it lists
// every one, judges what they would import together (see judgeDecided),
// and only then generates, so that a finding in one account leaves no root
// generated in any.
func (r *Run) importGated(ctx context.Context, options Options, plan Plan, steps callSteps) error {
	each := func(do func(into *Run, scope string) error) error {
		if plan.Scopes == nil {
			return do(r, "")
		}
		return r.importEach(options, plan.Kind, plan.Scopes, do)
	}
	// By scope, each with the run it records into: a scope's own, where the
	// plan names scopes, merged into the command's once it is done.
	type pending struct {
		run    *Run
		listed *listedScope
	}
	var mu sync.Mutex
	scopes := map[string]pending{}
	err := each(func(into *Run, scope string) error {
		own := into
		if plan.Scopes != nil {
			own = into.child()
		}
		listed, err := own.listScope(ctx, options, scope, plan.Calls(scope), steps)
		if listed == nil {
			if own != into {
				into.merge(own)
			}
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		scopes[scope] = pending{own, listed}
		return nil
	})
	// What is left is not generated: its listing still goes in the report.
	abandon := func() {
		for _, scope := range slices.Sorted(maps.Keys(scopes)) {
			p := scopes[scope]
			p.listed.merge()
			if p.run != r {
				r.merge(p.run)
			}
		}
	}
	if err != nil {
		abandon()
		return err
	}
	var listed []*listedScope
	for _, scope := range slices.Sorted(maps.Keys(scopes)) {
		listed = append(listed, scopes[scope].listed)
	}
	if err := r.judgeDecided(ctx, options, listed); err != nil {
		abandon()
		return err
	}
	return each(func(into *Run, scope string) error {
		p, ok := scopes[scope]
		if !ok {
			return nil // failed to list, and recorded as such
		}
		if p.run.lock == nil {
			p.run.lock = into.lock
		}
		err := p.listed.generate(ctx)
		if p.run != into {
			into.merge(p.run)
		}
		return err
	})
}

// maxStopFindings is how many findings the error of a stopped import
// lists; the report has them all.
const maxStopFindings = 20

// policyStop is the error of an import that the policy gate stopped: what
// it found, and where the report that lists every finding is.
func policyStop(p *report.ImportPolicy, options Options) error {
	var b strings.Builder
	what, flag := "policy findings on selected resources", "--policy-fail-on="+p.FailOn
	if !p.Reaches() {
		what, flag = "selected resources the policies couldn't wholly judge", "--policy-fail-on-unjudged"
	}
	fmt.Fprintf(&b, "%s; nothing generated (%s): %s", what, flag, strings.TrimPrefix(p.Line(), "policy: "))
	for i, f := range p.Findings {
		if i == maxStopFindings {
			fmt.Fprintf(&b, "\n  and %d more", len(p.Findings)-i)
			break
		}
		fmt.Fprintf(&b, "\n  %-4s %s: [%s] %s", f.Level, f.Resource, f.Rule, f.Message)
	}
	fmt.Fprintf(&b, "\nsee %s", filepath.Join(options.Out, report.Dir, "report.md"))
	return errors.New(b.String())
}
