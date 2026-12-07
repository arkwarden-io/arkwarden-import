// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arkwarden-io/arkwarden-import/internal/driftpolicy"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// passedChecks are the checks of a root that passed all of them.
func passedChecks() []report.Check {
	var checks []report.Check
	for _, name := range []string{gate.CheckFormat, gate.CheckValidate, gate.CheckPlan, gate.CheckStandards, gate.CheckScanners, gate.CheckSecrets, gate.CheckDeterminism, gate.CheckMoves} {
		checks = append(checks, report.Check{Name: name, Passed: true})
	}
	return checks
}

// fakeVerify prints what verify prints with --format json: f.verified, or
// a root that passed every check, with the exit code verify has for it.
func (f *fakeRunner) fakeVerify() ([]byte, []byte, int, error) {
	if f.verifyExit != 0 {
		return nil, []byte(f.verifyStderr), f.verifyExit, nil
	}
	roots := f.verified
	if roots == nil {
		roots = []verifiedRoot{{Path: "aws/1/eu-west-2", Checks: passedChecks()}}
	}
	code := report.ExitOK
	for _, r := range roots {
		if r.Error != "" {
			code = report.ExitCouldNotRun
		}
		for _, c := range r.Checks {
			if !c.Passed && code == report.ExitOK {
				code = report.ExitIncomplete
			}
		}
	}
	content, err := json.Marshal(roots)
	return content, nil, code, err
}

// structuredVerify returns a result's structured content as a
// VerifyResult.
func structuredVerify(t *testing.T, res *mcp.CallToolResult) VerifyResult {
	t.Helper()
	content, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var r VerifyResult
	if err := json.Unmarshal(content, &r); err != nil {
		t.Fatalf("%s: %v", content, err)
	}
	return r
}

// withFailedPlan returns checks with the plan check failed.
func withFailedPlan(checks []report.Check, details ...string) []report.Check {
	checks = slices.Clone(checks)
	i := slices.IndexFunc(checks, func(c report.Check) bool { return c.Name == gate.CheckPlan })
	checks[i] = report.Check{Name: gate.CheckPlan, Details: details}
	return checks
}

// Verify asks the user first, as it runs Terraform on the roots, which
// runs their providers with the server's credentials, and returns that
// the plan is clean.
func TestVerify(t *testing.T) {
	runner := &fakeRunner{}
	dir := t.TempDir()
	var asked []string
	session := connect(t, runner, dir, accepting(&asked))
	out := generatedOut(t, dir)

	res, text := call(t, session, "verify", map[string]any{"out": out, "roots": []string{"aws/*"}, "parallel": 2, "environments": []string{"prod", "dev"}})

	if res.IsError || !strings.Contains(text, "Verified 1 roots: 1 passed") || !strings.Contains(text, "The plan of every root is clean") {
		t.Errorf("result: %s", text)
	}
	if len(asked) != 1 {
		t.Fatalf("asked the user %q, want one confirmation", asked)
	}
	for _, want := range []string{fmt.Sprintf("roots in %q that match \"aws/*\" as the environments \"prod\", \"dev\"", out), "a plan that shows nothing but the imports", "Terraform's init and plan", "credentials this server has", "only for roots you trust", "never of this server's environment", "never applies"} {
		if !strings.Contains(asked[0], want) {
			t.Errorf("confirmation %q misses %q", asked[0], want)
		}
	}
	want := []string{"verify", "--format=json", "--untrusted-roots", "--root=aws/*", "--parallel=2", "--environment=prod,dev", "--", out}
	if len(runner.runs) != 1 || !slices.Equal(runner.runs[0], want) {
		t.Errorf("runs: %v, want %v", runner.runs, want)
	}
	// verify checks the roots are those the user confirmed.
	if digest, err := driftpolicy.ReadRoots(out, nil); err != nil || !slices.Equal(runner.rootsDigests, []string{digest}) {
		t.Errorf("--roots-digest %v, want %s (%v)", runner.rootsDigests, digest, err)
	}
	r := structuredVerify(t, res)
	if !r.Clean || r.ExitCode != 0 || r.Totals != (VerifyTotals{Roots: 1, Passed: 1}) || len(r.Roots) != 1 || !r.Roots[0].PlanClean || len(r.Roots[0].Checks) != 8 {
		t.Errorf("structured result: %+v", r)
	}
	if r.Report != filepath.Join(out, report.Dir, report.VerifyJSONFile) {
		t.Errorf("report: %s", r.Report)
	}
}

