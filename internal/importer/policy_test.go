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
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// ownerEngine stands for conftest with a policy that requires the tag
// owner of each entry that includes a resource, and warns of an entry
// whose scope is outside eu-west-2. It records how often it ran.
type ownerEngine struct {
	runs int
	// failAfter, if above zero, makes every run after that many fail with
	// err: a policy that compiled, and then failed on the entries.
	failAfter int
	err       error
}

func (e *ownerEngine) Version(context.Context) (string, error) {
	return "conftest 1.0.0, OPA 2.0.0", nil
}

func (e *ownerEngine) Run(_ context.Context, req policycheck.Request) ([]byte, error) {
	e.runs++
	if e.err != nil && e.runs > e.failAfter {
		return nil, e.err
	}
	entries, err := os.ReadDir(req.Dir)
	if err != nil {
		return nil, err
	}
	type entry struct {
		Msg      string         `json:"msg"`
		Metadata map[string]any `json:"metadata,omitempty"`
	}
	type result struct {
		Filename  string  `json:"filename"`
		Successes int     `json:"successes"`
		Warnings  []entry `json:"warnings,omitempty"`
		Failures  []entry `json:"failures,omitempty"`
	}
	var results []result
	for _, e := range entries {
		content, err := os.ReadFile(filepath.Join(req.Dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var in policycheck.Input
		if err := json.Unmarshal(content, &in); err != nil {
			return nil, err
		}
		res := result{Filename: e.Name(), Successes: 1}
		if in.Resource.Include && in.Resource.Tags["owner"] == "" {
			res.Failures = append(res.Failures, entry{Msg: in.Resource.ID + " has no owner", Metadata: map[string]any{"rule": "owner"}})
		}
		if in.Resource.Scope != "" && !strings.HasSuffix(in.Resource.Scope, "/eu-west-2") {
			res.Warnings = append(res.Warnings, entry{Msg: "outside eu-west-2", Metadata: map[string]any{"rule": "region"}})
		}
		results = append(results, res)
	}
	return json.Marshal(results)
}

// withPolicies puts a conftest on PATH that isn't run, as --policy asks for
// one, and engine in its place, and returns a policy directory.
func withPolicies(t *testing.T, engine policycheck.Engine) string {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{gate.ConftestBinary, gate.ConftestBinary + ".exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	previous := policyEngine
	policyEngine = engine
	t.Cleanup(func() { policyEngine = previous })
	dir := filepath.Join(t.TempDir(), "policy")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "owner.rego"), []byte("package inventory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// discover --policy judges the entries it wrote, puts the findings on them
// and the digest in the header, prints the same data with --format json,
// and decides nothing: include stays as the default rules made it.
func TestDiscoverJudgesTheSelectionItWrote(t *testing.T) {
	engine := &ownerEngine{}
	policies := withPolicies(t, engine)
	dir := t.TempDir()
	var stdout bytes.Buffer
	options := Options{
		Mode:         ModeDiscover,
		Out:          filepath.Join(dir, "out"),
		Selection:    filepath.Join(dir, "selection.yaml"),
		Services:     []string{"good"},
		ListParallel: 1,
		Policies:     []string{policies},
		Format:       FormatJSON,
		Stdout:       &stdout,
	}
	run := NewRun()
	cmd := Command{
		Options:  options,
		Provider: &knownProvider{services: options.Services},
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
		},
	}
	if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
		t.Fatal(err)
	}
	// Once to check the policies compile, once to judge.
	if engine.runs != 2 {
		t.Errorf("the engine ran %d times, want 2", engine.runs)
	}
	f, err := selection.Load(options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Resources) != 1 || !f.Resources[0].Include {
		t.Fatalf("resources %+v: the policies changed what is included", f.Resources)
	}
	if got := f.Resources[0].Policy; len(got) != 1 || got[0] != (selection.PolicyFinding{Rule: "owner", Level: "deny", Message: "id-1 has no owner", Stage: "inventory"}) {
		t.Errorf("findings %+v", got)
	}
	if f.Policy == nil || f.Policy.Engine != "conftest 1.0.0, OPA 2.0.0" || !strings.HasPrefix(f.Policy.Digest, "sha256:") || !strings.HasPrefix(f.Policy.Inputs, "sha256:") {
		t.Errorf("header %+v", f.Policy)
	}
	var summary report.Discovery
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("%v\n%s", err, &stdout)
	}
	p := summary.Policy
	if p == nil || p.Selected != 1 || p.Breaking != 1 || p.Failures != 1 || p.Warnings != 0 || p.Digest != f.Policy.Digest || len(p.Findings) != 1 || p.Findings[0].Rule != "owner" {
		t.Errorf("summary policy %+v", p)
	}
}

// Without --policy the selection file has no policy, and the summary
// none either.
func TestDiscoverWithoutPoliciesJudgesNothing(t *testing.T) {
	engine := &ownerEngine{}
	withPolicies(t, engine)
	dir := t.TempDir()
	var stdout bytes.Buffer
	options := Options{Mode: ModeDiscover, Out: filepath.Join(dir, "out"), Selection: filepath.Join(dir, "selection.yaml"), Services: []string{"good"}, ListParallel: 1, Format: FormatJSON, Stdout: &stdout}
	run := NewRun()
	cmd := Command{
		Options:  options,
		Provider: &knownProvider{services: options.Services},
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
		},
	}
	if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
		t.Fatal(err)
	}
	f, err := selection.Load(options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	if engine.runs != 0 || f.Policy != nil || f.Resources[0].Policy != nil || strings.Contains(stdout.String(), `"policy"`) {
		t.Errorf("runs %d, header %+v, entry %+v, summary %s", engine.runs, f.Policy, f.Resources[0], &stdout)
	}
}

