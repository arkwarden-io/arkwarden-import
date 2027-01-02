// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/hashicorp/terraform-exec/tfexec"
	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// actionFlow is a repository as the template makes it, with a bare
// repository on disk as its remote, and the estate its runs import.
type actionFlow struct {
	ctx                           context.Context
	account                       string
	engineName, execPath, plugins string
	server, remote                string
	fixture                       *appliedFixture
}

const (
	actionFlowRepository = "example/estate"
	// actionFlowSecret is the parameter's value in testdata/aws-action-flow.
	actionFlowSecret = "flow-canary-9c1d44e07b"
)

func newActionFlow(t *testing.T, account string) *actionFlow {
	t.Helper()
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	if endpoint == "" {
		skipUnconfigured(t, "AWS_ENDPOINT_URL is not set; start the emulator in e2e/compose.yaml")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("AWS_ENDPOINT_URL=%s: the test creates resources, so it only runs against a local emulator", endpoint)
	}
	isolateAWSConfig(t)
	t.Setenv("AWS_ACCESS_KEY_ID", account)
	// The S3 client addresses a bucket as <bucket>.<host> for a host that
	// isn't an IP address, which "localhost" may not resolve: S3 alone is
	// reached by the emulator's address.
	if u, err := url.Parse(endpoint); err == nil && u.Hostname() == "localhost" {
		u.Host = "127.0.0.1:" + u.Port()
		t.Setenv("AWS_ENDPOINT_URL_S3", u.String())
	}
	ctx := t.Context()
	cache := t.TempDir()
	engineName, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	f := &actionFlow{ctx: ctx, account: account, engineName: engineName, execPath: execPath, plugins: pluginCacheDir(cache), server: t.TempDir()}
	f.fixture = seedApplied(ctx, t, "aws-action-flow", execPath, f.plugins, tfexec.Var("account="+account))
	// The roots' state bucket, made with the SDK: the provider reads a
	// bucket's tags through a host named after the account, which not every
	// machine resolves.
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"))
	if err != nil {
		t.Fatal(err)
	}
	store := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	if _, err := store.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: awssdk.String("arkwarden-import-e2e-flow-" + account)}); err != nil {
		t.Fatalf("create the state bucket: %v", err)
	}
	f.remote = filepath.Join(f.server, actionFlowRepository+".git")
	gitIn(t, f.server, "init", "--quiet", "--bare", "--initial-branch=main", f.remote)

	seed := f.checkout(t, "")
	writeIn(t, seed, "arkwarden-import.yaml", "version: 1\nbackend:\n  s3:\n    bucket: arkwarden-import-e2e-flow-"+account+"\n    region: us-east-1\n    key_prefix: imported\n")
	f.pushMain(t, seed, "chore: add the configuration")
	return f
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=e2e", "-c", "user.email=e2e@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeIn(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// checkout is a fresh clone of the remote at ref, the default branch without
// one, as actions/checkout leaves a job.
func (f *actionFlow) checkout(t *testing.T, ref string) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "clone", "--quiet", f.remote, ".")
	if ref != "" {
		gitIn(t, dir, "checkout", "--quiet", ref)
	}
	return dir
}

func (f *actionFlow) pushMain(t *testing.T, dir, message string) {
	t.Helper()
	gitIn(t, dir, "add", "--all")
	gitIn(t, dir, "commit", "--quiet", "-m", message)
	gitIn(t, dir, "push", "--quiet", "origin", "HEAD:main")
}

// merge merges the pull request's branch into main, and deletes it.
func (f *actionFlow) merge(t *testing.T, branch string) {
	t.Helper()
	gitIn(t, f.remote, "update-ref", "refs/heads/main", "refs/heads/"+branch)
	gitIn(t, f.remote, "update-ref", "-d", "refs/heads/"+branch)
}