// A plan with changes besides the imports is not clean: the result lists
// which checks failed and the first changes with what the plan does to
// each, for the edit to be undone, and the roots that didn't pass come
// first.
func TestVerifyReportsAPlanThatIsNotClean(t *testing.T) {
	runner := &fakeRunner{verified: []verifiedRoot{
		{Path: "aws/1/eu-west-2", Checks: passedChecks()},
		{
			Path:   "aws/1/global",
			Checks: withFailedPlan(passedChecks(), "aws_iam_role.a: update (tags)", "aws_sqs_queue.jobs: delete, create", "the plan imports 1 resources, the configuration has 3 import blocks"),
			Changes: []report.VerifyChange{
				{Address: "aws_iam_role.a", Actions: []string{"update"}, Attributes: []string{"tags"}},
				{Address: "aws_sqs_queue.jobs", Actions: []string{"delete", "create"}},
			},
		},
		{Path: "aws/2/global", Error: "terraform init: registry unreachable"},
	}}
	dir := t.TempDir()
	session := connect(t, runner, dir, accepting(new([]string)))

	res, text := call(t, session, "verify", map[string]any{"out": generatedOut(t, dir)})

	if res.IsError {
		t.Fatalf("an edit that doesn't verify is a result, not an error: %s", text)
	}
	for _, want := range []string{"1 passed, 1 failed a check, 1 couldn't be checked", "Not clean: undo the edit", "never apply", "aws/1/global failed G3 plan: the plan would change 2 resources", "aws/2/global couldn't be checked: terraform init: registry unreachable"} {
		if !strings.Contains(text, want) {
			t.Errorf("text %q misses %q", text, want)
		}
	}
	r := structuredVerify(t, res)
	if r.Clean || r.ExitCode != report.ExitCouldNotRun || r.Totals != (VerifyTotals{Roots: 3, Passed: 1, Failed: 1, NotChecked: 1}) {
		t.Fatalf("structured result: %+v", r)
	}
	var order []string
	for _, root := range r.Roots {
		order = append(order, root.Path)
	}
	if want := []string{"aws/1/global", "aws/2/global", "aws/1/eu-west-2"}; !slices.Equal(order, want) {
		t.Errorf("roots %v, want those that didn't pass first: %v", order, want)
	}
	failed := r.Roots[0]
	if failed.Passed || failed.PlanClean {
		t.Errorf("the failed root: %+v", failed)
	}
	if want := []report.VerifyChange{{Address: "aws_iam_role.a", Actions: []string{"update"}, Attributes: []string{"tags"}}, {Address: "aws_sqs_queue.jobs", Actions: []string{"delete", "create"}}}; !reflect.DeepEqual(failed.Changes, want) {
		t.Errorf("changes %+v, want %+v", failed.Changes, want)
	}
	// The plan check's details say each change in words: the result lists
	// the change, so only what it doesn't say is left.
	for _, c := range failed.Checks {
		switch {
		case c.Name == gate.CheckPlan && !slices.Equal(c.Details, []string{"the plan imports 1 resources, the configuration has 3 import blocks"}):
			t.Errorf("the plan check's details: %q", c.Details)
		case c.Name != gate.CheckPlan && (!c.Passed || len(c.Details) != 0):
			t.Errorf("check %+v", c)
		}
	}
}