// --check with --policy runs the policies once, on no resource, and
// lists nothing; policies that can't run fail it with the engine's error,
// before any listing.
func TestDiscoverCheckVerifiesThePolicies(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		wantErr string
	}{
		"policies that compile":      {},
		"policies that don't":        {err: errors.New("conftest: rego_parse_error: unexpected token"), wantErr: "rego_parse_error"},
		"conftest that can't be run": {err: policycheck.ErrNoConftest, wantErr: "conftest isn't installed"},
	} {
		t.Run(name, func(t *testing.T) {
			engine := &ownerEngine{err: tc.err}
			policies := withPolicies(t, engine)
			dir := t.TempDir()
			options := Options{Mode: ModeDiscover, Out: filepath.Join(dir, "out"), Selection: filepath.Join(dir, "selection.yaml"), Services: []string{"good"}, Policies: []string{policies}}
			planned := false
			cmd := Command{
				Options:   options,
				Provider:  &knownProvider{services: options.Services},
				CheckOnly: true,
				Plan: func(context.Context, Options) (Plan, error) {
					planned = true
					return Plan{}, nil
				},
			}
			err := NewRun().Import(t.Context(), cmd)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || ExitCode(err) != report.ExitCouldNotRun {
					t.Errorf("got %v (exit %d), want an error with %q, exit %d", err, ExitCode(err), tc.wantErr, report.ExitCouldNotRun)
				}
			} else if err != nil {
				t.Errorf("got %v", err)
			}
			if planned || engine.runs != 1 {
				t.Errorf("planned %v, engine ran %d times: want no listing, one run", planned, engine.runs)
			}
			if _, err := os.Stat(options.Selection); err == nil {
				t.Error("--check wrote a selection file")
			}
		})
	}
}