// job is a job of the repository's workflow on a fresh checkout of ref.
func (f *actionFlow) job(t *testing.T, ref string) *actionJob {
	t.Helper()
	j := newActionJob(t,
		"GITHUB_SERVER_URL=file://"+f.server,
		"GITHUB_REPOSITORY="+actionFlowRepository,
	)
	// The runner's files are outside the checkout.
	runner := j.dir
	j.dir = f.checkout(t, ref)
	j.env = append(j.env, "RUNNER_TEMP="+runner,
		"GITHUB_OUTPUT="+filepath.Join(runner, "github-output"),
		"GITHUB_STEP_SUMMARY="+filepath.Join(runner, "summary"))
	j.temp = runner
	return j
}

// pullRequest is what the run would open: the Pull request details step's
// outputs and body.
type pullRequest struct {
	title, branch, commit, body string
	addPaths                    []string
}

// stepOutput returns the value the job's steps last gave the output name.
func stepOutput(t *testing.T, j *actionJob, name string) []string {
	t.Helper()
	var value []string
	lines := strings.Split(readFile(t, filepath.Join(j.temp, "github-output")), "\n")
	for i := 0; i < len(lines); i++ {
		if n, delimiter, ok := strings.Cut(lines[i], "<<"); ok {
			var block []string
			for i++; i < len(lines) && lines[i] != delimiter; i++ {
				block = append(block, lines[i])
			}
			if n == name {
				value = block
			}
		} else if n, v, ok := strings.Cut(lines[i], "="); ok && n == name {
			value = []string{v}
		}
	}
	return value
}

func (f *actionFlow) importRun(t *testing.T, j *actionJob, managedState string) pullRequest {
	t.Helper()
	// As the template's import.yml passes them.
	selection := ""
	if _, err := os.Stat(filepath.Join(j.dir, "selection.yaml")); err == nil {
		selection = "selection.yaml"
	}
	if code := j.run(t, stepNamed(t, "Check the import").Run,
		"PROVIDER=aws", "SERVICES=sqs,sns,ssm", "REGIONS=us-east-1", "SELECTION="+selection, "ENGINE="+f.engineName,
		"CONFIG=arkwarden-import.yaml", "ALLOW_PARTIAL=false", "INCREMENTAL=true", "CHECK_PUBLIC_ACCESS=false",
		"MANAGED_STATE="+managedState, "ARGS=--terraform-path="+f.execPath); code != 0 {
		t.Fatalf("Check the import: exit %d", code)
	}
	if code := j.run(t, stepNamed(t, "Import").Run, "ALLOW_PARTIAL=false"); code != 0 {
		t.Fatalf("Import: exit %d\n%s", code, tail(j.console.String(), 6000))
	}
	return f.details(t, j, "IMPORT=true", "DISCOVER=false", "SELECTION="+selection, "IMPORT_REPORT=out/_reports/report.md")
}

func (f *actionFlow) details(t *testing.T, j *actionJob, env ...string) pullRequest {
	t.Helper()
	env = append([]string{"DRIFT=off", "DRIFT_DECISIONS=", "BRANCH=", "ENVIRONMENT=", "DRIFT_REPORT=", "DIAGRAM_FILE="}, env...)
	if code := j.run(t, stepNamed(t, "Pull request details").Run, env...); code != 0 {
		t.Fatalf("Pull request details: exit %d", code)
	}
	one := func(name string) string { return strings.Join(stepOutput(t, j, name), "\n") }
	return pullRequest{
		title: one("title"), branch: one("branch"), commit: one("commit-message"),
		body: readFile(t, one("body-path")), addPaths: stepOutput(t, j, "add-paths"),
	}
}

// push commits and pushes what the pull request would carry to its branch
// with the Action's commit.sh, and returns what the script said.
func (f *actionFlow) push(t *testing.T, j *actionJob, p pullRequest) string {
	t.Helper()
	before := j.console.Len()
	if code := j.run(t, stepNamed(t, "Commit and push").Run, "TOKEN=not-a-token", "BRANCH="+p.branch,
		"ADD_PATHS="+strings.Join(p.addPaths, "\n"), "COMMIT_MESSAGE="+p.commit); code != 0 {
		t.Fatalf("Commit and push: exit %d\n%s", code, j.console.String()[before:])
	}
	return j.console.String()[before:]
}

