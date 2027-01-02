// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const (
	matrixAccount = "595959595959"
	matrixProfile = "arkwarden-import-e2e-drift-matrix"
)

// driftSummaryRead is what the test reads of a drift-summary document.
type driftSummaryRead struct {
	Totals struct {
		Roots           int `json:"roots"`
		RootsNotChecked int `json:"roots_not_checked"`
		Changes         int `json:"changes"`
	} `json:"totals"`
	Roots []struct {
		Root    string `json:"root"`
		Checked bool   `json:"checked"`
		Changes int    `json:"changes"`
	} `json:"roots"`
}

// TestAWSDriftMatrix checks the outcomes docs/drift.md gives for the roots of
// an import, one after another, and that the drift summary counts the same:
// a root never applied is not applied, not drift; with everything applied there
// is no drift; a secret changed in the cloud is reported without either value,
// and not written; a resource deleted in the cloud is reported once; and a
// root whose state can't be read is not checked and exits 2, while the other
// is still checked. A changed tag, reported and accepted, is TestAWSDrift's.
func TestAWSDriftMatrix(t *testing.T) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	if endpoint == "" {
		skipUnconfigured(t, "AWS_ENDPOINT_URL is not set; start the emulator in e2e/compose.yaml")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("AWS_ENDPOINT_URL=%s: the test creates resources, so it only runs against a local emulator", endpoint)
	}
	isolateAWSConfig(t)
	ctx := t.Context()
	cache := t.TempDir()
	engineName, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugins := pluginCacheDir(cache)
	c := newCanaries(t)
	oldSecret, newSecret := c.password, "CANARY-rotated-"+c.hex40[:12]
	fixture := seedApplied(ctx, t, "aws-drift-matrix", execPath, plugins, tfexec.Var("secret="+oldSecret))
	useAWSAccount(t, matrixAccount, matrixProfile)
	out := t.TempDir()
	runMovesImport(ctx, t,
		"import", "aws", "--engine="+engineName, "--terraform-path="+execPath, "--profile="+matrixProfile,
		"--regions=us-east-1", "--services=sqs,ssm", "--layout={out}/{provider}/{account}/{region}/{service}/",
		"--out="+out, "--all")
	dirs := generatedDirs(t, out)
	if len(dirs) != 2 {
		t.Fatalf("want a root for the queues and one for the parameter, got %v", dirs)
	}

	noSecret := func(what, text string) {
		t.Helper()
		for _, secret := range []string{oldSecret, newSecret} {
			if strings.Contains(text, secret) {
				t.Errorf("%s: a secret value is shown", what)
			}
		}
	}
	// drift runs the program with --detailed-exitcode and checks the exit
	// code, and that neither it nor its reports or summary show a secret.
	drift := func(what string, env []string, want int, args ...string) (report.Drift, driftSummaryRead) {
		t.Helper()
		res := runImporter(t, env, append([]string{"drift", out, "--engine=" + engineName, "--terraform-path=" + execPath, "--detailed-exitcode"}, args...)...)
		t.Logf("%s: exit %d\n%s", what, res.exit, tail(res.combined(), 1500))
		if res.exit != want {
			t.Errorf("%s: exit %d, want %d", what, res.exit, want)
		}
		noSecret(what+": output", res.combined())
		var d report.Drift
		content := readFile(t, filepath.Join(out, report.Dir, report.DriftJSONFile))
		if err := json.Unmarshal([]byte(content), &d); err != nil {
			t.Fatal(err)
		}
		noSecret(what+": drift.json", content)
		noSecret(what+": drift.md", readFile(t, filepath.Join(out, report.Dir, report.DriftMarkdownFile)))
		exported := runImporter(t, nil, "export", out, "--schema=drift-summary")
		if exported.exit != 0 {
			t.Fatalf("%s: export: exit %d\n%s", what, exported.exit, exported.combined())
		}
		noSecret(what+": drift-summary", exported.stdout)
		var s driftSummaryRead
		if err := json.Unmarshal([]byte(exported.stdout), &s); err != nil {
			t.Fatal(err)
		}
		if s.Totals.Roots != d.Totals.Roots || s.Totals.Changes != d.Totals.Changes || s.Totals.Roots != len(dirs) {
			t.Errorf("%s: the summary counts %+v, drift.json %+v, for %d roots", what, s.Totals, d.Totals, len(dirs))
		}
		return d, s
	}

	// Never applied.
	d, s := drift("never applied", nil, report.ExitOK)
	if d.DriftFound || d.Totals.Changes != 0 || d.Totals.Failed != 0 || s.Totals.RootsNotChecked != 2 {
		t.Errorf("never applied: drift_found %v, totals %+v, summary %+v", d.DriftFound, d.Totals, s.Totals)
	}
	notApplied := 0
	for _, r := range d.Roots {
		notApplied += len(r.NotApplied)
	}
	if notApplied != 3 && notApplied != 4 {
		t.Errorf("never applied: not applied %+v", d.Roots)
	}
	if md := readFile(t, filepath.Join(out, report.Dir, report.DriftMarkdownFile)); !strings.Contains(strings.ToLower(md), "not applied") {
		t.Errorf("never applied: drift.md doesn't say so:\n%s", md)
	}

	// No drift.
	secrets := sensitiveVariables(t, out)
	for _, dir := range dirs {
		var vars []tfexec.ApplyOption
		for _, name := range secrets[dir] {
			vars = append(vars, tfexec.Var(name+"="+oldSecret))
		}
		applyRootInit(ctx, t, true, dir, execPath, plugins, nil, vars...)
	}
	withSecret := secretEnv(t, out, oldSecret)
	code := codeFiles(t, out)
	d, s = drift("no drift", withSecret, report.ExitOK)
	if d.DriftFound || len(d.Changes) != 0 || s.Totals.RootsNotChecked != 0 {
		t.Errorf("no drift: drift_found %v, changes\n%s", d.DriftFound, driftChanges(d))
	}
	checkCodeUnchanged(t, "no drift", code, out)

	// A secret and a deleted resource.
	fixture.apply(ctx, t, tfexec.Var("secret="+newSecret), tfexec.Var("jobs=false"))
	d, s = drift("secret and deletion", withSecret, report.ExitDrift)
	secret := driftChange(t, "secret", d, "aws_ssm_parameter", "value")
	if secret.Outcome != report.DriftKept {
		t.Errorf("secret: %+v", secret)
	}
	deleted := 0
	for _, change := range d.Changes {
		if change.Kind == report.DriftDeleted && change.Type == "aws_sqs_queue" {
			deleted++
		}
	}
	if deleted != 1 || s.Totals.Changes != len(d.Changes) {
		t.Errorf("deleted: %d, want once; summary %+v; changes\n%s", deleted, s.Totals, driftChanges(d))
	}
	d, _ = drift("accepting the secret", withSecret, report.ExitDrift, "--accept", "type=aws_ssm_parameter")
	secret = driftChange(t, "accepting the secret", d, "aws_ssm_parameter", "value")
	if secret.Outcome != report.DriftSecret {
		t.Errorf("accepting the secret: outcome %q (%s), want secret", secret.Outcome, secret.Reason)
	}
	checkCodeUnchanged(t, "accepting the secret", code, out)

	// A state that can't be read.
	var queues string
	for _, dir := range dirs {
		if filepath.Base(dir) == "sqs" {
			queues = dir
		}
	}
	backend := "terraform {\n  backend \"s3\" {\n    bucket = \"arkwarden-import-e2e-matrix-missing\"\n    key    = \"sqs/terraform.tfstate\"\n    region = \"us-east-1\"\n    use_path_style = true\n  }\n}\n"
	if err := os.WriteFile(filepath.Join(queues, "backend.tf"), []byte(backend), 0o644); err != nil {
		t.Fatal(err)
	}
	d, s = drift("unreadable state", withSecret, report.ExitCouldNotRun)
	if d.Totals.Failed != 1 || s.Totals.RootsNotChecked != 1 {
		t.Errorf("unreadable state: totals %+v, summary %+v", d.Totals, s.Totals)
	}
	for _, r := range s.Roots {
		if want := !strings.HasSuffix(r.Root, "/sqs"); r.Checked != want {
			t.Errorf("unreadable state: %s checked %v, want %v", r.Root, r.Checked, want)
		}
	}
	driftChange(t, "unreadable state", d, "aws_ssm_parameter", "value")
}

// secretEnv is TF_VAR_<name> with value for every sensitive variable of the
// roots under out, as a job that applies them has it.
func secretEnv(t *testing.T, out, value string) []string {
	t.Helper()
	var env []string
	for _, names := range sensitiveVariables(t, out) {
		for _, name := range names {
			env = append(env, "TF_VAR_"+name+"="+value)
		}
	}
	if len(env) == 0 {
		t.Fatal("no sensitive variable in the roots")
	}
	return env
}
