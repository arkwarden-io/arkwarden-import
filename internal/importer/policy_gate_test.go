// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// noRuleEngine stands for conftest with policies that have no rule in
// package inventory, such as ones written for the generated roots: it
// evaluates nothing.
type noRuleEngine struct{ runs int }

func (e *noRuleEngine) Version(context.Context) (string, error) {
	return "conftest 1.0.0, OPA 2.0.0", nil
}

func (e *noRuleEngine) Run(context.Context, policycheck.Request) ([]byte, error) {
	e.runs++
	return []byte("[]"), nil
}

// gateRun is an import of a selection file under test: its options, the
// counts of what reached for the cloud, and the run.
type gateRun struct {
	options Options
	steps   *fakeSteps
	planned int
	run     *Run
}

// newGateRun writes a selection file with entries and returns an import
// of it with --policy policies; the fake provider's calls are counted by
// the steps' events, and the plan of the scopes, which resolves
// credentials, by planned.
func newGateRun(t *testing.T, policies string, entries ...selection.Resource) *gateRun {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "selection.yaml")
	if err := (&selection.File{Version: selection.Version, Resources: entries}).Save(path); err != nil {
		t.Fatal(err)
	}
	return &gateRun{
		options: Options{Selection: path, Out: filepath.Join(dir, "out"), Policies: []string{policies}, Services: []string{"vpc"}, Parallel: 1},
		steps:   newFakeSteps(),
		run:     NewRun(),
	}
}

// do imports, as the command does: the run, then its finish.
func (g *gateRun) do(t *testing.T) error {
	t.Helper()
	t.Cleanup(g.run.unlockOut)
	cmd := fakeCommand(g.options, oneScope(fakeCalls(g.options, "one")), g.steps.steps())
	cmd.Plan = func(context.Context, Options) (Plan, error) {
		g.planned++
		return oneScope(fakeCalls(g.options, "one")), nil
	}
	return g.run.finish(g.run.Import(t.Context(), cmd))
}