// flowStep runs one step of a case as a test of its own, and stops the case
// where it fails, since each step starts from what the one before left.
func flowStep(t *testing.T, name string, step func(t *testing.T)) {
	t.Helper()
	if !t.Run(name, step) {
		t.FailNow()
	}
}

// staged stages the output in the checkout and returns how it differs from
// ref, one "<status>\t<path>" a file, without the run's reports.
func staged(t *testing.T, dir, ref string) []string {
	t.Helper()
	gitIn(t, dir, "add", "--all", "out")
	var changed []string
	for _, line := range strings.Split(gitIn(t, dir, "diff", "--cached", "--name-status", ref, "--", "out"), "\n") {
		if line != "" && !strings.Contains(line, "\tout/_reports/") {
			changed = append(changed, line)
		}
	}
	return changed
}

// TestAWSActionIMP51IdempotentRerun is case IMP-51, the import run again
// through the pull request flow, with the Action's own step scripts and a bare
// repository as the remote: with no cloud change, after the pull request is
// merged, applied and its import blocks deleted, with one new resource, and
// with that pull request still open. The Action opens the pull request with
// peter-evans/create-pull-request, which doesn't run here: its branch is
// pushed with the Action's commit.sh, and what the next run would put on it is
// compared with what it holds.
func TestAWSActionIMP51IdempotentRerun(t *testing.T) {
	const account = "616161616161"
	f := newActionFlow(t, account)
	root := "out/aws/" + account + "/us-east-1"
	const branch = "arkwarden-import/import"
	samePullRequest := func(t *testing.T, p pullRequest) {
		t.Helper()
		if p.branch != branch || p.title != "Import existing resources with arkwarden-import" {
			t.Fatalf("pull request %q on %q, want the first run's, on %s", p.title, p.branch, branch)
		}
	}

	flowStep(t, "first run opens the pull request", func(t *testing.T) {
		j := f.job(t, "")
		p := f.importRun(t, j, "")
		samePullRequest(t, p)
		f.push(t, j, p)
	})

	flowStep(t, "second run with no cloud change leaves the pull request as it is", func(t *testing.T) {
		j := f.job(t, "")
		samePullRequest(t, f.importRun(t, j, ""))
		// Byte for byte, reports too: create-pull-request then pushes nothing.
		gitIn(t, j.dir, "add", "--all", "out")
		if diff := gitIn(t, j.dir, "diff", "--cached", "--stat", "origin/"+branch, "--", "out"); diff != "" {
			t.Errorf("a second run changes what the pull request has:\n%s", diff)
		}
	})

	flowStep(t, "after apply with imports.tf deleted a run adds nothing", func(t *testing.T) {
		f.merge(t, branch)
		applied := f.checkout(t, "")
		dir := filepath.Join(applied, root)
		tf, err := tfrun.New(dir, f.execPath, f.plugins, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		// The emulator's bucket is reached by path, not by a host named after
		// it, which not every machine resolves.
		if err := tf.Init(f.ctx, tfexec.Reconfigure(true), tfexec.BackendConfig("use_path_style=true")); err != nil {
			t.Fatalf("%s: terraform init: %v", dir, err)
		}
		applyRootInit(f.ctx, t, false, dir, f.execPath, f.plugins, nil, tfexec.Var("aws_ssm_parameter_main_value="+actionFlowSecret))
		if err := os.Remove(filepath.Join(dir, rootfile.ImportsFileName)); err != nil {
			t.Fatal(err)
		}
		f.pushMain(t, applied, "chore: apply the imported roots and delete their import blocks")

		j := f.job(t, "")
		p := f.importRun(t, j, "backend")
		samePullRequest(t, p)
		if changed := staged(t, j.dir, "HEAD"); len(changed) != 0 {
			t.Fatalf("with no new resource, the run changes the roots: %q", changed)
		}
		if totals := optionsReport(t, filepath.Join(j.dir, "out")).Totals; totals.Imported != 0 || totals.Failed != 0 {
			t.Errorf("totals %+v, want nothing imported", totals)
		}
		// The reports say what this run did, so they are all a pull request
		// carries; once merged, the next run has nothing to commit.
		f.push(t, j, p)
		f.merge(t, branch)
		again := f.job(t, "")
		said := f.push(t, again, f.importRun(t, again, "backend"))
		if !strings.Contains(said, "the output hasn't changed; nothing to commit or push") {
			t.Errorf("commit.sh after a run that changes nothing:\n%s", said)
		}
		if sha := strings.Join(stepOutput(t, again, "commit-sha"), ""); sha != "" {
			t.Errorf("commit-sha %s, want none", sha)
		}
	})

	// onlyAdds checks that the run in dir adds the queues called names to the
	// roots, beside what ref has, and changes nothing else.
	onlyAdds := func(t *testing.T, dir, ref string, names ...string) {
		t.Helper()
		var changed []string
		for _, line := range staged(t, dir, ref) {
			_, path, _ := strings.Cut(line, "\t")
			if path != root+"/README.md" {
				changed = append(changed, path)
			}
		}
		if want := []string{root + "/imports.tf", root + "/sqs.tf"}; !slices.Equal(changed, want) {
			t.Fatalf("the run changes %q, want %q", changed, want)
		}
		imports := readFile(t, filepath.Join(dir, root, rootfile.ImportsFileName))
		if got := strings.Count(imports, "import {"); got != len(names) {
			t.Errorf("%d import blocks, want %d:\n%s", got, len(names), imports)
		}
		for _, name := range names {
			if !strings.Contains(imports, "/"+name+`"`) {
				t.Errorf("imports.tf doesn't import %s:\n%s", name, imports)
			}
		}
		before := gitIn(t, dir, "show", ref+":"+root+"/sqs.tf")
		if after := readFile(t, filepath.Join(dir, root, "sqs.tf")); !strings.Contains(after, before) {
			t.Errorf("sqs.tf no longer has the blocks it had as they were:\n%s", after)
		}
	}
	const extra, later = "arkwarden-import-e2e-flow-extra", "arkwarden-import-e2e-flow-later"

	flowStep(t, "one new resource is all the next pull request adds", func(t *testing.T) {
		f.fixture.apply(f.ctx, t, tfexec.Var("account="+account), tfexec.Var("extra=true"))
		j := f.job(t, "")
		p := f.importRun(t, j, "backend")
		samePullRequest(t, p)
		onlyAdds(t, j.dir, "HEAD", extra)
		f.push(t, j, p)
	})

	flowStep(t, "run again with the pull request still open uses its branch", func(t *testing.T) {
		j := f.job(t, "")
		samePullRequest(t, f.importRun(t, j, "backend"))
		if changed := staged(t, j.dir, "origin/"+branch); len(changed) != 0 {
			t.Errorf("the run changes the open pull request's roots: %q", changed)
		}

		cfg, err := config.LoadDefaultConfig(f.ctx, config.WithRegion("us-east-1"))
		if err != nil {
			t.Fatal(err)
		}
		createQueue(f.ctx, t, sqs.NewFromConfig(cfg), later)
		j = f.job(t, "")
		samePullRequest(t, f.importRun(t, j, "backend"))
		// On the default branch still, both are new, and the branch's update
		// holds the two.
		onlyAdds(t, j.dir, "HEAD", extra, later)
	})
}

// TestAWSActionIMP49DiscoverThenImport is case IMP-49, the template's path in
// two parts, with the Action's own step scripts: discover opens a pull request
// with the selection file, two resources are unticked there and it is merged,
// and the import's pull request has the rest alone.
func TestAWSActionIMP49DiscoverThenImport(t *testing.T) {
	const account = "626262626262"
	f := newActionFlow(t, account)
	root := "out/aws/" + account + "/us-east-1"
	unticked := []string{"arkwarden-import-e2e-flow-returns", "arkwarden-import-e2e-flow-audit"}
	kept := []string{"arkwarden-import-e2e-flow-orders", "arkwarden-import-e2e-flow-events", "/arkwarden-import-e2e-flow/token"}

	flowStep(t, "discover opens a pull request with the selection file", func(t *testing.T) {
		j := f.job(t, "")
		// As the template's discover.yml passes them.
		if code := j.run(t, stepNamed(t, "Check the discover").Run,
			"PROVIDER=aws", "SERVICES=sqs,sns,ssm", "REGIONS=us-east-1", "SELECTION=selection.yaml",
			"CONFIG=arkwarden-import.yaml", "ALLOW_PARTIAL=false", "CHECK_PUBLIC_ACCESS=false", "ARGS="); code != 0 {
			t.Fatalf("Check the discover: exit %d", code)
		}
		if code := j.run(t, stepNamed(t, "Discover").Run, "ALLOW_PARTIAL=false", "SELECTION=selection.yaml"); code != 0 {
			t.Fatalf("Discover: exit %d\n%s", code, tail(j.console.String(), 6000))
		}
		useYq(t, j, filepath.Join(j.dir, "selection.yaml"))
		p := f.details(t, j, "IMPORT=false", "DISCOVER=true", "SELECTION=selection.yaml", "IMPORT_REPORT=")
		if p.title != "Review the resources arkwarden-import discovered" || p.branch != "arkwarden-import/discover" {
			t.Errorf("pull request %q on %q", p.title, p.branch)
		}
		if !slices.Equal(p.addPaths, []string{"selection.yaml"}) {
			t.Errorf("the pull request adds %q, want the selection file alone", p.addPaths)
		}

		file, err := selection.Load(filepath.Join(j.dir, "selection.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if len(file.Resources) != len(kept)+len(unticked) {
			t.Fatalf("discover listed %d resources: %+v", len(file.Resources), file.Resources)
		}
		counts := map[string]*[3]int{}
		var total [3]int
		for _, r := range file.Resources {
			c := counts[r.Scope]
			if c == nil {
				c = &[3]int{}
				counts[r.Scope] = c
			}
			column := 1
			if r.Include {
				column = 0
			}
			c[column]++
			total[column]++
			if r.New {
				c[2]++
				total[2]++
			}
		}
		rows := []string{"| Scope | Included | Excluded | New |", fmt.Sprintf("| **Total** | %d | %d | %d |", total[0], total[1], total[2])}
		for scope, c := range counts {
			rows = append(rows, fmt.Sprintf("| %s | %d | %d | %d |", scope, c[0], c[1], c[2]))
		}
		for _, row := range rows {
			if !strings.Contains(p.body, row) {
				t.Errorf("the body doesn't have the row %q:\n%s", row, p.body)
			}
		}
		f.push(t, j, p)
		if files := gitIn(t, f.remote, "diff", "--name-only", "main", p.branch); files != "selection.yaml" {
			t.Errorf("the branch changes %q, want selection.yaml alone", files)
		}
	})

	flowStep(t, "two resources are unticked and the pull request merged", func(t *testing.T) {
		review := f.checkout(t, "arkwarden-import/discover")
		path := filepath.Join(review, "selection.yaml")
		file, err := selection.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		removed := 0
		for i, r := range file.Resources {
			if slices.ContainsFunc(unticked, func(name string) bool { return strings.HasSuffix(r.ID, name) }) {
				file.Resources[i].Include = false
				removed++
			}
		}
		if removed != len(unticked) {
			t.Fatalf("unticked %d entries, want %d: %+v", removed, len(unticked), file.Resources)
		}
		if err := file.Save(path); err != nil {
			t.Fatal(err)
		}
		gitIn(t, review, "commit", "--quiet", "--all", "-m", "chore: leave two resources out")
		gitIn(t, review, "push", "--quiet", "origin", "HEAD")
		f.merge(t, "arkwarden-import/discover")
	})

	flowStep(t, "the import pull request has the ticked resources alone", func(t *testing.T) {
		j := f.job(t, "")
		p := f.importRun(t, j, "")
		if p.title != "Import existing resources with arkwarden-import" || p.branch != "arkwarden-import/import" {
			t.Errorf("pull request %q on %q", p.title, p.branch)
		}
		report := readFile(t, filepath.Join(j.dir, "out", "_reports", "report.md"))
		for _, want := range []string{report, "## Secrets to set", "`aws_ssm_parameter_main_value`"} {
			if !strings.Contains(p.body, want) {
				t.Errorf("the body doesn't have %q:\n%s", want, p.body)
			}
		}
		if totals := optionsReport(t, filepath.Join(j.dir, "out")).Totals; totals.Imported != len(kept) || totals.Excluded != len(unticked) {
			t.Errorf("totals %+v, want %d imported and %d excluded", totals, len(kept), len(unticked))
		}
		for _, dir := range generatedDirs(t, filepath.Join(j.dir, "out")) {
			readme := readFile(t, filepath.Join(dir, rootfile.ReadmeFileName))
			for _, row := range []string{"| G1 format | passed |", "| G2 validate | passed |", "| G3 plan | passed |", "| G4 standards | passed |", "| G5 scanners |", "| G6 secrets | passed |"} {
				if !strings.Contains(readme, row) {
					t.Errorf("%s: the README's checks don't have %q:\n%s", dir, row, readme)
				}
			}
		}
		dir := filepath.Join(j.dir, root)
		imports := readFile(t, filepath.Join(dir, rootfile.ImportsFileName))
		for _, name := range kept {
			if !strings.Contains(imports, name) {
				t.Errorf("imports.tf doesn't import %s:\n%s", name, imports)
			}
		}
		for _, name := range unticked {
			if code := imports + configuration(t, dir); strings.Contains(code, name) {
				t.Errorf("the root has %s, which was unticked", name)
			}
		}
		if hits := treeHits(t, filepath.Join(j.dir, "out"), actionFlowSecret); len(hits) > 0 {
			t.Errorf("the output holds the secret in %v", hits)
		}
		f.push(t, j, p)
		files := strings.Split(gitIn(t, f.remote, "ls-tree", "-r", "--name-only", p.branch), "\n")
		for _, want := range []string{"out/_reports/report.md", "out/_reports/report.json", root + "/README.md", root + "/imports.tf"} {
			if !slices.Contains(files, want) {
				t.Errorf("the pull request's branch has no %s: %q", want, files)
			}
		}
	})
}

// useYq puts a yq in the job's path where the machine has none of
// mikefarah's, which GitHub's runners have and the body's table needs: it
// prints the entries of the selection file, as "yq -o=json .resources" does.
func useYq(t *testing.T, j *actionJob, selectionFile string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "yq", "--version").Output(); err == nil && strings.Contains(string(out), "mikefarah") {
		return
	}
	var doc struct {
		Resources []map[string]any `yaml:"resources"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, selectionFile)), &doc); err != nil {
		t.Fatal(err)
	}
	content, err := json.Marshal(doc.Resources)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	writeIn(t, bin, "entries.json", string(content))
	script := "#!/usr/bin/env bash\nif [[ \"$1\" == --version ]]; then echo 'yq (https://github.com/mikefarah/yq/) version v4'; exit 0; fi\ncat '" + filepath.Join(bin, "entries.json") + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "yq"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	j.env = append(j.env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
