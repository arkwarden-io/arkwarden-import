// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const releaseGateScript = ".github/scripts/release-gate.sh"

// fakeGH answers the API calls release-gate.sh makes from JSON files in
// its directory, applying the call's --jq filter as gh does.
const fakeGH = `#!/usr/bin/env bash
set -euo pipefail
dir=$(dirname "$0")
path= filter=
while [ $# -gt 0 ]; do
  case $1 in
    api|--paginate) ;;
    --jq) filter=$2; shift ;;
    *) path=$1 ;;
  esac
  shift
done
case $path in
  */pulls) file=$dir/pulls.json ;;
  */actions/runs/*/jobs*) id=${path#*/runs/}; file=$dir/jobs-${id%%/*}.json ;;
  *head_sha=*) sha=${path##*head_sha=}; file=$dir/runs-${sha%%&*}.json ;;
  *) echo "unexpected call: $path" >&2; exit 2 ;;
esac
[ -f "$file" ] || echo '{"workflow_runs": [], "jobs": []}' >"$file"
jq -r "$filter" "$file"
`

// gateJob is a job of a run.
type gateJob struct {
	Name       string  `json:"name"`
	Conclusion *string `json:"conclusion"`
}

// e2eJobs are the e2e jobs of a Tests run, each cloud's with the
// conclusion given for it ("" for none of its jobs, which a run that never
// queued them has).
func e2eJobs(aws, google, azure string) []gateJob {
	var jobs []gateJob
	for cloud, conclusion := range map[string]string{"aws": aws, "google": google, "azure": azure} {
		if conclusion == "" {
			continue
		}
		for _, engine := range []string{"terraform", "opentofu"} {
			c := conclusion
			jobs = append(jobs, gateJob{Name: "e2e-" + cloud + " (" + engine + ", round-trip)", Conclusion: &c})
		}
	}
	// The job that gathers the others isn't an e2e one.
	success, skipped := "success", "skipped"
	return append(jobs, gateJob{Name: "e2e", Conclusion: &skipped},
		gateJob{Name: "go test", Conclusion: &success}, gateJob{Name: "race", Conclusion: &success})
}

// nightly is a successful Tests run with the e2e jobs alone.
func nightly(at string) gateRun {
	r := run("Tests", "success", at)
	skipped, success := "skipped", "success"
	r.jobs = []gateJob{{Name: "go test", Conclusion: &skipped}, {Name: "race", Conclusion: &skipped}, {Name: "e2e-aws (tofu, round-trip)", Conclusion: &success}}
	return r
}

type gateRun struct {
	ID         int     `json:"id"`
	Name       string  `json:"name"`
	Conclusion *string `json:"conclusion"`
	CreatedAt  string  `json:"created_at"`
	// jobs are the run's jobs; a Tests run without any gets the test case's.
	jobs []gateJob
}

func run(name, conclusion, at string) gateRun {
	r := gateRun{Name: name, CreatedAt: at}
	if conclusion != "" {
		r.Conclusion = &conclusion
	}
	return r
}

// trip is a run of a sandbox workflow whose job is "round-trip (<options>)".
func trip(workflow, options, conclusion, at string) gateRun {
	r := run(workflow, conclusion, at)
	r.jobs = []gateJob{{Name: "round-trip (" + options + ")", Conclusion: r.Conclusion}}
	return r
}