// The policy command judges a file again, offline: findings replace the
// old ones, include and the notes stay, and the summary is printed as text
// or JSON.
func TestPolicyCommandJudgesAgain(t *testing.T) {
	engine := &ownerEngine{}
	policies := withPolicies(t, engine)
	path := filepath.Join(t.TempDir(), "selection.yaml")
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_s3_bucket", ID: "logs", Scope: "aws/1/eu-west-2", Tags: map[string]string{"owner": "platform"}, Include: true, Policy: []selection.PolicyFinding{{Rule: "old", Level: "deny", Message: "stale", Stage: "inventory"}}},
		{Type: "aws_s3_bucket", ID: "scratch", Scope: "aws/1/us-east-1", Include: true, Note: "kept"},
		{Type: "aws_s3_bucket", ID: "left-out", Scope: "aws/1/eu-west-2", Include: false, Reason: "managed by Terraform"},
	}}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Policy(t.Context(), PolicyOptions{Selection: path, Policies: []string{policies}, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	want := "policy: 1 of 2 selected resources break policy (1 failure, 0 warning)\n" +
		"  deny aws/1/us-east-1 aws_s3_bucket scratch: [owner] scratch has no owner\n" +
		"  warn aws/1/us-east-1 aws_s3_bucket scratch: [region] outside eu-west-2\n"
	if out.String() != want {
		t.Errorf("output\n%s\nwant\n%s", out.String(), want)
	}
	got, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]selection.Resource{}
	for _, r := range got.Resources {
		byID[r.ID] = r
	}
	if byID["logs"].Policy != nil || len(byID["scratch"].Policy) != 2 || byID["left-out"].Policy != nil {
		t.Errorf("findings %+v", got.Resources)
	}
	if !byID["scratch"].Include || byID["scratch"].Note != "kept" || byID["left-out"].Include || byID["left-out"].Reason != "managed by Terraform" {
		t.Errorf("the policies changed the entries: %+v", got.Resources)
	}
	if got.Policy == nil || got.Policy.Engine != "conftest 1.0.0, OPA 2.0.0" {
		t.Errorf("header %+v", got.Policy)
	}

	out.Reset()
	if err := Policy(t.Context(), PolicyOptions{Selection: path, Policies: []string{policies}, Format: FormatJSON, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	var summary report.DiscoveryPolicy
	if err := json.Unmarshal(out.Bytes(), &summary); err != nil || summary.Selected != 2 || summary.Breaking != 1 || len(summary.Findings) != 2 {
		t.Errorf("json %s: %+v, %v", &out, summary, err)
	}
	// A new digest follows an edited policy.
	before := got.Policy.Digest
	if err := os.WriteFile(filepath.Join(policies, "owner.rego"), []byte("package inventory\n\n# edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Policy(t.Context(), PolicyOptions{Selection: path, Policies: []string{policies}, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if after, _ := selection.Load(path); after.Policy.Digest == before {
		t.Error("an edited policy gives the same digest")
	}
}

// What the policy command can't do, it says: no policies, a file that
// doesn't load, policies that don't run. None of it touches the file.
func TestPolicyCommandErrors(t *testing.T) {
	engine := &ownerEngine{}
	policies := withPolicies(t, engine)
	dir := t.TempDir()
	path := filepath.Join(dir, "selection.yaml")
	if err := (&selection.File{Version: selection.Version, Resources: []selection.Resource{{Type: "aws_vpc", ID: "v", Include: true}}}).Save(path); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	for name, tc := range map[string]struct {
		options PolicyOptions
		engine  error
		want    string
	}{
		"no policy":         {options: PolicyOptions{Selection: path}, want: "--policy is required"},
		"missing directory": {options: PolicyOptions{Selection: path, Policies: []string{filepath.Join(dir, "nowhere")}}, want: "--policy:"},
		"no file":           {options: PolicyOptions{Selection: filepath.Join(dir, "none.yaml"), Policies: []string{policies}}, want: "none.yaml"},
		"bad format":        {options: PolicyOptions{Selection: path, Policies: []string{policies}, Format: "yaml"}, want: "--format must be"},
		"policy that fails": {options: PolicyOptions{Selection: path, Policies: []string{policies}}, engine: errors.New("rego_type_error: undefined function"), want: "rego_type_error"},
	} {
		t.Run(name, func(t *testing.T) {
			engine.err = tc.engine
			err := Policy(t.Context(), tc.options)
			if err == nil || !strings.Contains(err.Error(), tc.want) || ExitCode(err) != report.ExitCouldNotRun {
				t.Errorf("got %v (exit %d), want an error with %q, exit %d", err, ExitCode(err), tc.want, report.ExitCouldNotRun)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Errorf("the file changed:\n%s", after)
			}
		})
	}
}

// The findings are advice: conftest failing on the entries after the
// listing is written (the policies compiled, as the first run showed) is
// a warning and "could not judge" in the summary, and discover still
// succeeds with the file as listed.
func TestDiscoverSucceedsWhenTheEngineFailsAfterTheListing(t *testing.T) {
	engine := &ownerEngine{err: errors.New("conftest: signal: killed"), failAfter: 1}
	policies := withPolicies(t, engine)
	dir := t.TempDir()
	var stdout bytes.Buffer
	options := Options{
		Mode:         ModeDiscover,
		Out:          filepath.Join(dir, "out"),
		Selection:    filepath.Join(dir, "selection.yaml"),
		Services:     []string{"good"},
		ListParallel: 1,
		Policies:     []string{policies},
		Format:       FormatJSON,
		Stdout:       &stdout,
	}
	run := NewRun()
	cmd := Command{
		Options:  options,
		Provider: &knownProvider{services: options.Services},
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
		},
	}
	err := run.finish(run.Import(t.Context(), cmd))
	if err != nil || ExitCode(err) != 0 {
		t.Fatalf("got %v (exit %d), want success", err, ExitCode(err))
	}
	if engine.runs != 2 {
		t.Errorf("the engine ran %d times, want 2", engine.runs)
	}
	f, loadErr := selection.Load(options.Selection)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if len(f.Resources) != 1 || !f.Resources[0].Include || f.Resources[0].Policy != nil || f.Policy != nil {
		t.Errorf("the listing wasn't kept as it was: %+v, header %+v", f.Resources, f.Policy)
	}
	var summary report.Discovery
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("%v\n%s", err, &stdout)
	}
	p := summary.Policy
	if p == nil || !strings.Contains(p.Error, "signal: killed") || len(p.Findings) != 0 || !strings.Contains(p.Line(), "could not judge") {
		t.Errorf("summary policy %+v", p)
	}
}

// --policy-exclude=failure leaves out what breaks a deny rule, and nothing
// else: a warning stays in. A later discover keeps the exclusion, as it
// keeps a person's, and the summary counts it as the selection's doing.
func TestDiscoverPolicyExclude(t *testing.T) {
	policies := withPolicies(t, &ownerEngine{})
	dir := t.TempDir()
	var stdout bytes.Buffer
	options := Options{
		Mode:          ModeDiscover,
		Out:           filepath.Join(dir, "out"),
		Selection:     filepath.Join(dir, "selection.yaml"),
		Services:      []string{"good"},
		ListParallel:  1,
		Policies:      []string{policies},
		PolicyExclude: report.PolicyFailOnFailure,
		Format:        FormatJSON,
		Stdout:        &stdout,
	}
	discover := func() report.Discovery {
		t.Helper()
		stdout.Reset()
		run := NewRun()
		cmd := Command{
			Options:  options,
			Provider: &knownProvider{services: options.Services},
			Plan: func(context.Context, Options) (Plan, error) {
				return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
			},
		}
		if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
			t.Fatal(err)
		}
		var summary report.Discovery
		if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
			t.Fatalf("%v\n%s", err, &stdout)
		}
		return summary
	}
	check := func(f *selection.File) {
		t.Helper()
		if len(f.Resources) != 1 || f.Resources[0].Include || f.Resources[0].Reason != "policy: owner" {
			t.Fatalf("resources %+v", f.Resources)
		}
		inputs, err := policycheck.InputsDigest(f)
		if err != nil || f.Policy == nil || f.Policy.Inputs != inputs {
			t.Errorf("the header's inputs are not the file's: %+v, %v", f.Policy, err)
		}
	}

	first := discover()
	f, err := selection.Load(options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	check(f)
	if p := first.Policy; p == nil || p.Excluded != 1 || p.Failures != 1 || len(p.Findings) != 1 {
		t.Errorf("summary policy %+v", p)
	}
	if first.Included != 0 || first.Excluded != 1 || first.Cloud != 0 {
		t.Errorf("summary %+v", first.DiscoveryCount)
	}

	options.PolicyExclude = ""
	if second := discover(); second.Policy == nil || second.Policy.Selected != 0 {
		t.Errorf("summary policy %+v", second.Policy)
	}
	f, err = selection.Load(options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Resources) != 1 || f.Resources[0].Include || f.Resources[0].Reason != "policy: owner" {
		t.Errorf("the next discover didn't keep the exclusion: %+v", f.Resources)
	}
}

