// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/envmerge"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	awsprovider "github.com/arkwarden-io/arkwarden-import/internal/providers/aws"
	azureprovider "github.com/arkwarden-io/arkwarden-import/internal/providers/azure"
	googleprovider "github.com/arkwarden-io/arkwarden-import/internal/providers/google"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func TestStackLayout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ pattern, want string }{
		{envLayout, "{out}/{provider}/{region}/"},
		{"{out}/{env}/{provider}/{account}/{region}/{service}/", "{out}/{provider}/{region}/{service}/"},
		{"{out}/{provider}/{account}-{env}/{region}", "{out}/{provider}/{region}"},
	} {
		if got := stackLayout(tc.pattern); got != tc.want {
			t.Errorf("stackLayout(%q) = %q, want %q", tc.pattern, got, tc.want)
		}
	}
}

func TestMergeRefusal(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	stack := filepath.Join(out, "aws", "eu-west-2")
	dev := mergeMember{env: "dev", dir: filepath.Join(out, "envs", "dev", "aws", "111111111111", "eu-west-2")}
	prod := mergeMember{env: "prod", dir: filepath.Join(out, "envs", "prod", "aws", "222222222222", "eu-west-2")}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, false); reason != "" {
		t.Errorf("refused: %s", reason)
	}
	other := mergeMember{env: "prod", dir: filepath.Join(out, "envs", "prod", "aws", "333333333333", "eu-west-2")}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, prod, other}, false); !strings.Contains(reason, "prod has 2 roots") {
		t.Errorf("two roots of prod: %q", reason)
	}
	nested := mergeMember{env: "prod", dir: filepath.Join(stack, "prod")}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, nested}, false); !strings.Contains(reason, "in the merged root's directory") {
		t.Errorf("a root in the merged root's directory: %q", reason)
	}
	if err := os.MkdirAll(stack, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stack, "main.tf"), []byte("# hand-written\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, false); !strings.Contains(reason, "no merge by arkwarden-import wrote") {
		t.Errorf("a directory with configuration of its own: %q", reason)
	}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, true); reason != "" {
		t.Errorf("a merged root told from its files: %q", reason)
	}
	if err := mergeCheckpoints.write(out, stack, mergeCheckpoint{Fingerprint: "x"}); err != nil {
		t.Fatal(err)
	}
	if reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, false); reason != "" {
		t.Errorf("a merged root an earlier merge wrote: %q", reason)
	}
	// A checkpoint that can't be read isn't taken for none, even for a
	// merged root told from its files.
	if err := os.WriteFile(mergeCheckpoints.path(out, stack), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, adopted := range []bool{false, true} {
		if reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, adopted); !strings.Contains(reason, "merge checkpoint can't be read") || !strings.Contains(reason, mergeCheckpoints.path(out, stack)) {
			t.Errorf("a corrupt checkpoint, adopted %v: %q", adopted, reason)
		}
	}
}

// A root with local state isn't merged: merging would set it aside, and
// its state would stay where no root is.
func TestMergeRefusalOfLocalState(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"terraform.tfstate", "terraform.tfstate.backup", "terraform.tfstate.d"} {
		t.Run(name, func(t *testing.T) {
			out := t.TempDir()
			stack := filepath.Join(out, "aws", "eu-west-2")
			dev := mergeMember{env: "dev", dir: filepath.Join(out, "envs", "dev", "aws", "111111111111", "eu-west-2")}
			prod := mergeMember{env: "prod", dir: filepath.Join(out, "envs", "prod", "aws", "222222222222", "eu-west-2")}
			writeRootFiles(t, dev.dir, map[string]string{"sqs.tf": "# queues\n"})
			if name == "terraform.tfstate.d" {
				writeRootFiles(t, filepath.Join(prod.dir, name, "prod"), map[string]string{"terraform.tfstate": "{}"})
			} else {
				writeRootFiles(t, prod.dir, map[string]string{name: "{}"})
			}

			reason := mergeRefusal(out, stack, []mergeMember{dev, prod}, false)

			for _, want := range []string{"envs/prod/aws/222222222222/eu-west-2 has local state (" + name + ")", "migrate it to a backend first"} {
				if !strings.Contains(reason, want) {
					t.Errorf("reason %q misses %q", reason, want)
				}
			}
		})
	}
}