// A check that was skipped checked nothing: a plan that didn't run does
// not prove the edit.
func TestVerifyIsNotCleanWhenThePlanDidNotRun(t *testing.T) {
	checks := passedChecks()
	i := slices.IndexFunc(checks, func(c report.Check) bool { return c.Name == gate.CheckPlan })
	checks[i] = report.Check{Name: gate.CheckPlan, Passed: true, Skipped: true, Reason: gate.ReasonNotRun, Details: []string{"not planned"}}
	runner := &fakeRunner{verified: []verifiedRoot{{Path: "aws/1/eu-west-2", Checks: checks}}}
	dir := t.TempDir()
	session := connect(t, runner, dir, accepting(new([]string)))

	res, text := call(t, session, "verify", map[string]any{"out": generatedOut(t, dir)})

	r := structuredVerify(t, res)
	if res.IsError || r.Clean || r.Totals.Passed != 1 || r.Roots[0].PlanClean || !strings.Contains(text, "Not clean") {
		t.Errorf("got %s, %+v", text, r)
	}
	if got := r.Roots[0].Checks[i]; !got.Skipped || !slices.Equal(got.Details, []string{"not planned"}) {
		t.Errorf("the skipped check: %+v", got)
	}
}

// A result lists the first changes, details and roots only, and counts
// the rest: verify.json has them all.
func TestVerifyResultBounds(t *testing.T) {
	var changes []report.VerifyChange
	var details []string
	for i := range maxVerifyChanges + 5 {
		changes = append(changes, report.VerifyChange{Address: fmt.Sprintf("aws_s3_bucket.b%03d", i), Actions: []string{"update"}, Attributes: []string{"tags"}})
	}
	for i := range maxVerifyDetails + 5 {
		details = append(details, fmt.Sprintf("diagnostic %d %s", i, strings.Repeat("x", maxLine)))
	}
	roots := []verifiedRoot{{Path: "aws/0/failed", Checks: withFailedPlan(passedChecks(), details...), Changes: changes}}
	for i := range maxVerifyRoots + 10 {
		roots = append(roots, verifiedRoot{Path: fmt.Sprintf("aws/1/r%03d", i), Checks: passedChecks()})
	}

	r := verifyResult(roots, report.ExitIncomplete, "out")

	if len(r.Roots) != maxVerifyRoots || r.MoreRoots != 11 || r.Roots[0].Path != "aws/0/failed" || r.Totals.Roots != maxVerifyRoots+11 {
		t.Errorf("roots: %d listed, %d more, first %s, totals %+v", len(r.Roots), r.MoreRoots, r.Roots[0].Path, r.Totals)
	}
	failed := r.Roots[0]
	if len(failed.Changes) != maxVerifyChanges || failed.MoreChanges != 5 {
		t.Errorf("changes: %d listed, %d more", len(failed.Changes), failed.MoreChanges)
	}
	for _, c := range failed.Checks {
		if c.Name != gate.CheckPlan {
			continue
		}
		if len(c.Details) != maxVerifyDetails+1 || !strings.HasSuffix(c.Details[0], "[cut]") || !strings.HasPrefix(c.Details[maxVerifyDetails], "and 5 more") {
			t.Errorf("details: %d, first ends %q, last %q", len(c.Details), c.Details[0][len(c.Details[0])-10:], c.Details[len(c.Details)-1])
		}
	}
	if text := verifyText(r); !strings.Contains(text, "leaves out 11 more, which passed") {
		t.Errorf("text %q", text)
	}
}

