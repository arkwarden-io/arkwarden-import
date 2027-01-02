// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const actionAccount = "575757575757"

// TestAWSActionPartialImport runs the Action's own import steps, with the real
// program, against an estate where the provider refuses two topics, with and
// without allow-partial: what fails, what the pull request says, and what
// reaches the control plane. The job runs with the debug settings a person
// turns on to look into a failure (ACTIONS_STEP_DEBUG, TF_LOG), and no
// credential, token or secret value may be in anything the job shows or sends.
func TestAWSActionPartialImport(t *testing.T) {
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
	c := newCanaries(t)
	seedApplied(ctx, t, "aws-action", execPath, pluginCacheDir(cache), tfexec.Var("canary="+c.password))
	const secretKey, sessionToken = "canary-secret-key-4d7e2a90bb", "canary-session-token-61fa0c38de"
	catalogue := optionsCatalogue(t, "bad-id")

	for _, allowPartial := range []bool{false, true} {
		t.Run("allow-partial="+strconv.FormatBool(allowPartial), func(t *testing.T) {
			cp := newIngest(t)
			j := newActionJob(t,
				"AWS_ACCESS_KEY_ID="+actionAccount,
				"AWS_SECRET_ACCESS_KEY="+secretKey,
				"AWS_SESSION_TOKEN="+sessionToken,
				"ACTIONS_STEP_DEBUG=true", "RUNNER_DEBUG=1",
				"TF_LOG=debug", "TF_LOG_CORE=trace", "TF_LOG_PROVIDER=trace",
				"ACTIONS_ID_TOKEN_REQUEST_URL="+cp.URL+"/oidc?api-version=2.0",
				"ACTIONS_ID_TOKEN_REQUEST_TOKEN="+ingestOIDCRequest,
				"ALLOW_PARTIAL="+strconv.FormatBool(allowPartial),
			)
			if code := j.run(t, stepNamed(t, "Check the import").Run,
				"PROVIDER=aws", "SERVICES=sns,sqs,ssm", "REGIONS=us-east-1", "SELECTION=", "ENGINE="+engineName,
				"CONFIG=", "INCREMENTAL=false", "CHECK_PUBLIC_ACCESS=false", "MANAGED_STATE=",
				"ARGS=--catalogue="+catalogue+"\n--terraform-path="+execPath); code != 0 {
				t.Fatalf("Check the import: exit %d", code)
			}
			want, outcome, stepOutcome := report.ExitIncomplete, "failed", "failure"
			if allowPartial {
				want, outcome, stepOutcome = report.ExitPartial, "partial", "success"
			}
			wantStep := want
			if allowPartial {
				wantStep = 0
			}
			if code := j.run(t, stepNamed(t, "Import").Run); code != wantStep {
				t.Fatalf("Import: the step exits %d, want %d", code, wantStep)
			}
			if !strings.Contains(j.file("github-output"), "exit-code="+strconv.Itoa(want)) &&
				!strings.Contains(j.file("github-output"), "\n"+strconv.Itoa(want)+"\n") {
				t.Errorf("the exit-code output isn't %d:\n%s", want, j.file("github-output"))
			}

			// A failed import step stops the job before the pull request: the
			// step that opens it has no status function, so GitHub adds success().
			if cond := stepNamed(t, "Open the pull request").If; strings.Contains(cond, "()") {
				t.Errorf("Open the pull request runs after a failed step: if: %s", cond)
			}

			out := filepath.Join(j.dir, "out")
			r := optionsReport(t, out)
			if r.ExitCode != want || r.Totals.LeftOut != 2 || r.Totals.Imported != 2 {
				t.Errorf("report: exit %d, totals %+v, want %d with 2 imported and 2 left out", r.ExitCode, r.Totals, want)
			}
			if sum := r.Totals.Imported + r.Totals.LeftOut + r.Totals.Failed; sum != r.Totals.Discovered {
				t.Errorf("imported + left out + failed = %d, discovered %d (%+v)", sum, r.Totals.Discovered, r.Totals)
			}
			var rejected []string
			for _, d := range generatedDirs(t, out) {
				if content, err := os.ReadFile(filepath.Join(d, rootfile.RejectedFileName)); err == nil {
					rejected = append(rejected, string(content))
				}
			}
			if !strings.Contains(strings.Join(rejected, ""), "aws_sns_topic") {
				t.Errorf("no %s holds the refused topics", rootfile.RejectedFileName)
			}

			if allowPartial {
				if code := j.run(t, `bash "$GITHUB_ACTION_PATH/action/pull-request-details.sh"`,
					"IMPORT=true", "DISCOVER=false", "SELECTION=", "DRIFT=off", "DRIFT_DECISIONS=", "BRANCH=", "ENVIRONMENT=",
					"IMPORT_REPORT=out/_reports/report.md", "DRIFT_REPORT=", "DIAGRAM_FILE="); code != 0 {
					t.Fatalf("Pull request details: exit %d", code)
				}
				body := j.file("arkwarden-import-pull-request.md")
				for _, text := range []string{"## Left out", "rejected.hcl", "- `aws_sns_topic.audit` in ", "- `aws_sns_topic.events` in ", "Terraform generated no configuration"} {
					if !strings.Contains(body, text) {
						t.Errorf("the pull request body doesn't say %q:\n%s", text, body)
					}
				}
			}

			if code := j.run(t, `bash "$GITHUB_ACTION_PATH/action/control-plane.sh" upload`,
				"URL="+cp.URL, "AUDIENCE=", "TOKEN=", "OPTIONAL=false", "IMPORT=true", "IMPORT_OUTCOME="+stepOutcome,
				"DISCOVER=false", "VERIFY=false", "DRIFT=off", "ARKWARDEN_IMPORT_UPLOAD_RETRY_DELAY=0"); code != 0 {
				t.Fatalf("Control plane: exit %d", code)
			}
			var doc struct {
				Outcome      string   `json:"outcome"`
				FailureCodes []string `json:"failure_codes"`
				Coverage     struct{} `json:"coverage"`
			}
			if err := json.Unmarshal([]byte(cp.document("run")), &doc); err != nil {
				t.Fatalf("the run document: %v: %q", err, cp.document("run"))
			}
			if doc.Outcome != outcome || !slices.Contains(doc.FailureCodes, "resources_left_out") {
				t.Errorf("run document: outcome %q, failure codes %v, want %q with resources_left_out", doc.Outcome, doc.FailureCodes, outcome)
			}
			t.Logf("run document: %s", cp.document("run"))
			for _, name := range []string{"gate", "ocsf-inventory"} {
				if cp.document(name) == "" {
					t.Errorf("the %s document didn't reach the control plane", name)
				}
			}

			// Log hygiene. The ::add-mask:: lines are what hides a value from
			// the log: GitHub doesn't show them.
			var console []string
			for _, line := range strings.Split(j.console.String(), "\n") {
				if !strings.HasPrefix(line, "::add-mask::") {
					console = append(console, line)
				}
			}
			shown := map[string]string{
				"the job log":         strings.Join(console, "\n"),
				"the job summary":     j.file("summary"),
				"the step outputs":    j.file("github-output"),
				"the pull request":    j.file("arkwarden-import-pull-request.md"),
				"the uploaded bodies": cp.all(),
			}
			forbidden := []string{c.password, secretKey, sessionToken, ingestOIDCRequest, ingestOIDC, ingestRunToken,
				"Authorization:", "X-Amz-Security-Token", "AWS4-HMAC-SHA256"}
			for where, text := range shown {
				for _, value := range forbidden {
					if strings.Contains(text, value) {
						t.Errorf("%s holds %q", where, value)
					}
				}
			}
			for _, value := range forbidden {
				if hits := treeHits(t, out, value); len(hits) > 0 {
					t.Errorf("the output holds %q in %v", value, hits)
				}
			}
		})
	}
}
