// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// fakeEngine is a fakeRunner that says which release it is.
type fakeEngine struct {
	*fakeRunner
	version string
}

func (e fakeEngine) Version(context.Context) (string, error) { return e.version, nil }

func writePolicy(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseVersion(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Conftest: 0.71.1\nOPA: 1.21.1\n": "conftest 0.71.1, OPA 1.21.1",
		"conftest version 0.9\n":          "conftest version 0.9",
		"":                                "",
	} {
		if got := parseVersion(in); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDigest(t *testing.T) {
	t.Parallel()
	a, b := t.TempDir(), t.TempDir()
	writePolicy(t, a, "p.rego", "package inventory\n")
	writePolicy(t, a, "sub/q.rego", "package inventory\n\ndeny contains \"x\"\n")
	writePolicy(t, b, "r.rego", "package inventory\n")
	digest := func(engine string, dirs ...string) string {
		t.Helper()
		d, err := Digest(engine, dirs)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d, "sha256:") || len(d) != len("sha256:")+64 {
			t.Fatalf("digest %q isn't sha256:<64 hex>", d)
		}
		return d
	}
	base := digest("conftest 1", a, b)
	if again := digest("conftest 1", a, b); again != base {
		t.Errorf("the same policies give %s, then %s", base, again)
	}
	if reversed := digest("conftest 1", b, a); reversed != base {
		t.Errorf("the order of the directories changes the digest: %s, %s", base, reversed)
	}
	if other := digest("conftest 2", a, b); other == base {
		t.Error("another engine gives the same digest")
	}
	if fewer := digest("conftest 1", a); fewer == base {
		t.Error("fewer directories give the same digest")
	}
	// Anything that is not Rego is not a policy.
	writePolicy(t, a, "README.md", "notes")
	if same := digest("conftest 1", a, b); same != base {
		t.Error("a file that isn't Rego changes the digest")
	}
	writePolicy(t, a, "p.rego", "package inventory\n\n# edited\n")
	if edited := digest("conftest 1", a, b); edited == base {
		t.Error("an edited policy gives the same digest")
	}
	if _, err := Digest("x", []string{filepath.Join(a, "missing")}); err == nil {
		t.Error("a directory that doesn't exist is no error")
	}
}

func TestEvaluateRecordsFindingsOnTheEntries(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	f := sample()
	// Findings an earlier judgement left are replaced.
	f.Resources[0].Policy = []selection.PolicyFinding{{Rule: "old", Level: "deny", Message: "gone", Stage: StageInventory}}
	included := make([]bool, len(f.Resources))
	for i, r := range f.Resources {
		included[i] = r.Include
	}

	engine := fakeEngine{&fakeRunner{report: ownerPolicy}, "conftest 0.71.1, OPA 1.21.1"}
	summary, err := Evaluate(t.Context(), engine, f, []string{policies})
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range f.Resources {
		if r.Include != included[i] {
			t.Errorf("%s: include changed to %v", r.ID, r.Include)
		}
	}
	if f.Resources[0].Policy != nil {
		t.Errorf("the findings of an earlier judgement stay: %v", f.Resources[0].Policy)
	}
	// logs has an owner, so no findings; scratch has none, and fails.
	if got := f.Resources[1].Policy; len(got) != 1 || got[0].Rule != "owner-tag" || got[0].Level != "deny" || got[0].Stage != StageInventory {
		t.Errorf("scratch: %+v", got)
	}
	// The excluded queue is judged too, and findings are sorted by rule, then message.
	got := f.Resources[2].Policy
	if !slices.IsSortedFunc(got, func(a, b selection.PolicyFinding) int {
		return strings.Compare(a.Rule+"\x00"+a.Message, b.Rule+"\x00"+b.Message)
	}) || len(got) != 3 {
		t.Errorf("the queue's findings: %+v", got)
	}
	if f.Policy == nil || f.Policy.Engine != "conftest 0.71.1, OPA 1.21.1" || !strings.HasPrefix(f.Policy.Digest, "sha256:") {
		t.Errorf("header %+v", f.Policy)
	}
	// Selected: logs, scratch, the resource group and the vpc. Breaking:
	// scratch and the group have a deny; the vpc, whose tags are unread, none.
	if summary.Selected != 4 || summary.Breaking != 2 || summary.Failures != 2 || summary.Warnings != 0 {
		t.Errorf("summary %+v", summary)
	}
	if want := "policy: 2 of 4 selected resources break policy (2 failure, 0 warning)"; summary.Line() != want {
		t.Errorf("line %q, want %q", summary.Line(), want)
	}
	// The queue isn't selected, so its findings aren't in the summary.
	for _, finding := range summary.Findings {
		if strings.Contains(finding.Resource, "aws_sqs_queue") {
			t.Errorf("the summary has a finding of an excluded entry: %+v", finding)
		}
	}
	if summary.Digest != f.Policy.Digest || summary.Engine != f.Policy.Engine {
		t.Errorf("the summary's header %q %q isn't the file's %+v", summary.Digest, summary.Engine, f.Policy)
	}
}

func TestEvaluateIsTheSameWhateverTheOrderOfTheFile(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	var first string
	for i := range 4 {
		f := sample()
		if i%2 == 1 {
			slices.Reverse(f.Resources)
		}
		engine := fakeEngine{&fakeRunner{report: ownerPolicy}, "conftest 1"}
		summary, err := Evaluate(t.Context(), engine, f, []string{policies})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "selection.yaml")
		if err := f.Save(path); err != nil {
			t.Fatal(err)
		}
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got := string(saved) + summary.Line()
		for _, finding := range summary.Findings {
			got += "\n" + finding.Resource + finding.Rule + finding.Message
		}
		if i == 0 {
			first = got
		} else if got != first {
			t.Errorf("run %d differs from the first:\n%s\n%s", i, got, first)
		}
	}
}