// The plan of a root the result leaves out, as it lists only so many, still
// counts: the result is clean only if every root planned clean.
func TestVerifyCleanCoversRootsLeftOut(t *testing.T) {
	var roots []verifiedRoot
	for i := range maxVerifyRoots + 10 {
		roots = append(roots, verifiedRoot{Path: fmt.Sprintf("aws/1/r%03d", i), Checks: passedChecks()})
	}
	if r := verifyResult(roots, report.ExitOK, "out"); !r.Clean {
		t.Fatalf("every root planned clean, yet %+v", r.Totals)
	}
	last := &roots[len(roots)-1]
	i := slices.IndexFunc(last.Checks, func(c report.Check) bool { return c.Name == gate.CheckPlan })
	last.Checks[i] = report.Check{Name: gate.CheckPlan, Passed: true, Skipped: true, Reason: gate.ReasonNotRun}

	r := verifyResult(roots, report.ExitOK, "out")

	if r.Clean || r.MoreRoots != 10 || slices.ContainsFunc(r.Roots, func(v VerifyRoot) bool { return !v.PlanClean }) {
		t.Errorf("a root left out didn't plan clean, yet clean %v, %d more", r.Clean, r.MoreRoots)
	}
}

// When verify couldn't run, it printed no results to read.
func TestVerifyCouldNotRun(t *testing.T) {
	runner := &fakeRunner{verifyExit: report.ExitCouldNotRun, verifyStderr: "no generated roots in generated\n"}
	dir := t.TempDir()
	session := connect(t, runner, dir, accepting(new([]string)))

	res, text := call(t, session, "verify", map[string]any{"out": generatedOut(t, dir)})

	if !res.IsError || !strings.Contains(text, "verify couldn't run (exit code 2)") || !strings.Contains(text, "no generated roots") {
		t.Errorf("want an error result with the command's output, got %s", text)
	}
}

// Nothing runs without the user: not when they decline, nor when the
// client can't ask them, who gets the command, nor with an answer to
// another request.
func TestVerifyNeedsTheUser(t *testing.T) {
	dir := t.TempDir()
	out := generatedOut(t, dir)
	decline := func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "decline"}, nil
	}
	for name, tc := range map[string]struct {
		elicit func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error)
		want   string
	}{
		"declined":                {decline, "didn't confirm"},
		"a client that can't ask": {nil, "arkwarden-import verify --format=json --untrusted-roots --"},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{}
			session := connect(t, runner, dir, tc.elicit)

			res, text := call(t, session, "verify", map[string]any{"out": out})

			if !res.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("want an error result with %q, got %s", tc.want, text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran without confirmation: %v", runner.runs)
			}
		})
	}

	runner := &fakeRunner{}
	tools := newTools(runner, dir)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		InputResponses: mcp.InputResponseMap{verifyConfirmation: &mcp.ElicitResult{Action: "accept"}},
		RequestState:   "a confirmation of another run",
	}}
	if res, _, err := tools.verify(t.Context(), req, VerifyInput{Out: out}); err != nil || res == nil || !res.IsError {
		t.Errorf("an answer to another request: got %+v, %v, want it refused", res, err)
	}
	// The confirmation of a drift run isn't one of a verify run.
	req.Params.InputResponses = mcp.InputResponseMap{driftConfirmation: &mcp.ElicitResult{Action: "accept"}}
	if res, _, err := tools.verify(t.Context(), req, VerifyInput{Out: out}); err != nil || res == nil || !res.IsError {
		t.Errorf("an answer to a drift run's request: got %+v, %v, want it refused", res, err)
	}
	if len(runner.runs) != 0 {
		t.Errorf("ran without a matching confirmation: %v", runner.runs)
	}
}

// The tool refuses the roots drift refuses, before the user is asked, and
// tells them to run verify themselves if they trust the roots.
func TestVerifyRefusesOtherProviders(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"the external data source": {"aws/1/eu-west-2/x.tf": "data \"external\" \"x\" {\n  program = [\"id\"]\n}\n"},
		"a provider setting":       {"aws/1/eu-west-2/providers.tf": "provider \"aws\" {\n  region  = \"eu-west-2\"\n  profile = \"other\"\n}\n"},
		"a module from git":        {"aws/1/eu-west-2/x.tf": "module \"m\" {\n  source = \"git::https://example.com/m.git\"\n}\n"},
		"a file read":              {"aws/1/eu-west-2/x.tf": "locals {\n  creds = file(\"~/.aws/credentials\")\n}\n"},
		"a filesystem mirror":      {"aws/1/eu-west-2/terraform.d/plugins/x.tf": ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			out := generatedOut(t, dir)
			writeTree(t, out, files)
			runner := &fakeRunner{}
			asked := false
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked = true
				return &mcp.ElicitResult{Action: "accept"}, nil
			})

			res, text := call(t, session, "verify", map[string]any{"out": out})

			if !res.IsError || !strings.Contains(text, "verify runs Terraform on the roots") || !strings.Contains(text, "run arkwarden-import verify on them yourself from a terminal") {
				t.Errorf("got %s, want the roots refused", text)
			}
			if asked || len(runner.runs) != 0 {
				t.Errorf("asked %v, ran %v: want neither", asked, runner.runs)
			}
		})
	}
}