// With --cfn-stack, only the roots their stack's merge is to take are
// marked merging, and take no stack template: not those of a stack with
// one environment in the import, unless it merged before, nor those
// mergeRefusal refuses.
func TestMarkMerging(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	stack := filepath.Join(out, "aws", "eu-west-2")
	devDir := filepath.Join(out, "envs", "dev", "aws", "eu-west-2")
	prodDir := filepath.Join(out, "envs", "prod", "aws", "eu-west-2")
	options := Options{Out: out, MergeEnvironments: true, ProviderScope: fakeScope{stacks: true}}
	calls := func(envs ...string) []*listedCall {
		c := &listedCall{places: map[string]memberPlace{}}
		for _, env := range envs {
			c.places[filepath.Join(out, "envs", env, "aws", "eu-west-2")] = memberPlace{env: env, stack: stack}
		}
		return []*listedCall{c, nil}
	}

	both := calls("dev", "prod")
	if err := markMerging(options, both); err != nil {
		t.Fatal(err)
	}
	if !both[0].merging[devDir] || !both[0].merging[prodDir] {
		t.Errorf("dev and prod: merging = %v", both[0].merging)
	}

	// Only prod in scope: the stack doesn't merge, and its root keeps the
	// template.
	prod := calls("prod")
	if err := markMerging(options, prod); err != nil {
		t.Fatal(err)
	}
	if len(prod[0].merging) != 0 {
		t.Errorf("prod alone: merging = %v", prod[0].merging)
	}

	// Without --cfn-stack, or --merge-environments, nothing asks.
	for _, o := range []Options{{Out: out, MergeEnvironments: true}, {Out: out, ProviderScope: fakeScope{stacks: true}}} {
		cs := calls("dev", "prod")
		if err := markMerging(o, cs); err != nil {
			t.Fatal(err)
		}
		if len(cs[0].merging) != 0 {
			t.Errorf("%+v: merging = %v", o, cs[0].merging)
		}
	}

	// A directory with configuration no merge wrote: refused.
	writeRootFiles(t, stack, map[string]string{"main.tf": "# hand-written\n"})
	refused := calls("dev", "prod")
	if err := markMerging(options, refused); err != nil {
		t.Fatal(err)
	}
	if len(refused[0].merging) != 0 {
		t.Errorf("refused: merging = %v", refused[0].merging)
	}

	// Merged before with dev: prod alone merges again with it.
	if err := mergeCheckpoints.write(out, stack, mergeCheckpoint{Fingerprint: "x", Merge: report.Merge{Merged: true, Environments: []string{"dev", "prod"}}}); err != nil {
		t.Fatal(err)
	}
	again := calls("prod")
	if err := markMerging(options, again); err != nil {
		t.Fatal(err)
	}
	if !again[0].merging[prodDir] {
		t.Errorf("merged before: merging = %v", again[0].merging)
	}
}