// The file Save writes for judged entries, as a person reads it.
func TestJudgedSelectionGolden(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	f := sample()
	engine := fakeEngine{&fakeRunner{report: ownerPolicy}, "conftest 0.71.1, OPA 1.21.1"}
	if _, err := Evaluate(t.Context(), engine, f, []string{policies}); err != nil {
		t.Fatal(err)
	}
	// The digest is of the policy files, which a golden file can't pin
	// to this temporary directory's: fix it.
	f.Policy.Digest = "sha256:" + strings.Repeat("0", 64)
	path := filepath.Join(t.TempDir(), "selection.yaml")
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "selection.golden.yaml")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the selection file differs from %s (go test -update rewrites it):\n%s", golden, got)
	}
	// And it reads back, with the findings.
	back, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if back.Policy == nil || back.Policy.Engine != "conftest 0.71.1, OPA 1.21.1" {
		t.Errorf("header %+v", back.Policy)
	}
}

func TestEvaluateFailsWithTheEnginesError(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	boom := errors.New("conftest: policy doesn't compile")
	engine := fakeEngine{&fakeRunner{err: boom}, "conftest 1"}
	f := sample()
	if _, err := Evaluate(t.Context(), engine, f, []string{policies}); !errors.Is(err, boom) {
		t.Errorf("got %v, want the engine's error", err)
	}
	if f.Policy != nil {
		t.Errorf("a failed judgement left a header: %+v", f.Policy)
	}
}

func TestVerify(t *testing.T) {
	t.Parallel()
	policies := []string{filepath.Join(t.TempDir(), "p")}
	// The policy finds fault with the empty entry, which isn't a finding.
	runner := &fakeRunner{report: ownerPolicy}
	if err := Verify(t.Context(), runner, policies); err != nil {
		t.Errorf("got %v", err)
	}
	if len(runner.seen) != 1 || runner.seen[0].Resource.Include {
		t.Errorf("the runner saw %+v, want one input that stands for no resource", runner.seen)
	}
	boom := errors.New("conftest: policy doesn't compile")
	if err := Verify(t.Context(), &fakeRunner{err: boom}, policies); !errors.Is(err, boom) {
		t.Errorf("got %v, want the engine's error", err)
	}
	if err := Verify(t.Context(), runner, nil); err == nil {
		t.Error("no directory is no error")
	}
	if err := Verify(t.Context(), runner, []string{"relative"}); err == nil {
		t.Error("a relative path is no error")
	}
}