// TestReleaseGate checks which workflow runs on the release commit, and on
// the last commit of the pull request it merged, let a release go ahead.
func TestReleaseGate(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("the release gate's test needs jq")
	}
	var sandboxes []gateRun
	for _, workflow := range []string{"Sandbox (AWS)", "Sandbox (Azure)", "Sandbox (Google Cloud)"} {
		for _, engine := range []string{"terraform", "tofu"} {
			sandboxes = append(sandboxes, trip(workflow, "main, "+engine, "success", "2026-11-10T10:00:00Z"))
		}
	}
	releaseCheck := run("Release check", "success", "2026-11-10T10:00:00Z")
	releaseCheck.jobs = []gateJob{{Name: "snapshot (every target)", Conclusion: releaseCheck.Conclusion}}
	oneTarget := run("Release check", "success", "2026-11-10T11:00:00Z")
	oneTarget.jobs = []gateJob{{Name: "snapshot", Conclusion: oneTarget.Conclusion}}
	// checks are the runs on the release commit that all passed, less the
	// Tests runs, with others added.
	checks := func(others ...gateRun) []gateRun {
		out := []gateRun{run("MegaLinter", "success", "2026-11-10T09:00:00Z"), releaseCheck}
		out = append(out, sandboxes...)
		return append(out, others...)
	}
	const noFullTests = "::error::Tests hasn't passed in full"
	tests := run("Tests", "success", "2026-11-10T09:00:00Z")
	byHand := append([]gateRun{releaseCheck}, sandboxes...)
	passed := append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z"), releaseCheck}, sandboxes...)
	// without is passed less the AWS tofu round trip, with others added.
	without := func(others ...gateRun) []gateRun {
		var out []gateRun
		for _, r := range passed {
			if r.Name != "Sandbox (AWS)" || r.jobs[0].Name != "round-trip (main, tofu)" {
				out = append(out, r)
			}
		}
		return append(out, others...)
	}
	const noAWSTofu = "::error::Sandbox (AWS) has no successful tofu round trip of the main estate on release: run it on main (gh workflow run 'Sandbox (AWS)' --ref main -f estate=main -f engine=tofu) before releasing"
	for _, tt := range []struct {
		name          string
		release, head []gateRun
		// releaseJobs are the jobs of a Tests run without jobs of its own, a
		// successful full run unless set.
		releaseJobs []gateJob
		merged      bool
		status      int
		want        string
	}{
		{
			name:    "everything passed on the release commit",
			release: append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z")}, byHand...),
			want:    "Tests, in full: success on the release commit",
		},
		{
			name:    "MegaLinter passed on the pull request",
			release: append([]gateRun{tests}, byHand...),
			head:    []gateRun{run("MegaLinter", "success", "2026-11-09T09:00:00Z")},
			merged:  true,
			want:    "MegaLinter: none on the release commit, success on the pull request",
		},
		{
			name:    "MegaLinter failed on the release commit, passed on the pull request",
			release: append([]gateRun{tests, run("MegaLinter", "failure", "2026-11-10T09:00:00Z")}, byHand...),
			head:    []gateRun{run("MegaLinter", "success", "2026-11-09T09:00:00Z")},
			merged:  true,
			status:  1,
			want:    "::error::MegaLinter hasn't passed",
		},
		{
			name:    "Tests passed only on the pull request",
			release: checks(),
			head:    []gateRun{tests},
			merged:  true,
			status:  1,
			want:    noFullTests,
		},
		{
			name:    "a nightly run after a full one",
			release: checks(tests, nightly("2026-11-11T03:00:00Z")),
			want:    "Tests, in full: success on the release commit",
		},
		{
			name:    "a nightly run after a failed full one",
			release: checks(tests, run("Tests", "failure", "2026-11-10T11:00:00Z"), nightly("2026-11-11T03:00:00Z")),
			status:  1,
			want:    "Tests, in full: failure on the release commit",
		},
		{
			name:    "partial runs only",
			release: checks(nightly("2026-11-11T03:00:00Z")),
			status:  1,
			want:    noFullTests,
		},
		{
			name:    "a failed Tests run that a later full one passes",
			release: checks(run("Tests", "failure", "2026-11-10T08:00:00Z"), tests),
			want:    "Tests, in full: success on the release commit",
		},
		{
			name:    "a run still going",
			release: checks(tests, run("Tests", "", "2026-11-10T11:00:00Z")),
			status:  1,
			want:    "Tests, in full: pending on the release commit",
		},
		{
			name:    "no Release check on the release commit",
			release: append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z")}, sandboxes...),
			status:  1,
			want:    "::error::Release check hasn't built every target",
		},
		{
			name:    "a Release check of one target only",
			release: append([]gateRun{tests, run("MegaLinter", "success", "2026-11-10T09:00:00Z"), oneTarget}, sandboxes...),
			status:  1,
			want:    "::error::Release check hasn't built every target",
		},
		{
			name:    "a one-target Release check after a full one",
			release: checks(tests, oneTarget),
			want:    "Release check, every target: success on the release commit",
		},
		{
			name:    "a failed Release check",
			release: append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z"), run("Release check", "failure", "2026-11-10T10:00:00Z")}, sandboxes...),
			status:  1,
			want:    "::error::Release check hasn't built every target",
		},
		{
			name:    "a Release check that passed only on the pull request",
			release: append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z")}, sandboxes...),
			head:    []gateRun{releaseCheck},
			merged:  true,
			status:  1,
			want:    "::error::Release check hasn't built every target",
		},
		{
			name:    "a sandbox not run",
			release: append([]gateRun{run("Tests", "success", "2026-11-10T09:00:00Z"), run("MegaLinter", "success", "2026-11-10T09:00:00Z")}, byHand[:5]...),
			status:  1,
			want:    "::error::Sandbox (Google Cloud) has no successful terraform round trip",
		},
		{
			name:   "a sandbox passed only on the pull request",
			head:   passed,
			merged: true,
			status: 1,
			want:   "::error::Sandbox (AWS) has no successful terraform round trip",
		},
		{
			name:    "a sandbox run with one engine only",
			release: without(),
			status:  1,
			want:    noAWSTofu,
		},
		{
			name: "another estate or option doesn't count",
			release: without(
				trip("Sandbox (AWS)", "clusters, tofu", "success", "2026-11-10T11:00:00Z"),
				trip("Sandbox (AWS)", "main, tofu, without import once", "success", "2026-11-10T11:00:00Z"),
				trip("Sandbox (AWS)", "main, tofu, policy documents", "success", "2026-11-10T11:00:00Z"),
			),
			status: 1,
			want:   noAWSTofu,
		},
		{
			name:    "a later round trip still going",
			release: append(without(), trip("Sandbox (AWS)", "main, tofu", "success", "2026-11-10T10:00:00Z"), trip("Sandbox (AWS)", "main, tofu", "", "2026-11-10T11:00:00Z")),
			status:  1,
			want:    "Sandbox (AWS), tofu: pending on the release commit",
		},
		{
			name: "a failed round trip that a later one passes, and a later one of another estate fails",
			release: without(
				trip("Sandbox (AWS)", "main, tofu", "failure", "2026-11-10T09:00:00Z"),
				trip("Sandbox (AWS)", "main, tofu", "success", "2026-11-10T11:00:00Z"),
				trip("Sandbox (AWS)", "data, tofu", "failure", "2026-11-10T12:00:00Z"),
			),
			want: "Sandbox (AWS), tofu: success on the release commit",
		},
		{
			name:        "the e2e jobs were skipped",
			release:     checks(tests),
			releaseJobs: e2eJobs("skipped", "skipped", "skipped"),
			status:      1,
			want:        noFullTests,
		},
		{
			name:        "the e2e jobs of one cloud failed",
			release:     checks(tests),
			releaseJobs: e2eJobs("success", "failure", "success"),
			status:      1,
			want:        noFullTests,
		},
		{
			name:        "the e2e jobs of one cloud never ran",
			release:     checks(tests),
			releaseJobs: e2eJobs("success", "success", ""),
			status:      1,
			want:        noFullTests,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepositoryFixture(t)
			repo.install(releaseGateScript)
			bin := t.TempDir()
			writeJSON := func(name string, v any) {
				t.Helper()
				b, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(bin, name), b, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755); err != nil {
				t.Fatal(err)
			}
			// Each run has an ID of its own, which the fake gh serves its jobs by.
			next := 100
			withID := func(runs []gateRun) []gateRun {
				out := append([]gateRun{}, runs...)
				for i := range out {
					out[i].ID, next = next, next+1
					jobs := out[i].jobs
					if out[i].Name == "Tests" && jobs == nil {
						jobs = tt.releaseJobs
					}
					writeJSON(fmt.Sprintf("jobs-%d.json", out[i].ID), map[string]any{"jobs": jobs})
				}
				return out
			}
			if tt.releaseJobs == nil {
				tt.releaseJobs = e2eJobs("success", "success", "success")
			}
			writeJSON("runs-release.json", map[string]any{"workflow_runs": withID(tt.release)})
			writeJSON("runs-head.json", map[string]any{"workflow_runs": withID(tt.head)})
			pulls := []map[string]any{}
			if tt.merged {
				pulls = append(pulls, map[string]any{"merged_at": "2026-11-09T12:00:00Z", "head": map[string]string{"sha": "head"}})
			}
			writeJSON("pulls.json", pulls)

			env := repo.env
			repo.env = append(append([]string(nil), env...), "GH_REPO=o/r", "SHA=release", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out := repo.runScript(releaseGateScript, tt.status, tt.want)
			repo.env = env
			if tt.status == 0 && strings.Contains(out, "::error::") {
				t.Errorf("passed with errors:\n%s", out)
			}
		})
	}
}