func TestCopyAndRemoveRoot(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	dir := filepath.Join(out, "envs", "dev", "aws", "111111111111", "eu-west-2")
	if err := os.MkdirAll(filepath.Join(dir, ".terraform", "providers"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sqs.tf", "imports.tf", ".terraform.lock.hcl", "README.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	premerge := premergeDir(out, dir)
	if want := filepath.Join(out, CheckpointDir, "premerge", "envs", "dev", "aws", "111111111111", "eu-west-2"); premerge != want {
		t.Errorf("premergeDir: %s, want %s", premerge, want)
	}
	if err := copyRoot(dir, premerge); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"sqs.tf", "imports.tf", ".terraform.lock.hcl", "README.md"} {
		if _, err := os.Stat(filepath.Join(premerge, name)); err != nil {
			t.Errorf("%s isn't copied: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(premerge, ".terraform")); err == nil {
		t.Errorf("Terraform's working directory is copied")
	}
	if err := os.MkdirAll(filepath.Join(out, "envs", "prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := removeRoot(out, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "envs", "dev")); err == nil {
		t.Errorf("the empty directories above the root are left")
	}
	if _, err := os.Stat(filepath.Join(out, "envs", "prod")); err != nil {
		t.Errorf("another environment's directory is removed: %v", err)
	}
}

// Setting a root aside, and removing it, leave its local state where it
// is: never copied, never removed.
func TestCopyAndRemoveRootLeaveLocalState(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	dir := filepath.Join(out, "envs", "dev", "aws", "111111111111", "eu-west-2")
	writeRootFiles(t, dir, map[string]string{"sqs.tf": "# queues\n", "terraform.tfstate": "state", "terraform.tfstate.backup": "backup"})
	writeRootFiles(t, filepath.Join(dir, "terraform.tfstate.d", "dev"), map[string]string{"terraform.tfstate": "dev"})
	premerge := premergeDir(out, dir)
	if err := copyRoot(dir, premerge); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"terraform.tfstate", "terraform.tfstate.backup", "terraform.tfstate.d"} {
		if _, err := os.Stat(filepath.Join(premerge, name)); err == nil {
			t.Errorf("%s is copied", name)
		}
	}
	if err := removeRoot(out, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sqs.tf")); err == nil {
		t.Errorf("sqs.tf isn't removed")
	}
	for name, want := range map[string]string{"terraform.tfstate": "state", "terraform.tfstate.backup": "backup", filepath.Join("terraform.tfstate.d", "dev", "terraform.tfstate"): "dev"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}
	// Restored from its copy, as --incremental and a merge without it do,
	// the root keeps the state it was applied with.
	writeRootFiles(t, dir, map[string]string{"stray.tf": "# left by the merge\n"})
	if err := copyRoot(premerge, dir); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "sqs.tf")); err != nil || string(got) != "# queues\n" {
		t.Errorf("sqs.tf isn't restored: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stray.tf")); err == nil {
		t.Errorf("stray.tf isn't removed on restore")
	}
	for name, want := range map[string]string{"terraform.tfstate": "state", "terraform.tfstate.backup": "backup", filepath.Join("terraform.tfstate.d", "dev", "terraform.tfstate"): "dev"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("after the restore, %s: %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestRecordMerge(t *testing.T) {
	t.Parallel()
	p := newTestPhase("out", nil)
	p.report.Directories = []report.Directory{{Path: "envs/dev/aws/111111111111/eu-west-2"}, {Path: "envs/prod/aws/222222222222/eu-west-2"}, {Path: "aws/333333333333/eu-west-2"}}
	members := []mergeMember{{env: "dev", dir: filepath.Join("out", "envs", "dev", "aws", "111111111111", "eu-west-2")}, {env: "prod", dir: filepath.Join("out", "envs", "prod", "aws", "222222222222", "eu-west-2")}}
	p.recordMerge(report.Merge{Path: "aws/eu-west-2", Merged: true}, members)
	for i, want := range []string{"aws/eu-west-2", "aws/eu-west-2", ""} {
		if got := p.report.Directories[i].MergedInto; got != want {
			t.Errorf("%s: merged into %q, want %q", p.report.Directories[i].Path, got, want)
		}
	}
	if len(p.report.Merges) != 1 {
		t.Errorf("merges: %+v", p.report.Merges)
	}
}

// The merge's plans as each environment count with the plans of its
// member's directory.
func TestRecordMergePlans(t *testing.T) {
	t.Parallel()
	p := newTestPhase("out", nil)
	p.report.Directories = []report.Directory{{Path: "envs/dev/aws", Plans: []report.Plans{{Step: "generate", Plans: 1}}}, {Path: "envs/prod/aws"}}
	members := []mergeMember{{env: "dev", dir: filepath.Join("out", "envs", "dev", "aws")}, {env: "prod", dir: filepath.Join("out", "envs", "prod", "aws")}}
	s := &stackMerge{phase: p, out: "out", members: members}
	s.recordPlans(&envmerge.MergeResult{Plans: [][]tfrun.StepPlans{{{Step: envmerge.StepMerge, Plans: 2, Shows: 2}}, nil}})
	s.recordPlans(nil)
	if got, want := p.report.Directories[0].Plans, []report.Plans{{Step: "generate", Plans: 1}, {Step: "merge", Plans: 2, Shows: 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("dev: %+v, want %+v", got, want)
	}
	if got := p.report.Directories[1].Plans; len(got) != 0 {
		t.Errorf("prod: %+v, want none", got)
	}
}

// A merged root's findings are each environment's, about the resources
// it imports by their addresses in the merged root; a merge that didn't
// happen has none, as its root is gone.
func TestFillMergeFindings(t *testing.T) {
	t.Parallel()
	checks := gate.Gate{{Name: gate.CheckScanners, Passed: true, Findings: []gate.Finding{
		{Scanner: "conftest", Rule: "s3", Severity: "failure", Location: "main.tf", Message: "logs has no owner tag", Resource: "aws_s3_bucket.logs"},
	}}}
	result := &envmerge.MergeResult{Environments: []envmerge.MergedEnvironment{
		{Env: "dev", Gate: checks, Imports: map[string]string{"aws_s3_bucket.logs": "acme-dev-logs"}},
		{Env: "prod", Gate: checks, Imports: map[string]string{"module.logs.aws_s3_bucket.this": "acme-prod-logs"}},
	}}
	merge := report.Merge{Path: "aws/eu-west-2"}
	fillMerge(&merge, result)
	want := []report.Finding{
		{Root: "aws/eu-west-2", Environment: "dev", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "acme-dev-logs", Scanner: "conftest", Rule: "s3", Severity: "failure", Location: "main.tf", Message: "logs has no owner tag"},
		{Root: "aws/eu-west-2", Environment: "prod", Address: "aws_s3_bucket.logs", Scanner: "conftest", Rule: "s3", Severity: "failure", Location: "main.tf", Message: "logs has no owner tag"},
	}
	if !reflect.DeepEqual(merge.Findings, want) {
		t.Errorf("got %+v,\nwant %+v", merge.Findings, want)
	}
	result.Reason = "too different"
	refused := report.Merge{Path: "aws/eu-west-2"}
	fillMerge(&refused, result)
	if refused.Findings != nil {
		t.Errorf("a merge that didn't happen: got %+v", refused.Findings)
	}
}

// A merged root's README titles the scope by its noun, and reads the
// rest of the provider's Merge as it is.
func TestMergeProfile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		provider harvest.Provider
		title    string
	}{
		{&awsprovider.Provider{}, "Account"},
		{&azureprovider.Provider{}, "Subscription"},
		{&googleprovider.Provider{}, "Project"},
	} {
		got := mergeProfile(tc.provider.Profile())
		merge := tc.provider.Profile().Merge
		if got.ScopeTitle != tc.title || got.ScopeExpr != merge.ScopeExpr || got.RegionExpr != merge.RegionExpr || got.RegionTitle != merge.RegionTitle {
			t.Errorf("%s: %+v", tc.provider.Name(), got)
		}
	}
}

// The roots of regions the configuration file puts in one stack get the
// same merged root, the stack region's, from the call of each; without a
// mapping, or for an environment it doesn't name, the directory is the
// call's own region's.
func TestMappedStackDirs(t *testing.T) {
	t.Parallel()
	const out = "/out"
	envOf := func(r harvest.Resource) string { return r.RawName }
	res := func(env string) harvest.Resource { return harvest.Record("q-1", env, "aws_sqs_queue", "aws", nil) }
	regions := config.StackRegions{"aws": {"eu-west-2": {"dev": "eu-west-1"}}}
	for _, tc := range []struct {
		name, pattern, region, env string
		regions                    config.StackRegions
		want                       string
	}{
		{"dev's region joins the stack", "{out}/{provider}/{region}/", "eu-west-1", "dev", regions, "/out/aws/eu-west-2"},
		{"the stack's own region", "{out}/{provider}/{region}/", "eu-west-2", "prod", regions, "/out/aws/eu-west-2"},
		{"another environment in dev's region", "{out}/{provider}/{region}/", "eu-west-1", "prod", regions, "/out/aws/eu-west-1"},
		{"with the service", "{out}/{provider}/{region}/{service}/", "eu-west-1", "dev", regions, "/out/aws/eu-west-2/sqs"},
		{"the global root", "{out}/{provider}/{region}/", "global", "dev", regions, "/out/aws/global"},
		{"no mapping", "{out}/{provider}/{region}/", "eu-west-1", "dev", nil, "/out/aws/eu-west-1"},
		{"a mapping of another provider", "{out}/{provider}/{region}/", "eu-west-1", "dev", config.StackRegions{"azure": {"eu-west-2": {"dev": "eu-west-1"}}}, "/out/aws/eu-west-1"},
		{"a layout without a region", "{out}/{provider}/", "eu-west-1", "dev", regions, "/out/aws"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			own := layoutDirs(strings.ReplaceAll(tc.pattern, "{region}", tc.region), out, "aws", envOf)
			got := mappedStackDirs(tc.regions, "aws", tc.region, tc.pattern, out, "aws", envOf, own)("sqs", res(tc.env))
			if want := filepath.FromSlash(tc.want); got != want {
				t.Errorf("= %s, want %s", got, want)
			}
		})
	}
}

// The roots of dev in eu-west-1 and of prod in eu-west-2, put in one
// stack by the configuration file, are two members of the stack
// <out>/aws/eu-west-2, each in the root of its own region and account.
func TestMergePlacesOfMappedRegions(t *testing.T) {
	t.Parallel()
	const out = "/out"
	regions := config.StackRegions{"aws": {"eu-west-2": {"dev": "eu-west-1"}}}
	envOf := func(r harvest.Resource) string { return r.RawName }
	places := map[string]memberPlace{}
	for _, call := range []struct{ env, account, region string }{{"dev", "111111111111", "eu-west-1"}, {"prod", "222222222222", "eu-west-2"}} {
		pattern := stackLayout(envLayout)
		layout := strings.NewReplacer("{account}", call.account, "{region}", call.region).Replace(envLayout)
		dirOf := layoutDirs(layout, out, "aws", envOf)
		stackOf := mappedStackDirs(regions, "aws", call.region, pattern, out, "aws", envOf, layoutDirs(strings.ReplaceAll(pattern, "{region}", call.region), out, "aws", envOf))
		r := harvest.Record("q-1", call.env, "aws_sqs_queue", "aws", nil)
		dir := dirOf("sqs", r)
		for dir, place := range mergePlaces(map[string][]harvest.Resource{"sqs": {r}}, envOf, dirOf, stackOf, nil, map[string][]rootfile.Import{dir: nil}) {
			places[dir] = place
		}
	}
	want := map[string]memberPlace{
		filepath.FromSlash("/out/envs/dev/aws/111111111111/eu-west-1"):  {env: "dev", stack: filepath.FromSlash("/out/aws/eu-west-2")},
		filepath.FromSlash("/out/envs/prod/aws/222222222222/eu-west-2"): {env: "prod", stack: filepath.FromSlash("/out/aws/eu-west-2")},
	}
	if !reflect.DeepEqual(places, want) {
		t.Errorf("places = %v, want %v", places, want)
	}
}

// An environment with resources in both regions of a stack still merges:
// the root of the region stack_regions names is the environment's in the
// stack, and its root of the stack's own region keeps a root of its own,
// as the report's warning says.
func TestMergePlacesOfAnEnvironmentInBothRegions(t *testing.T) {
	t.Parallel()
	const out = "/out"
	regions := config.StackRegions{"aws": {"eu-west-2": {"dev": "eu-west-1"}}}
	envOf := func(r harvest.Resource) string { return r.RawName }
	stackDir := filepath.FromSlash("/out/aws/eu-west-2")
	var members []mergeMember
	var warnings []string
	for _, call := range []struct{ env, account, region string }{{"dev", "111111111111", "eu-west-1"}, {"dev", "111111111111", "eu-west-2"}, {"prod", "222222222222", "eu-west-2"}} {
		pattern := stackLayout(envLayout)
		dirOf := layoutDirs(strings.NewReplacer("{account}", call.account, "{region}", call.region).Replace(envLayout), out, "aws", envOf)
		stackOf := mappedStackDirs(regions, "aws", call.region, pattern, out, "aws", envOf, layoutDirs(strings.ReplaceAll(pattern, "{region}", call.region), out, "aws", envOf))
		r := harvest.Record("q-1", call.env, "aws_sqs_queue", "aws", nil)
		places := mergePlaces(map[string][]harvest.Resource{"sqs": {r}}, envOf, dirOf, stackOf, nil, map[string][]rootfile.Import{dirOf("sqs", r): nil})
		warnings = append(warnings, takeApart(regions, "aws", call.region, out, places)...)
		for dir, p := range places {
			members = append(members, mergeMember{dir: dir, stack: p.stack, env: p.env, region: call.region})
		}
	}
	if reason := mergeRefusal(t.TempDir(), stackDir, members, false); reason != "" {
		t.Errorf("refused: %s", reason)
	}
	var roots []string
	for _, m := range members {
		if m.stack == stackDir {
			roots = append(roots, m.env+" "+m.region)
		}
	}
	if want := []string{"dev eu-west-1", "prod eu-west-2"}; !reflect.DeepEqual(roots, want) {
		t.Errorf("the stack's roots = %v, want %v", roots, want)
	}
	want := []string{"envs/dev/aws/111111111111/eu-west-2 keeps a root of its own: stack_regions names eu-west-1 as dev's region in the stack of eu-west-2, and a stack takes one root of each environment. To merge this root instead, take dev out of that stack_regions entry."}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings = %q, want %q", warnings, want)
	}
}