// With conftest installed, it gives its release, and a policy that doesn't
// compile or has no rule in the package fails the check with its words.
func TestConftestVerifyAndVersion(t *testing.T) {
	path, err := exec.LookPath(gate.ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	version, err := Conftest{Path: path}.Version(t.Context())
	if err != nil || !strings.HasPrefix(version, "conftest ") || !strings.Contains(version, "OPA ") {
		t.Errorf("version %q, %v", version, err)
	}
	good := t.TempDir()
	writePolicy(t, good, "p.rego", "package inventory\n\nimport rego.v1\n\ndeny contains \"no owner\" if { not input.resource.tags.owner }\n")
	if err := Verify(t.Context(), Conftest{Path: path}, []string{good}); err != nil {
		t.Errorf("a policy that compiles: %v", err)
	}
	broken := t.TempDir()
	writePolicy(t, broken, "p.rego", "package inventory\n\nimport rego.v1\n\ndeny contains x if { y := 1 }\n")
	if err := Verify(t.Context(), Conftest{Path: path}, []string{broken}); err == nil {
		t.Error("a policy that doesn't compile passes")
	}
	other := t.TempDir()
	writePolicy(t, other, "p.rego", "package main\n\nimport rego.v1\n\ndeny contains \"x\" if { true }\n")
	if err := Verify(t.Context(), Conftest{Path: path}, []string{other}); err == nil || !strings.Contains(err.Error(), "no rule in package inventory") {
		t.Errorf("a policy of another package: got %v", err)
	}
}

// A policy sees the tags as the selection file writes them: a hand edit
// that put a secret in a tag reaches neither conftest's input nor the
// findings, which a policy that prints tags would carry into the file and
// the summary.
func TestInputsMaskSecretTags(t *testing.T) {
	t.Parallel()
	const secret = "hunter2-Zq83-real-secret-value"
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_s3_bucket", ID: "logs", Include: true, Tags: map[string]string{"owner": "platform", "db_password": secret}},
	}}
	// A policy that puts every tag into its message.
	echo := func(files map[string]Input) any {
		var results []conftestResult
		for name, in := range files {
			var failures []conftestEntry
			for k, v := range in.Resource.Tags {
				failures = append(failures, conftestEntry{Msg: k + "=" + v})
			}
			results = append(results, conftestResult{Filename: name, Namespace: Namespace, Successes: 1, Failures: failures})
		}
		return results
	}
	runner := &fakeRunner{report: echo}
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	if _, err := Evaluate(t.Context(), fakeEngine{runner, "conftest 1"}, f, []string{policies}); err != nil {
		t.Fatal(err)
	}
	if len(runner.seen) != 1 {
		t.Fatalf("the engine saw %d inputs", len(runner.seen))
	}
	if got := runner.seen[0].Resource.Tags; got["db_password"] != selection.RedactedTag || got["owner"] != "platform" || len(got) != 2 {
		t.Errorf("tags in the input: %v", got)
	}
	var all strings.Builder
	for _, r := range f.Resources {
		for _, p := range r.Policy {
			all.WriteString(p.Message + "\n")
		}
	}
	if len(f.Resources[0].Policy) != 2 || strings.Contains(all.String(), secret) {
		t.Errorf("findings %q", all.String())
	}
	// The tags in memory, which the file's rules match, stay as they were.
	if f.Resources[0].Tags["db_password"] != secret {
		t.Errorf("the tags of the entry were masked: %v", f.Resources[0].Tags)
	}
}

// The header says what the policies saw: a hand edit of what a policy
// sees changes it, a finding or a note doesn't.
func TestInputsDigest(t *testing.T) {
	t.Parallel()
	digest := func(f *selection.File) string {
		t.Helper()
		d, err := InputsDigest(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d, "sha256:") || len(d) != len("sha256:")+64 {
			t.Fatalf("digest %q isn't sha256:<64 hex>", d)
		}
		return d
	}
	base := digest(sample())
	if again := digest(sample()); again != base {
		t.Errorf("the same file gives %s, then %s", base, again)
	}
	reversed := sample()
	slices.Reverse(reversed.Resources)
	if got := digest(reversed); got != base {
		t.Error("the order of the entries changes the digest")
	}
	noted := sample()
	noted.Resources[0].Note = "looked at"
	noted.Resources[1].Policy = []selection.PolicyFinding{{Rule: "r", Level: "deny", Message: "m", Stage: StageInventory}}
	if got := digest(noted); got != base {
		t.Error("a note or a finding changes the digest")
	}
	for name, edit := range map[string]func(*selection.File){
		"tag":     func(f *selection.File) { f.Resources[0].Tags["owner"] = "someone" },
		"include": func(f *selection.File) { f.Resources[1].Include = false },
		"reason":  func(f *selection.File) { f.Resources[2].Reason = "managed by Terraform" },
		"added": func(f *selection.File) {
			f.Resources = append(f.Resources, selection.Resource{Type: "aws_vpc", ID: "v"})
		},
		"dropped": func(f *selection.File) { f.Resources = f.Resources[1:] },
	} {
		f := sample()
		edit(f)
		if got := digest(f); got == base {
			t.Errorf("a hand edit (%s) gives the same digest", name)
		}
	}
}