func (g *gateRun) report(t *testing.T) report.Report {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(g.options.Out, report.Dir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r report.Report
	if err := json.Unmarshal(content, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

var (
	ownerless = selection.Resource{Type: "aws_vpc", ID: "scratch", Scope: "aws/1/eu-west-2", Include: true}
	owned     = selection.Resource{Type: "aws_vpc", ID: "core", Scope: "aws/1/eu-west-2", Tags: map[string]string{"owner": "platform"}, Include: true}
	// abroad has an owner, so it only breaks the warn rule of the region.
	abroad = selection.Resource{Type: "aws_vpc", ID: "abroad", Scope: "aws/1/us-east-1", Tags: map[string]string{"owner": "platform"}, Include: true}
)

// A selection whose entry breaks a deny rule stops the import before any
// provider call: the calls made by the lister, and the plan of the scopes,
// which resolves the credentials, are zero, nothing is written but the
// report, which says why, and the exit code is 6.
func TestImportStopsBeforeAnyReadWhenThePoliciesFail(t *testing.T) {
	engine := &ownerEngine{}
	g := newGateRun(t, withPolicies(t, engine), owned, ownerless)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	before, _ := os.ReadFile(g.options.Selection)

	err := g.do(t)
	if ExitCode(err) != report.ExitPolicy || err == nil || !strings.Contains(err.Error(), "policy findings on selected resources; nothing generated") {
		t.Fatalf("got %v (exit %d), want exit %d", err, ExitCode(err), report.ExitPolicy)
	}
	for _, want := range []string{"1 of 2 selected resources break policy (1 failure, 0 warning)", "deny aws/1/eu-west-2 aws_vpc scratch: [owner] scratch has no owner", "--policy-fail-on=failure", "report.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q:\n%v", want, err)
		}
	}
	if len(g.steps.events) != 0 || g.planned != 0 {
		t.Errorf("provider calls: %v, planned %d times; want none", g.steps.events, g.planned)
	}
	// Once to check the policies compile, once to judge.
	if engine.runs != 2 {
		t.Errorf("the engine ran %d times, want 2", engine.runs)
	}
	if after, _ := os.ReadFile(g.options.Selection); !bytes.Equal(before, after) {
		t.Errorf("the import changed the selection file:\n%s", after)
	}
	r := g.report(t)
	if r.ExitCode != report.ExitPolicy || r.Policy == nil || !r.Policy.Stopped || r.Policy.FailOn != "failure" || r.Policy.Failures != 1 || len(r.Policy.Findings) != 1 || r.Policy.Findings[0].Rule != "owner" {
		t.Errorf("report: exit %d, policy %+v", r.ExitCode, r.Policy)
	}
	md, err := os.ReadFile(filepath.Join(g.options.Out, report.Dir, "report.md"))
	if err != nil || !strings.Contains(string(md), "## Policy before import") || !strings.Contains(string(md), "stopped the import") {
		t.Errorf("report.md: %v\n%s", err, md)
	}
	// The report, and the run's lock: no root.
	entries, _ := os.ReadDir(g.options.Out)
	for _, e := range entries {
		if e.Name() != report.Dir && e.Name() != ".arkwarden-import" {
			t.Errorf("the output has %s besides the report", e.Name())
		}
	}
}

// An entry the ignore list leaves out isn't taken in, so what the policies
// say of it stops nothing.
func TestImportGateSkipsIgnoredEntries(t *testing.T) {
	core := owned
	core.Scope, core.Type = "aws/111111111111/eu-west-2", "aws_vpc"
	scratch := ownerless
	scratch.Scope = core.Scope
	g := newGateRun(t, withPolicies(t, &ownerEngine{}), core, scratch)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	g.options.Ignore = ignoreList(t, "aws_vpc scratch")

	if err := g.do(t); err != nil {
		t.Fatalf("got %v (exit %d), want the import to go on", err, ExitCode(err))
	}
}

// --policy-fail-on=failure takes the deny rules alone, warning the warn
// rules too; never, and the default, list the findings and import.
func TestImportGateLevels(t *testing.T) {
	for name, tc := range map[string]struct {
		failOn  string
		entries []selection.Resource
		stops   bool
	}{
		"failure, only a warning":     {report.PolicyFailOnFailure, []selection.Resource{abroad}, false},
		"warning, only a warning":     {report.PolicyFailOnWarning, []selection.Resource{abroad}, true},
		"failure, a failure":          {report.PolicyFailOnFailure, []selection.Resource{ownerless}, true},
		"never, a failure":            {report.PolicyFailOnNever, []selection.Resource{ownerless}, false},
		"default, a failure":          {"", []selection.Resource{ownerless}, false},
		"warning, nothing found":      {report.PolicyFailOnWarning, []selection.Resource{owned}, false},
		"failure, a failure left out": {report.PolicyFailOnFailure, []selection.Resource{owned, {Type: "aws_vpc", ID: "left", Scope: "aws/1/eu-west-2"}}, false},
		"warning, a warning left out": {report.PolicyFailOnWarning, []selection.Resource{owned, {Type: "aws_vpc", ID: "left", Scope: "aws/1/us-east-1", Tags: map[string]string{"owner": "x"}}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateRun(t, withPolicies(t, &ownerEngine{}), tc.entries...)
			g.options.PolicyFailOn = tc.failOn
			err := g.do(t)
			if tc.stops {
				if ExitCode(err) != report.ExitPolicy || len(g.steps.events) != 0 || g.planned != 0 {
					t.Errorf("got %v (exit %d), calls %v, planned %d: want it stopped, exit %d", err, ExitCode(err), g.steps.events, g.planned, report.ExitPolicy)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(g.steps.events, "list one") || g.planned != 1 {
				t.Errorf("the import didn't go on: %v, planned %d", g.steps.events, g.planned)
			}
			r := g.report(t)
			if r.Policy == nil || r.Policy.Stopped || r.ExitCode != 0 {
				t.Errorf("report: exit %d, policy %+v", r.ExitCode, r.Policy)
			}
		})
	}
}

// An import that goes on says what the policies found in its report, and
// the warnings do not change its exit code.
func TestImportReportsTheFindingsItWentOnWith(t *testing.T) {
	g := newGateRun(t, withPolicies(t, &ownerEngine{}), owned, abroad)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	g.steps.decided = map[string][]selection.Resource{"one": {owned, abroad}}
	if err := g.do(t); err != nil {
		t.Fatal(err)
	}
	r := g.report(t)
	if r.Policy == nil || r.Policy.Selected != 2 || r.Policy.Breaking != 1 || r.Policy.Warnings != 1 || r.Policy.Engine != "conftest 1.0.0, OPA 2.0.0" {
		t.Fatalf("policy %+v", r.Policy)
	}
	md, _ := os.ReadFile(filepath.Join(g.options.Out, report.Dir, "report.md"))
	if !strings.Contains(string(md), "No finding reached `--policy-fail-on=failure`") || !strings.Contains(string(md), "(warning) [region]: outside eu-west-2") {
		t.Errorf("report.md:\n%s", md)
	}
}

// The findings a selection file stores never decide the gate: anyone who
// edits the file can delete them and keep the digests. A file whose stored
// findings were edited out, with its policy header intact, still stops
// with exit 6, as the policies judge the entries afresh each time.
func TestImportGateIgnoresTheFindingsTheSelectionStores(t *testing.T) {
	engine := &ownerEngine{}
	policies := withPolicies(t, engine)
	g := newGateRun(t, policies, owned, ownerless)
	var out bytes.Buffer
	if err := Policy(t.Context(), PolicyOptions{Selection: g.options.Selection, Policies: []string{policies}, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	// Edit the findings out, leaving the header, whose digests still match.
	f, err := selection.Load(g.options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	if f.Policy == nil {
		t.Fatal("the policy command left no header")
	}
	for i := range f.Resources {
		f.Resources[i].Policy = nil
	}
	if err := f.Save(g.options.Selection); err != nil {
		t.Fatal(err)
	}
	if again, _ := selection.Load(g.options.Selection); again.Policy == nil || again.Policy.Digest != f.Policy.Digest {
		t.Fatal("the header didn't survive")
	}

	engine.runs = 0
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	err = g.do(t)
	if ExitCode(err) != report.ExitPolicy {
		t.Fatalf("got %v (exit %d), want exit %d", err, ExitCode(err), report.ExitPolicy)
	}
	// Once to check the policies compile, once to judge.
	if engine.runs != 2 || len(g.steps.events) != 0 || g.planned != 0 {
		t.Errorf("the engine ran %d times, calls %v, planned %d: want 2 runs and no call", engine.runs, g.steps.events, g.planned)
	}
	if r := g.report(t); r.Policy == nil || r.Policy.Failures != 1 || !r.Policy.Stopped {
		t.Errorf("policy %+v", r.Policy)
	}
}

// Policies that don't compile, or no conftest, are exit 2 before anything
// is listed, planned or written, with --policy-fail-on or without it; so
// is --check.
func TestImportGateNeedsPoliciesThatRun(t *testing.T) {
	for name, tc := range map[string]struct {
		err       error
		failOn    string
		checkOnly bool
		want      string
	}{
		"don't compile":             {err: errors.New("rego_parse_error: unexpected token"), failOn: "failure", want: "rego_parse_error"},
		"don't compile, no fail-on": {err: errors.New("rego_parse_error: unexpected token"), want: "rego_parse_error"},
		"no conftest":               {err: policycheck.ErrNoConftest, failOn: "warning", want: "conftest isn't installed"},
		"--check, don't compile":    {err: errors.New("rego_parse_error: unexpected token"), checkOnly: true, want: "rego_parse_error"},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateRun(t, withPolicies(t, &ownerEngine{err: tc.err}), ownerless)
			g.options.PolicyFailOn = tc.failOn
			cmd := fakeCommand(g.options, oneScope(fakeCalls(g.options, "one")), g.steps.steps())
			cmd.CheckOnly = tc.checkOnly
			cmd.Plan = func(context.Context, Options) (Plan, error) {
				g.planned++
				return Plan{}, nil
			}
			err := g.run.Import(t.Context(), cmd)
			if err == nil || !strings.Contains(err.Error(), tc.want) || ExitCode(err) != report.ExitCouldNotRun {
				t.Errorf("got %v (exit %d), want exit %d with %q", err, ExitCode(err), report.ExitCouldNotRun, tc.want)
			}
			if len(g.steps.events) != 0 || g.planned != 0 {
				t.Errorf("calls %v, planned %d: want none", g.steps.events, g.planned)
			}
			if _, err := os.Stat(g.options.Out); err == nil {
				t.Error("the output directory was written")
			}
		})
	}
}

// --check with working policies judges nothing and plans nothing, and a
// policy that conftest fails to run while judging is exit 2 before any
// listing, not a pass.
func TestImportGateCheckAndJudgeErrors(t *testing.T) {
	engine := &ownerEngine{}
	g := newGateRun(t, withPolicies(t, engine), ownerless)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	cmd := fakeCommand(g.options, oneScope(fakeCalls(g.options, "one")), g.steps.steps())
	cmd.CheckOnly = true
	if err := g.run.Import(t.Context(), cmd); err != nil || engine.runs != 1 {
		t.Errorf("--check: %v, the engine ran %d times: want no error, one run, no judging", err, engine.runs)
	}

	// Compiles, then fails on the entries.
	engine = &ownerEngine{failAfter: 1, err: errors.New("conftest: eval_conflict_error")}
	g = newGateRun(t, withPolicies(t, engine), ownerless)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	err := g.do(t)
	if err == nil || !strings.Contains(err.Error(), "could not judge the selection file's entries") || !strings.Contains(err.Error(), "eval_conflict_error") || ExitCode(err) != report.ExitCouldNotRun {
		t.Errorf("got %v (exit %d)", err, ExitCode(err))
	}
	if len(g.steps.events) != 0 || g.planned != 0 {
		t.Errorf("calls %v, planned %d: want none", g.steps.events, g.planned)
	}
}

// --policy on an import has always checked the generated roots: policies
// with no rule in package inventory, and no --policy-fail-on, leave the
// import as it was, without a section of the report; with --policy-fail-on
// they are an error, as for discover, since a gate that judges nothing
// passes everything.
func TestImportGateKeepsPoliciesOfTheGeneratedRoots(t *testing.T) {
	engine := &noRuleEngine{}
	g := newGateRun(t, withPolicies(t, engine), ownerless)
	if err := g.do(t); err != nil {
		t.Fatal(err)
	}
	if engine.runs != 1 || !slices.Contains(g.steps.events, "list one") {
		t.Errorf("the engine ran %d times, calls %v: want one run, the import to go on", engine.runs, g.steps.events)
	}
	if r := g.report(t); r.Policy != nil {
		t.Errorf("the report has a policy section: %+v", r.Policy)
	}

	g = newGateRun(t, withPolicies(t, &noRuleEngine{}), ownerless)
	g.options.PolicyFailOn = report.PolicyFailOnFailure
	err := g.do(t)
	if err == nil || !strings.Contains(err.Error(), "no rule in package inventory") || ExitCode(err) != report.ExitCouldNotRun || len(g.steps.events) != 0 {
		t.Errorf("got %v (exit %d), calls %v", err, ExitCode(err), g.steps.events)
	}
}

// Without --selection, or without --policy, nothing is judged before the
// import, and --policy-fail-on says what it needs.
func TestImportGateOptions(t *testing.T) {
	for name, tc := range map[string]struct {
		options Options
		want    string
	}{
		"unknown level":    {Options{PolicyFailOn: "error", Policies: []string{"p"}, Selection: "s.yaml"}, `--policy-fail-on must be failure, warning or never, not "error"`},
		"no policy":        {Options{PolicyFailOn: "failure", Selection: "s.yaml"}, "--policy-fail-on needs --policy"},
		"no selection":     {Options{PolicyFailOn: "warning", Policies: []string{"p"}, Mode: ModeAll}, "--policy-fail-on needs --selection"},
		"discover":         {Options{PolicyFailOn: "failure", Policies: []string{"p"}, Selection: "s.yaml", Mode: ModeDiscover}, "--policy-fail-on is for import"},
		"never, nothing":   {Options{PolicyFailOn: "never"}, ""},
		"default":          {Options{}, ""},
		"failure, all set": {Options{PolicyFailOn: "failure", Policies: []string{"p"}, Selection: "s.yaml"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkPolicyFailOn(tc.options)
			if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
	if (Options{Selection: "s.yaml"}).judgesSelection() || (Options{Policies: []string{"p"}}).judgesSelection() || (Options{Selection: "s.yaml", Policies: []string{"p"}, Mode: ModeDiscover}).judgesSelection() {
		t.Error("an import judges the selection without a selection file or policies, or discover does")
	}
}

// An import with --all has no selection file to judge: --policy checks the
// generated roots, as it did.
func TestImportAllJudgesNoSelection(t *testing.T) {
	engine := &ownerEngine{}
	g := newGateRun(t, withPolicies(t, engine), ownerless)
	g.options.Selection, g.options.Mode = "", ModeAll
	if err := g.do(t); err != nil {
		t.Fatal(err)
	}
	if engine.runs != 0 || g.report(t).Policy != nil {
		t.Errorf("the engine ran %d times, policy %+v", engine.runs, g.report(t).Policy)
	}
}

// A gated import judges again once it has listed, what the selection takes
// in of the listing: what an include rule, defaults.include or
// --with-dependencies adds to the file's entries is judged too. A finding
// in one account leaves no root generated in any, and the report says what
// was judged and listed.
func TestImportGateJudgesWhatTheListingAdds(t *testing.T) {
	added := selection.Resource{Type: "aws_vpc", ID: "added", Scope: "aws/222/eu-west-2", Include: true}
	fine := selection.Resource{Type: "aws_vpc", ID: "fine", Scope: "aws/111/eu-west-2", Tags: map[string]string{"owner": "platform"}, Include: true}
	for name, tc := range map[string]struct {
		decided  selection.Resource
		parallel int
		stops    bool
	}{
		"a finding":              {added, 1, true},
		"a finding, in parallel": {added, 3, true},
		"none":                   {selection.Resource{Type: "aws_vpc", ID: "ok", Scope: "aws/222/eu-west-2", Tags: fine.Tags, Include: true}, 1, false},
		"none, in parallel":      {selection.Resource{Type: "aws_vpc", ID: "ok", Scope: "aws/222/eu-west-2", Tags: fine.Tags, Include: true}, 3, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateRun(t, withPolicies(t, &ownerEngine{}))
			match := &selection.Match{Type: selection.Patterns{"aws_vpc"}}
			f := selection.File{Version: selection.Version, Rules: []selection.Rule{{Include: match}}, Defaults: selection.Defaults{Include: true}}
			if err := f.Save(g.options.Selection); err != nil {
				t.Fatal(err)
			}
			g.options.PolicyFailOn = report.PolicyFailOnFailure
			g.options.Parallel = tc.parallel
			g.steps.decided = map[string][]selection.Resource{"a": {fine}, "b": {tc.decided}, "c": {fine}}
			t.Cleanup(g.run.unlockOut)
			plan := Plan{Kind: "account", Scopes: []string{"a", "b", "c"}, Calls: func(scope string) []Call { return fakeCalls(g.options, scope) }}
			err := g.run.finish(g.run.Import(t.Context(), fakeCommand(g.options, plan, g.steps.steps())))

			var listed, generated int
			for _, event := range g.steps.events {
				switch {
				case strings.HasPrefix(event, "list "):
					if generated > 0 {
						t.Errorf("listed after generating: %v", g.steps.events)
					}
					listed++
				case strings.HasPrefix(event, "generate "):
					generated++
				}
			}
			r := g.report(t)
			if r.Policy == nil || !r.Policy.AfterListing || r.Policy.Stopped != tc.stops {
				t.Fatalf("got %v, policy %+v", err, r.Policy)
			}
			// The two "fine" entries are one resource, judged once.
			if r.Policy.Selected != 2 || len(r.Scopes) != 3 || listed != 3 {
				t.Errorf("selected %d, scopes %+v, listed %d", r.Policy.Selected, r.Scopes, listed)
			}
			if !tc.stops {
				if err != nil || generated != 3 || len(r.Directories) != 3 {
					t.Errorf("got %v, generated %d, directories %+v", err, generated, r.Directories)
				}
				return
			}
			if ExitCode(err) != report.ExitPolicy || r.ExitCode != report.ExitPolicy || !strings.Contains(err.Error(), "[owner] added has no owner") {
				t.Errorf("got %v (exit %d), report exit %d", err, ExitCode(err), r.ExitCode)
			}
			if generated != 0 || len(r.Directories) != 0 {
				t.Errorf("generated %d, directories %+v: want none", generated, r.Directories)
			}
			md, err := os.ReadFile(filepath.Join(g.options.Out, report.Dir, "report.md"))
			if err != nil || !strings.Contains(string(md), "before any root was generated") || !strings.Contains(string(md), "so nothing was generated") {
				t.Errorf("report.md: %v\n%s", err, md)
			}
		})
	}
}

// What the gate judges after the listing are the selected resources as
// discover would write them, with the tags the listing read.
func TestDecidedEntries(t *testing.T) {
	bucket := harvest.Record("b1", "logs", "aws_s3_bucket", "aws", map[string]string{"tags.owner": "platform"})
	listed := listing{resources: map[string][]harvest.Resource{"s3": {bucket}, "iam": {harvest.Record("r1", "r", "aws_iam_role", "aws", nil)}}}
	c := &callContext{scope: "aws/1/eu-west-2", importID: func(r harvest.Resource) (string, bool) { return r.Observed.ID, r.Address.Type == "aws_s3_bucket" }}
	got := decidedEntries(c, &callListing{listed: listed, defaults: sourcesOf(t, listed, nil), selected: listed.resources})
	want := []selection.Resource{{Type: "aws_s3_bucket", ID: "b1", Name: "logs", Scope: "aws/1/eu-west-2", Service: "s3", Tags: listed.tagsOf(bucket), Include: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// --policy-fail-on-unjudged, off by default, stops the import when a
// selected entry's tags weren't read, which the rules on tags skip.
func TestImportPolicyFailOnUnjudged(t *testing.T) {
	// An entry the query service listed: see selection.Resource.TagsUnread.
	unread := selection.Resource{Type: "aws_vpc", ID: "queried", Scope: "aws/1/eu-west-2", Service: harvest.QueryService, Include: true}
	if !unread.TagsUnread() {
		t.Fatal("the entry has its tags read")
	}
	for name, tc := range map[string]struct {
		set   bool
		entry selection.Resource
		stops bool
	}{
		"off, unread": {false, unread, false},
		"set, unread": {true, unread, true},
		"set, read":   {true, owned, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGateRun(t, withPolicies(t, &ownerEngine{}), tc.entry)
			g.options.PolicyFailOnUnjudged = tc.set
			err := g.do(t)
			r := g.report(t)
			if r.Policy == nil || r.Policy.Stopped != tc.stops || (ExitCode(err) == report.ExitPolicy) != tc.stops {
				t.Fatalf("got %v, policy %+v, want stopped %v", err, r.Policy, tc.stops)
			}
			if tc.stops && (r.Policy.Unjudged != 1 || !strings.Contains(err.Error(), "nothing generated (--policy-fail-on-unjudged)") || len(g.steps.events) != 0) {
				t.Errorf("got %v, policy %+v, calls %v", err, r.Policy, g.steps.events)
			}
		})
	}
}
