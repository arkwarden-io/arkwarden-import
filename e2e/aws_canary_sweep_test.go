// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// canaries are made-up secrets, built at run time so that no source file
// holds one whole.
// short is a password under MinSecretLength, and slash one with a "/" that
// a URL holds.
type canaries struct{ password, ghp, hex40, jwt, short, slash string }

// url is the connection URL that holds slash.
func (c canaries) url() string { return "postgres://app:" + c.slash + "@db.example.com/app" }

func newCanaries(t *testing.T) canaries {
	t.Helper()
	random := func(n int) string {
		b := make([]byte, n)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(b)
	}
	return canaries{
		password: "CANARY-" + random(12),
		ghp:      "gh" + "p_" + random(18),
		hex40:    random(20),
		jwt:      "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + random(16),
		// The "!" keeps it from being part of any digest in the output.
		short: "q!" + random(2)[:3],
		slash: "CANARY/" + random(8),
	}
}

func (c canaries) all() []string { return []string{c.password, c.ghp, c.jwt, c.short, c.slash} }

// awsCanaryServices are the services that list what testdata/aws-canary creates.
var awsCanaryServices = "lambda,ec2_instance,ecs,iam,s3,ssm"

// TestAWSCanarySweep checks, on AWS, that no secret reaches the output, that
// secrets come back as variables a plan fills, the output standard, the
// labels and the output's stability. Fake secrets sit in a Lambda's environment, an
// instance's user data, an ECS container definition, an SSM String parameter
// named db_password and tags; the import runs with --verbose, then verify and
// every export document; no canary may be anywhere in the output tree, the
// two output streams or the documents, and the secrets come back as
// sensitive variables that a secrets.auto.tfvars fills.
func TestAWSCanarySweep(t *testing.T) {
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
	zipPath := filepath.Join(t.TempDir(), "fn.zip")
	writeZip(t, zipPath)
	// tfexec drops TF_VAR_ variables from the environment, so the values go in a
	// tfvars file of the seeding directory.
	seedDir := t.TempDir()
	mainTF, err := os.ReadFile(filepath.Join("testdata", "aws-canary", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	seedVars := "lambda_zip = \"" + zipPath + "\"\ncanary_password = \"" + c.password + "\"\ncanary_ghp = \"" + c.ghp + "\"\ncanary_tag_hex = \"" + c.hex40 + "\"\ncanary_jwt = \"" + c.jwt + "\"\ncanary_short = \"" + c.short + "\"\ncanary_url = \"" + c.url() + "\"\n"
	for name, content := range map[string]string{"main.tf": string(mainTF), "canary.auto.tfvars": seedVars} {
		if err := os.WriteFile(filepath.Join(seedDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	seeder, err := tfrun.New(seedDir, execPath, plugins, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	seeder.SetStdout(os.Stdout)
	seeder.SetStderr(os.Stderr)
	if err := seeder.Init(ctx); err != nil {
		t.Fatalf("seed: init: %v", err)
	}
	if err := seeder.Apply(ctx); err != nil {
		t.Fatalf("seed: apply: %v", err)
	}

	args := func(out string, more ...string) []string {
		return append([]string{
			"import", "aws", "--engine=" + engineName, "--terraform-path=" + execPath,
			"--regions=us-east-1", "--services=" + awsCanaryServices, "--out=" + out,
			"--all", "--allow-partial", "--verbose",
		}, more...)
	}
	out := t.TempDir()
	if keep := os.Getenv("ARKWARDEN_E2E_KEEP"); keep != "" {
		// For looking at the output afterwards: copy it when the test ends.
		t.Cleanup(func() { _ = exec.CommandContext(context.Background(), "cp", "-a", out, keep).Run() })
	}
	res := runImporter(t, nil, args(out)...)
	if res.exit != 0 && res.exit != 3 {
		t.Fatalf("exit %d\n%s", res.exit, tail(res.combined(), 3000))
	}
	t.Logf("exit %d", res.exit)

	// Everything the program printed or wrote.
	streams := map[string]string{"import stdout": res.stdout, "import stderr": res.stderr}
	if v := runImporter(t, nil, "verify", out, "--verbose"); true {
		streams["verify stdout"], streams["verify stderr"] = v.stdout, v.stderr
		t.Logf("verify exit %d", v.exit)
	}
	for _, schema := range []string{"inventory", "run", "gate", "graph", "ocsf-inventory", "ocsf-findings", "drift-summary"} {
		d := runImporter(t, nil, "export", out, "--schema="+schema, "--verbose")
		streams["export "+schema+" stdout"], streams["export "+schema+" stderr"] = d.stdout, d.stderr
		t.Logf("export %s: exit %d, %d bytes", schema, d.exit, len(d.stdout))
	}
	for name, text := range streams {
		for _, secret := range c.all() {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds a canary (%d chars, %.6q...)", name, len(secret), secret)
			}
		}
	}
	// Tags: the hex under `note`: the documented limit ; report where it is.
	for _, secret := range c.all() {
		if hits := treeHits(t, out, secret); len(hits) > 0 {
			t.Errorf("canary %.6q... is in %v", secret, hits)
		}
	}
	if hits := treeHits(t, out, c.hex40); len(hits) > 0 {
		t.Logf("the 40-hex tag under `note` is in %v (the documented limit)", hits)
	}

	// Each secret is a sensitive variable with no default, listed in the README
	// and the report.
	secretVars := sensitiveVariables(t, out)
	if total := 0; true {
		for _, names := range secretVars {
			total += len(names)
		}
		if total < 6 {
			t.Errorf("only %d sensitive variables without a default: %v", total, secretVars)
		}
	}
	if false {
		t.Errorf("only %d sensitive variables without a default: %v", len(secretVars), secretVars)
	}
	reportJSON := readFile(t, filepath.Join(out, "_reports", "report.json"))
	for dir, names := range secretVars {
		readme := readFile(t, filepath.Join(dir, "README.md"))
		for _, n := range names {
			if !strings.Contains(readme, n) {
				t.Errorf("README of %s does not list %s", dir, n)
			}
			if !strings.Contains(reportJSON, n) {
				t.Errorf("report.json does not list %s", n)
			}
		}
	}

	// on this output; on AWS.
	for _, dir := range generatedDirs(t, out) {
		for _, p := range handWrittenProblems(t, dir) {
			t.Errorf("%s", p)
		}
		if diff := engineFmtCheck(t, execPath, dir); diff != "" {
			t.Errorf("%s unformatted:\n%s", dir, diff)
		}
		versions := readFile(t, filepath.Join(dir, "versions.tf"))
		if !regexp.MustCompile(`version\s*=\s*"~> 6\.73\.0`).MatchString(versions) {
			t.Errorf("%s: aws is not held at ~> 6.73.0:\n%s", dir, versions)
		}
		if m := versionsRequired.FindStringSubmatch(versions); m == nil || !strings.Contains(m[1], "< 2.0") {
			t.Errorf("%s: required_version %v", dir, m)
		}
	}

	// labels valid, unique per type, and the same on a second run.
	for _, dir := range generatedDirs(t, out) {
		seen := map[string]bool{}
		for _, b := range configBlocks(t, dir) {
			var key, label string
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				key, label = b.Labels[0]+"."+b.Labels[1], b.Labels[1]
			case b.Type == "module" && len(b.Labels) == 1:
				key, label = "module."+b.Labels[0], b.Labels[0]
			default:
				continue
			}
			if seen[key] {
				t.Errorf("duplicate address %s", key)
			}
			seen[key] = true
			if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`).MatchString(label) {
				t.Errorf("invalid label %q", key)
			}
		}
		t.Logf("addresses in %s: %v", dir, sortedSet(seen))
		imports := readFile(t, filepath.Join(dir, "imports.tf"))
		if strings.HasSuffix(dir, "/global") && !strings.Contains(imports, `id = "canary+a=b,c.d@e-f"`) {
			t.Errorf("the role with + = , . @ in its name is not imported by that name:\n%s", tail(imports, 800))
		}
	}
	again := t.TempDir()
	res2 := runImporter(t, nil, args(again)...)
	if res2.exit != res.exit {
		t.Errorf("second run exit %d, first %d", res2.exit, res.exit)
	}
	first, second := outputFiles(t, out), outputFiles(t, again)
	delete(first, "_reports/verify.json") // only the first run was verified
	for name, content := range first {
		if second[name] != content {
			t.Errorf("%s differs between two imports of the same estate", name)
		}
	}
	if !reflect.DeepEqual(keys(first), keys(second)) {
		t.Errorf("two imports wrote different file sets: %v vs %v", keys(first), keys(second))
	}

	// without the values the plan asks for them; with them in
	// secrets.auto.tfvars it plans clean, and an apply changes no secret.
	values := map[string]string{}
	for dir, names := range secretVars {
		for _, n := range names {
			v, ok := canaryFor(n, c)
			if !ok {
				t.Errorf("no canary for variable %s in %s", n, dir)
				continue
			}
			values[n] = v
		}
	}
	var dir string
	for d := range secretVars {
		dir = d
	}
	if dir == "" {
		t.Fatal("no root with secret variables")
	}
	noValues := exec.CommandContext(t.Context(), execPath, "plan", "-input=false", "-no-color")
	noValues.Dir = dir
	noValues.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+plugins)
	if b, err := noValues.CombinedOutput(); err == nil || !strings.Contains(string(b), "variable") {
		t.Errorf("a plan without the secret values should ask for them (err %v):\n%s", err, tail(string(b), 800))
	} else if hits := strings.Contains(string(b), c.password); hits {
		t.Errorf("the plan output holds a canary")
	}
	var tfvars strings.Builder
	var vars []tfexec.PlanOption
	for _, n := range sortedKeysS(values) {
		quoted, _ := json.Marshal(values[n])
		tfvars.WriteString(n + " = " + string(quoted) + "\n")
		vars = append(vars, tfexec.Var(n+"="+values[n]))
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.auto.tfvars"), []byte(tfvars.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.CommandContext(t.Context(), execPath, "fmt", dir).CombinedOutput(); err != nil {
		t.Fatalf("fmt: %v\n%s", err, b)
	}
	checkNoChanges(ctx, t, dir, execPath, plugins, nil)
	_ = vars
	// verify with the secrets in secrets.auto.tfvars, as docs/output.md says:
	// in a git repository whose .gitignore, the import's own, ignores the
	// file, which isn't committed, the secrets check leaves it alone, and no
	// scanner reads it.
	if b, err := exec.CommandContext(t.Context(), "git", "init", "-q", out).CombinedOutput(); err != nil {
		t.Skipf("git init: %v\n%s", err, b)
	}
	vTfvars := filepath.Join(dir, "secrets.auto.tfvars")
	withFile := runImporter(t, nil, "verify", out, "--engine="+engineName, "--terraform-path="+execPath, "--root="+mustRel(t, out, dir))
	if withFile.exit != 0 {
		t.Errorf("verify with secrets.auto.tfvars in the root exits %d:\n%s", withFile.exit, tail(withFile.combined(), 1500))
	}
	for _, secret := range c.all() {
		if strings.Contains(withFile.combined(), secret) {
			t.Errorf("verify's output holds a canary")
		}
	}
	// Not for another file: the same values in a file git doesn't ignore.
	other := filepath.Join(dir, "other.auto.tfvars")
	if err := os.WriteFile(other, []byte(readFile(t, vTfvars)), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := runImporter(t, nil, "verify", out, "--engine="+engineName, "--terraform-path="+execPath, "--root="+mustRel(t, out, dir)); r.exit != 1 || !strings.Contains(r.combined(), "G6") {
		t.Errorf("verify with the values in other.auto.tfvars: exit %d, want 1 with G6:\n%s", r.exit, tail(r.combined(), 800))
	}
	delRemove(t, other)
	saved := readFile(t, vTfvars)
	delRemove(t, vTfvars)
	rel := mustRel(t, out, dir)
	v := runImporter(t, tfEnvOf(values), "verify", out, "--engine="+engineName, "--terraform-path="+execPath, "--root="+rel)
	if v.exit != 0 {
		t.Errorf("verify with the secrets set exits %d:\n%s", v.exit, tail(v.combined(), 1500))
	}
	for _, secret := range c.all() {
		if strings.Contains(v.combined(), secret) {
			t.Errorf("verify's output holds a canary")
		}
	}
	if hits := treeHits(t, out, c.all()...); len(hits) > 0 && !onlyTfvars(hits) {
		t.Errorf("after verify a canary is in %v", hits)
	}
	if err := os.WriteFile(vTfvars, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	applyRoot(ctx, t, dir, execPath, plugins, nil)
	delRemove(t, filepath.Join(dir, "imports.tf"))
	plan := exec.CommandContext(t.Context(), execPath, "plan", "-detailed-exitcode", "-input=false", "-no-color")
	plan.Dir = dir
	plan.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+plugins)
	if b, err := plan.CombinedOutput(); err != nil {
		t.Errorf("the plan after apply is not zero-change (%v):\n%s", err, tail(string(b), 2500))
	}
}

func delRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func keys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeysS(m map[string]string) []string { return keys(m) }

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// canaryFor is the canary a sensitive variable is for, from its name.
func canaryFor(name string, c canaries) (string, bool) {
	switch {
	case strings.Contains(name, "github_token"):
		return c.ghp, true
	case strings.Contains(name, "description"):
		return c.jwt, true
	case strings.Contains(name, "database_url"):
		return c.url(), true
	case strings.Contains(name, "admin_password"):
		return c.short, true
	case strings.Contains(name, "user_data"):
		// the whole script moves into the variable
		return "#!/bin/bash\nexport DB_PASSWORD='" + c.password + "'\nexport APP_MODE=production\n", true
	case strings.Contains(name, "password") || strings.Contains(name, "container_definitions") || strings.Contains(name, "value"):
		return c.password, true
	}
	return "", false
}

// sensitiveVariables returns, by root, the names of the variables without a
// default that are sensitive.
func sensitiveVariables(t *testing.T, out string) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for _, dir := range generatedDirs(t, out) {
		for _, b := range configBlocks(t, dir) {
			if b.Type != "variable" || len(b.Labels) != 1 {
				continue
			}
			_, hasDefault := b.Body.Attributes["default"]
			sens := false
			if a, ok := b.Body.Attributes["sensitive"]; ok {
				if v, diags := a.Expr.Value(nil); !diags.HasErrors() && v.True() {
					sens = true
				}
			}
			if sens && !hasDefault {
				found[dir] = append(found[dir], b.Labels[0])
			}
		}
	}
	return found
}

func writeZip(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := zip.NewWriter(f)
	fw, err := w.Create("index.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("exports.handler = async () => ({});\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// onlyTfvars reports whether hits are only the secrets.auto.tfvars the test
// wrote itself.
func onlyTfvars(hits []string) bool {
	for _, h := range hits {
		if filepath.Base(h) != "secrets.auto.tfvars" {
			return false
		}
	}
	return true
}

func tfEnvOf(values map[string]string) []string {
	var env []string
	for _, n := range sortedKeysS(values) {
		env = append(env, "TF_VAR_"+n+"="+values[n])
	}
	return env
}

func mustRel(t *testing.T, base, path string) string {
	t.Helper()
	rel, err := filepath.Rel(base, path)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}