// discover --policy and the policy command write the inputs digest into
// the header, and it is the one InputsDigest gives for the file, whose
// findings it doesn't cover.
func TestEvaluateWritesTheInputsDigest(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	f := sample()
	want, err := InputsDigest(f)
	if err != nil {
		t.Fatal(err)
	}
	engine := fakeEngine{&fakeRunner{report: ownerPolicy}, "conftest 1"}
	if _, err := Evaluate(t.Context(), engine, f, []string{policies}); err != nil {
		t.Fatal(err)
	}
	if f.Policy == nil || f.Policy.Inputs != want {
		t.Errorf("header %+v, want inputs %s", f.Policy, want)
	}
	if now, _ := InputsDigest(f); now != want {
		t.Error("the findings changed the inputs digest")
	}
	f.Resources[1].Tags = map[string]string{"owner": "me"}
	if now, _ := InputsDigest(f); now == f.Policy.Inputs {
		t.Error("a hand edit isn't told by the header")
	}
}

// A symlinked .rego file is a policy, as it is for conftest: an edit of
// its target changes the digest.
func TestDigestFollowsSymlinks(t *testing.T) {
	t.Parallel()
	targets, dir := t.TempDir(), t.TempDir()
	writePolicy(t, targets, "real.rego", "package inventory\n")
	if err := os.Symlink(filepath.Join(targets, "real.rego"), filepath.Join(dir, "linked.rego")); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	before, err := Digest("conftest 1", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	empty, err := Digest("conftest 1", []string{t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if before == empty {
		t.Error("a symlinked policy isn't in the digest")
	}
	writePolicy(t, targets, "real.rego", "package inventory\n\n# edited\n")
	after, err := Digest("conftest 1", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	if after == before {
		t.Error("an edited target gives the same digest")
	}
	// A link to nowhere is an error, not a policy left out of the digest.
	if err := os.Symlink(filepath.Join(targets, "missing.rego"), filepath.Join(dir, "broken.rego")); err != nil {
		t.Fatal(err)
	}
	if _, err := Digest("conftest 1", []string{dir}); err == nil {
		t.Error("a broken link is no error")
	}
}

// Judge runs the policies on a file nobody judged, and trusts the findings
// of one the same policies and engine judged as its entries are now:
// another engine, an edited policy or an edited entry judges again.
func TestJudgeReusesFindingsWhileTheDigestsMatch(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package inventory\n")
	f := sample()
	runner := &fakeRunner{report: ownerPolicy}
	engine := fakeEngine{runner, "conftest 0.71.1, OPA 1.21.1"}

	first, reused, err := Judge(t.Context(), engine, f, []string{policies})
	if err != nil || reused || first.Breaking != 2 {
		t.Fatalf("first: %+v reused %v, %v", first, reused, err)
	}
	runner.seen = nil
	second, reused, err := Judge(t.Context(), engine, f, []string{policies})
	if err != nil || !reused || second.Line() != first.Line() || len(runner.seen) != 0 {
		t.Fatalf("same policies and entries: %+v reused %v, ran on %d inputs, %v", second, reused, len(runner.seen), err)
	}

	for name, change := range map[string]func(){
		"engine": func() { engine.version = "conftest 0.72.0, OPA 1.22.0" },
		"policy": func() { writePolicy(t, policies, "p.rego", "package inventory\n\n# edited\n") },
		"entry":  func() { f.Resources[1].Tags = map[string]string{"owner": "platform"} },
	} {
		change()
		runner.seen = nil
		if _, reused, err := Judge(t.Context(), engine, f, []string{policies}); err != nil || reused || len(runner.seen) == 0 {
			t.Errorf("after a change of the %s: reused %v, ran on %d inputs, %v", name, reused, len(runner.seen), err)
		}
	}
}

// A policy with no rule in package inventory is ErrNoRule, which an
// import whose --policy is for the generated roots can tell from a policy
// that doesn't compile.
func TestVerifyNoRuleIsErrNoRule(t *testing.T) {
	t.Parallel()
	policies := t.TempDir()
	writePolicy(t, policies, "p.rego", "package main\n")
	runner := &fakeRunner{report: func(map[string]Input) any { return []any{} }}
	if err := Verify(t.Context(), runner, []string{policies}); !errors.Is(err, ErrNoRule) {
		t.Errorf("got %v, want ErrNoRule", err)
	}
}