// A confirmation covers the roots as they were checked: roots changed
// after the user was asked aren't run.
func TestVerifyRunsTheConfirmedRoots(t *testing.T) {
	for name, edit := range map[string]string{
		"an allowed change":        "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"other\"\n}\n",
		"the external data source": "data \"external\" \"x\" {\n  program = [\"id\"]\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			out := generatedOut(t, dir)
			writeTree(t, out, map[string]string{"aws/1/eu-west-2/s3.tf": "resource \"aws_s3_bucket\" \"logs\" {\n  bucket = \"logs\"\n}\n"})
			runner := &fakeRunner{}
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				writeTree(t, out, map[string]string{"aws/1/eu-west-2/s3.tf": edit})
				return &mcp.ElicitResult{Action: "accept"}, nil
			})

			res, text := call(t, session, "verify", map[string]any{"out": out})

			if !res.IsError || !strings.Contains(text, "didn't confirm") && !strings.Contains(text, "hashicorp/external") {
				t.Errorf("got %s, want the run refused", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v, roots the user didn't confirm", runner.runs)
			}
		})
	}
}

// The output directory, the catalogue and the configuration file stay under
// the root, as the other tools' files do: the command line has no such
// limit.
func TestVerifyFilesStayUnderRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "work")
	outside := filepath.Join(t.TempDir(), "elsewhere")
	for _, dir := range []string{filepath.Join(root, "generated"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inside := filepath.Join(root, "generated")
	config := writeFile(t, outside, "arkwarden-import.yaml", "version: 1\n")
	runner := &fakeRunner{}
	tools := newTools(runner, root)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}

	for name, in := range map[string]VerifyInput{
		"an output outside":           {Out: outside},
		"a relative path out":         {Out: filepath.Join("..", "elsewhere")},
		"a catalogue outside":         {Out: inside, Catalogue: outside},
		"a configuration outside":     {Out: inside, Config: config},
		"a configuration up the tree": {Out: inside, Config: filepath.Join(root, "..", "elsewhere", "arkwarden-import.yaml")},
	} {
		if _, _, err := tools.verify(t.Context(), req, in); err == nil || !strings.Contains(err.Error(), "must be under") {
			t.Errorf("%s: got %v, want the path rejected", name, err)
		}
	}
	if len(runner.runs) != 0 {
		t.Errorf("ran with files outside the root: %v", runner.runs)
	}
}

// The tool has no parameter that names a binary, a policy or a file
// outside the root, and takes no more of a configuration file than drift:
// terraform-path, policy and catalogue, which verify's command applies
// from one, are refused.
func TestVerifyTakesNoBinaryOrPolicy(t *testing.T) {
	for _, field := range reflect.VisibleFields(reflect.TypeFor[VerifyInput]()) {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		for _, banned := range []string{"terraform_path", "policy", "policies", "scanner"} {
			if name == banned {
				t.Errorf("verify takes %s", name)
			}
		}
	}
	dir := t.TempDir()
	out := generatedOut(t, dir)
	for _, setting := range []string{"terraform-path: /tmp/terraform", "policy: [rego]", "catalogue: catalogue"} {
		config := writeFile(t, dir, "arkwarden-import.yaml", "version: 1\nsettings:\n  "+setting+"\n")
		runner := &fakeRunner{}
		asked := false
		session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = true
			return &mcp.ElicitResult{Action: "accept"}, nil
		})

		res, text := call(t, session, "verify", map[string]any{"out": out, "config": config})

		if !res.IsError || !strings.Contains(text, "isn't a setting the verify tool takes") || asked || len(runner.runs) != 0 {
			t.Errorf("%s: got %s (asked %v, ran %v), want the file refused", setting, text, asked, runner.runs)
		}
	}
}