// A policy run that fails is advice lost, unless --policy-exclude asked for
// entries to be left out: then the file would include them, so it is an error.
func TestDiscoverPolicyExcludeFailsWhenItCannotJudge(t *testing.T) {
	policies := withPolicies(t, &ownerEngine{failAfter: 1, err: errors.New("conftest: eval_conflict_error")})
	dir := t.TempDir()
	options := Options{
		Mode: ModeDiscover, Out: filepath.Join(dir, "out"), Selection: filepath.Join(dir, "selection.yaml"),
		Services: []string{"good"}, ListParallel: 1, Policies: []string{policies}, PolicyExclude: report.PolicyFailOnFailure,
	}
	run := NewRun()
	err := run.finish(run.Import(t.Context(), Command{
		Options:  options,
		Provider: &knownProvider{services: options.Services},
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
		},
	}))
	if err == nil || !strings.Contains(err.Error(), "none was left out") || ExitCode(err) != report.ExitCouldNotRun {
		t.Errorf("got %v (exit %d)", err, ExitCode(err))
	}
}

// The policy command leaves out too, when told to; a value other than
// failure, or no policies, is an error.
func TestPolicyCommandExclude(t *testing.T) {
	policies := withPolicies(t, &ownerEngine{})
	path := filepath.Join(t.TempDir(), "selection.yaml")
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_s3_bucket", ID: "abroad", Scope: "aws/1/us-east-1", Tags: map[string]string{"owner": "platform"}, Include: true},
		{Type: "aws_s3_bucket", ID: "scratch", Scope: "aws/1/eu-west-2", Include: true},
	}}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := Policy(t.Context(), PolicyOptions{Selection: path, Policies: []string{policies}, Exclude: "warning"}); err == nil || !strings.Contains(err.Error(), "--policy-exclude must be failure") {
		t.Errorf("got %v", err)
	}
	var out bytes.Buffer
	if err := Policy(t.Context(), PolicyOptions{Selection: path, Policies: []string{policies}, Exclude: report.PolicyFailOnFailure, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--policy-exclude left out 1") {
		t.Errorf("output %s", &out)
	}
	got, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got.Resources {
		if r.Include != (r.ID == "abroad") || (r.ID == "scratch" && r.Reason != "policy: owner") {
			t.Errorf("%+v", r)
		}
	}
	for _, options := range []Options{{PolicyExclude: "failure"}, {PolicyExclude: "never", Policies: []string{policies}}} {
		if err := checkPolicyExclude(options.PolicyExclude, options.Policies); err == nil {
			t.Errorf("%+v passed", options)
		}
	}
}