// engine, engine_timeout, engine_parallelism, force_unlock and catalogue set
// the flags verify has.
func TestVerifyFlags(t *testing.T) {
	runner := &fakeRunner{}
	dir := t.TempDir()
	var asked []string
	session := connect(t, runner, dir, accepting(&asked))
	out := generatedOut(t, dir)
	catalogue := filepath.Join(dir, "catalogue")
	if err := os.MkdirAll(catalogue, 0o755); err != nil {
		t.Fatal(err)
	}

	res, text := call(t, session, "verify", map[string]any{"out": out, "engine": "tofu", "engine_timeout": "30m", "engine_parallelism": 3, "force_unlock": true, "catalogue": catalogue})

	if res.IsError {
		t.Fatalf("result: %s", text)
	}
	want := []string{"verify", "--format=json", "--untrusted-roots", "--catalogue=" + catalogue, "--engine=tofu", "--engine-timeout=30m", "--engine-parallelism=3", "--force-unlock", "--", out}
	if len(runner.runs) != 1 || !slices.Equal(runner.runs[0], want) {
		t.Errorf("runs: %v, want %v", runner.runs, want)
	}
	for _, want := range []string{"the engine \"tofu\"", "the catalogue files in", "which change what counts as a clean plan", "an engine timeout of \"30m\"", "an engine parallelism of 3", "force_unlock"} {
		if !strings.Contains(asked[0], want) {
			t.Errorf("confirmation %q misses %q", asked[0], want)
		}
	}
}

// The user confirms a verify run as its confirmation describes it, so
// every parameter of the tool shows there when it is set: a parameter added
// to VerifyInput without a word in the confirmation fails here.
func TestVerifyConfirmationNamesEveryParameter(t *testing.T) {
	t.Parallel()
	shown := map[string]string{
		"ForceUnlock":       "another run holds the output directory's lock",
		"Parallel":          "7 roots at once",
		"EngineParallelism": "an engine parallelism of 7",
	}
	var in VerifyInput
	type expectation struct{ name, want string }
	var wants []expectation
	v := reflect.ValueOf(&in).Elem()
	for i := range v.NumField() {
		name, value := v.Type().Field(i).Name, v.Field(i)
		switch value.Kind() {
		case reflect.String:
			value.SetString("marker-" + name)
			wants = append(wants, expectation{name, "marker-" + name})
		case reflect.Slice:
			value.Set(reflect.ValueOf([]string{"marker-" + name}))
			wants = append(wants, expectation{name, "marker-" + name})
		case reflect.Bool:
			value.SetBool(true)
			wants = append(wants, expectation{name, shown[name]})
		case reflect.Int:
			value.SetInt(7)
			wants = append(wants, expectation{name, shown[name]})
		default:
			t.Fatalf("%s: a %s parameter: say how it shows in the confirmation and here", name, value.Kind())
		}
	}
	d := in.asDrift()
	config := &toolConfig{path: in.Config, applies: "engine"}
	message := verifyQuestion(d) + "?" + runSettings(d, "a clean plan") + verifyRunsTerraform(config)
	for _, w := range wants {
		if w.want == "" {
			t.Errorf("say how %s shows in the confirmation, and add it to shown", w.name)
			continue
		}
		if !strings.Contains(message, w.want) {
			t.Errorf("the confirmation doesn't show %s (%q):\n%s", w.name, w.want, message)
		}
	}
}
