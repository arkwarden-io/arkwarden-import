// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

const twoBuckets = `resource "aws_iam_policy" "read" {
  policy = aws_s3_bucket.logs.arn
}

resource "aws_s3_bucket" "logs" {
  bucket = "logs"
  tags   = local.tags
}

resource "aws_s3_bucket" "state" {
  bucket = "state"
  tags   = local.tags
}

resource "aws_s3_bucket_versioning" "logs" {
  bucket = aws_s3_bucket.logs.bucket
  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_versioning" "state" {
  bucket = aws_s3_bucket.state.bucket
  versioning_configuration {
    status = "Enabled"
  }
}
`

var bucketSchemas = &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{
	"registry.terraform.io/hashicorp/aws": {ResourceSchemas: map[string]*tfjson.Schema{
		"aws_s3_bucket": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
			"id": {AttributeType: cty.String}, "arn": {AttributeType: cty.String},
			"bucket": {AttributeType: cty.String}, "tags": {AttributeType: cty.Map(cty.String)},
		}}},
		"aws_s3_bucket_versioning": {Block: &tfjson.SchemaBlock{
			Attributes:   map[string]*tfjson.SchemaAttribute{"id": {AttributeType: cty.String}, "bucket": {AttributeType: cty.String}},
			NestedBlocks: map[string]*tfjson.SchemaBlockType{"versioning_configuration": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"status": {AttributeType: cty.String}}}}},
		}},
		"aws_iam_policy": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"policy": {AttributeType: cty.String}}}},
	}},
}}

// moduleRoot writes a root with generated and its imports, and returns the
// root and the modules directory next to it.
func moduleRoot(t *testing.T, generated string) (string, string) {
	t.Helper()
	out := t.TempDir()
	dir := filepath.Join(out, "aws", "123", "eu-west-2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := writeConfig(t, dir, rootfile.GeneratedFileName, generated)
	var imports []rootfile.Import
	for _, r := range f.Resources() {
		typ, name, _ := strings.Cut(r.Address, ".")
		imports = append(imports, rootfile.Import{Type: typ, Name: name, ID: name})
	}
	content, err := rootfile.ImportsFile(imports)
	if err != nil {
		t.Fatal(err)
	}
	writeConfig(t, dir, rootfile.ImportsFileName, string(content))
	writeConfig(t, dir, rootfile.VersionsFileName, string(rootfile.VersionsFile(">= 1.16, < 2.0", rootfile.Provider{Name: "aws", Source: "hashicorp/aws", Version: "~> 6.14"})))
	return dir, filepath.Join(out, hclfile.ModulesDirName)
}

func TestModularize(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)

	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("want one module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	module := created[0]
	if !strings.HasPrefix(filepath.Base(module), "s3_bucket_") {
		t.Errorf("module named %s", filepath.Base(module))
	}
	main := readFile(t, module, "main.tf")
	for _, want := range []string{
		`resource "aws_s3_bucket" "this" {`,
		"bucket = var.bucket",
		"tags   = var.tags",
		`resource "aws_s3_bucket_versioning" "versioning" {`,
		"bucket = aws_s3_bucket.this.bucket",
		`status = "Enabled"`,
	} {
		if !strings.Contains(main, want) {
			t.Errorf("main.tf misses %q:\n%s", want, main)
		}
	}
	variables := readFile(t, module, "variables.tf")
	for _, want := range []string{`variable "bucket" {`, "type        = string", `variable "tags" {`, "type        = map(string)"} {
		if !strings.Contains(variables, want) {
			t.Errorf("variables.tf misses %q:\n%s", want, variables)
		}
	}
	versions := squashed(readFile(t, module, rootfile.VersionsFileName))
	for _, want := range []string{`required_version = ">= 1.16"`, `source = "hashicorp/aws"`, `version = ">= 6.14"`} {
		if !strings.Contains(versions, want) {
			t.Errorf("versions.tf misses %q:\n%s", want, versions)
		}
	}
	outputs := readFile(t, module, "outputs.tf")
	for _, want := range []string{`output "arn" {`, "value       = aws_s3_bucket.this.arn", `output "versioning_id" {`} {
		if !strings.Contains(outputs, want) {
			t.Errorf("outputs.tf misses %q:\n%s", want, outputs)
		}
	}

	root := readFile(t, dir, rootfile.GeneratedFileName)
	source := "../../../" + hclfile.ModulesDirName + "/" + filepath.Base(module)
	for _, want := range []string{
		`module "logs" {`,
		`source = "` + source + `"`,
		`bucket = "logs"`,
		"tags   = local.tags",
		`module "state" {`,
		// A reference from outside uses the module's output.
		"policy = module.logs.arn",
	} {
		if !strings.Contains(root, want) {
			t.Errorf("generated.tf misses %q:\n%s", want, root)
		}
	}
	if strings.Contains(root, `resource "aws_s3_bucket"`) {
		t.Errorf("clustered resources left in the root:\n%s", root)
	}
	imports := readFile(t, dir, rootfile.ImportsFileName)
	for _, want := range []string{"to = module.logs.aws_s3_bucket.this", "to = module.state.aws_s3_bucket_versioning.versioning", "to = aws_iam_policy.read"} {
		if !strings.Contains(imports, want) {
			t.Errorf("imports.tf misses %q:\n%s", want, imports)
		}
	}
}

// A shape that occurs once gets no module: it would add nothing.
func TestModularizeNeedsRepeatedShapes(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, `resource "aws_s3_bucket" "logs" {
  bucket = "logs"
}

resource "aws_s3_bucket_versioning" "logs" {
  bucket = aws_s3_bucket.logs.bucket
}
`)

	ws := rootWorkspace(t, dir)
	if _, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false); err != nil || changed {
		t.Errorf("want no change, got changed=%v err=%v", changed, err)
	}
	flushed(t, ws)
}

// A value that differs between clusters and refers inside them can't be a
// variable: the clusters keep their resources.
func TestModularizeDeclines(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, strings.Replace(strings.Replace(twoBuckets,
		"bucket = aws_s3_bucket.logs.bucket", `bucket = "${aws_s3_bucket.logs.bucket}-a"`, 1),
		"bucket = aws_s3_bucket.state.bucket", `bucket = "${aws_s3_bucket.state.bucket}-b"`, 1))

	ws := rootWorkspace(t, dir)
	if _, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false); err != nil || changed {
		t.Errorf("want no change, got changed=%v err=%v", changed, err)
	}
	flushed(t, ws)
}

func TestLiftModulesUndoesWhenThePlanChanges(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	tf := &fakeTerraform{dir: dir, schemas: bucketSchemas, plans: []fakePlan{{summary: tfrun.ChangeSummary{Change: 1}}}}

	kept, err := settleLocalModules(t, tf, dir, modulesDir, Baseline{})
	if err != nil || kept {
		t.Fatalf("want the modules undone, got kept=%v err=%v", kept, err)
	}

	if got := readFile(t, dir, rootfile.GeneratedFileName); got != twoBuckets {
		t.Errorf("generated.tf not restored:\n%s", got)
	}
	if entries, _ := os.ReadDir(modulesDir); len(entries) != 0 {
		t.Errorf("module left behind: %v", entries)
	}
}

func TestLiftModulesKeeps(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	tf := &fakeTerraform{dir: dir, schemas: bucketSchemas}

	kept, err := settleLocalModules(t, tf, dir, modulesDir, Baseline{})
	if err != nil || !kept {
		t.Fatalf("want the modules kept, got kept=%v err=%v", kept, err)
	}
	if strings.Join(tf.calls, ",") != "schema,init,plan,show" {
		t.Errorf("calls: got %v, want [schema init plan show]", tf.calls)
	}
}

// A child that refers to two parents of the same type goes to the first by
// address, whatever order its attributes come in.
func TestFindClustersPicksTheFirstParentByAddress(t *testing.T) {
	t.Parallel()
	f := writeConfig(t, t.TempDir(), rootfile.GeneratedFileName, `resource "aws_security_group" "b" {
  name = "b"
}

resource "aws_security_group" "a" {
  name = "a"
}

resource "aws_security_group_rule" "ab" {
  security_group_id        = aws_security_group.b.id
  source_security_group_id = aws_security_group.a.id
  type                     = "ingress"
}
`)

	for i := 0; i < 20; i++ {
		clusters := findClusters(f)
		if len(clusters) != 1 || clusters[0].members[0].Address != "aws_security_group.a" || len(clusters[0].members) != 2 {
			t.Fatalf("want the rule clustered with aws_security_group.a, got %+v", clusters)
		}
	}
	if got := referencedAddresses(f.Resources()[2].Syntax.Body); strings.Join(got, ",") != "aws_security_group.a,aws_security_group.b" {
		t.Errorf("referencedAddresses: got %v", got)
	}
}

// An input fed by a secret variable is sensitive in the module too.
func TestModularizeMarksSecretInputsSensitive(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, strings.Replace(strings.Replace(twoBuckets,
		"bucket = \"logs\"\n", "bucket = \"logs\"\n  key    = var.aws_s3_bucket_logs_key\n", 1),
		"bucket = \"state\"\n", "bucket = \"state\"\n  key    = var.aws_s3_bucket_state_key\n", 1))

	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("want one module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	variables := squashed(readFile(t, created[0], "variables.tf"))
	if !strings.Contains(variables, `variable "key" { description = "The key of the module's aws_s3_bucket." type = any sensitive = true }`) {
		t.Errorf("variables.tf misses the sensitive variable:\n%s", variables)
	}
	if strings.Count(variables, "sensitive") != 1 {
		t.Errorf("want only key sensitive:\n%s", variables)
	}
	if main := readFile(t, created[0], "main.tf"); !strings.Contains(main, "key    = var.key") {
		t.Errorf("main.tf:\n%s", main)
	}
	if root := readFile(t, dir, rootfile.GeneratedFileName); !strings.Contains(root, "key    = var.aws_s3_bucket_logs_key") {
		t.Errorf("generated.tf doesn't pass the secret:\n%s", root)
	}
}

// Roots imported in parallel share the modules directory: one root's undo
// leaves a module another calls, and the last user's undo removes it.
func TestModuleRefsKeepSharedModules(t *testing.T) {
	t.Parallel()
	modulesDir := t.TempDir()
	path := filepath.Join(modulesDir, "bucket_1a2b3c4d")
	write := func(at string) error { return os.WriteFile(filepath.Join(at, "main.tf"), []byte("# module\n"), 0o644) }
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	var refs ModuleRefs

	if wrote, err := refs.Hold(a, path, write); err != nil || !wrote {
		t.Fatalf("a: wrote %v, %v", wrote, err)
	}
	if wrote, err := refs.Hold(b, path, write); err != nil || wrote {
		t.Fatalf("b: wrote %v, %v; want it reused", wrote, err)
	}
	if err := refs.Release(a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "main.tf")); err != nil {
		t.Fatalf("a's undo removed the module b calls: %v", err)
	}
	if err := refs.Release(b); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the module outlived its last user: %v", err)
	}
}

// A module is reused only when its variables and outputs match too.
func TestModuleNameCoversVariablesAndOutputs(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	ws := rootWorkspace(t, dir)
	created, _, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || len(created) != 1 {
		t.Fatalf("got created=%v err=%v", created, err)
	}
	flushed(t, ws)
	// The same clusters, with a schema that outputs less.
	less := &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{
		"registry.terraform.io/hashicorp/aws": {ResourceSchemas: map[string]*tfjson.Schema{
			"aws_s3_bucket":            {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"id": {AttributeType: cty.String}, "arn": {AttributeType: cty.String}}}},
			"aws_s3_bucket_versioning": {Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{"id": {AttributeType: cty.String}}}},
		}},
	}}
	other, otherModules := moduleRoot(t, twoBuckets)
	otherWS := rootWorkspace(t, other)
	createdLess, _, _, err := modularize(otherWS, otherModules, &ModuleRefs{}, nil, less, false)
	if err != nil || len(createdLess) != 1 {
		t.Fatalf("got created=%v err=%v", createdLess, err)
	}
	flushed(t, otherWS)
	if filepath.Base(created[0]) == filepath.Base(createdLess[0]) {
		t.Errorf("modules with other outputs share the name %s", filepath.Base(created[0]))
	}
}

// A lift with the same totals is still undone when a resource left in the
// root plans another change than it had, as verify undoes an edit.
func TestLiftModulesUndoesWhenAResourcePlansDifferently(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	shown := &tfjson.Plan{ResourceChanges: []*tfjson.ResourceChange{
		change("aws_iam_policy.read", tfjson.Actions{tfjson.ActionUpdate}, map[string]any{"policy": "a"}, map[string]any{"policy": "b"}),
	}}
	tf := &fakeTerraform{dir: dir, schemas: bucketSchemas, shown: shown}
	changes := map[string]string{"aws_iam_policy.read": tfrun.ChangeSignature(change("aws_iam_policy.read", tfjson.Actions{tfjson.ActionNoop}, nil, nil))}

	kept, err := settleLocalModules(t, tf, dir, modulesDir, Baseline{changes: changes})
	if err != nil || kept {
		t.Fatalf("want the modules undone, got kept=%v err=%v", kept, err)
	}
	if got := readFile(t, dir, rootfile.GeneratedFileName); got != twoBuckets {
		t.Errorf("generated.tf not restored:\n%s", got)
	}
}

// A root whose modules directory is inside it, as with --layout {out},
// calls its modules by ./ paths: modules/<name> would be a registry
// address.
func TestModularizeIntoTheRootsOwnModulesDir(t *testing.T) {
	t.Parallel()
	dir, _ := moduleRoot(t, twoBuckets)
	modulesDir := filepath.Join(dir, hclfile.ModulesDirName)

	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("want one module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	want := `source = "./` + hclfile.ModulesDirName + "/" + filepath.Base(created[0]) + `"`
	if root := readFile(t, dir, rootfile.GeneratedFileName); !strings.Contains(root, want) {
		t.Errorf("generated.tf misses %q:\n%s", want, root)
	}
}

func TestLocalSource(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ rel, want string }{
		{filepath.Join("..", "..", "..", hclfile.ModulesDirName), "../../../modules/vpc"},
		{hclfile.ModulesDirName, "./modules/vpc"},
		{".", "./vpc"},
	} {
		if got := localSource(c.rel, "vpc"); got != c.want {
			t.Errorf("localSource(%q): got %q, want %q", c.rel, got, c.want)
		}
	}
}

// A generated module is laid out as it is written, before other roots can
// see it.
func TestModularizeLaysOutTheModule(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)

	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("want one module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	main := readFile(t, created[0], "main.tf")
	if out, ok := hclfile.Layout([]byte(main)); !ok || string(out) != main {
		t.Errorf("main.tf isn't laid out:\n%s", main)
	}
}

// The calls of the modules a root has already, curated ones in its files
// and those taken, such as the root an incremental import adds to, keep
// their names: a new call gets another.
func TestModularizeDoesNotReuseModuleCallNames(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets+"\nmodule \"logs\" {\n  source = \"terraform-aws-modules/s3-bucket/aws\"\n}\n")

	ws := rootWorkspace(t, dir)
	if _, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, Names{"module.state": true}, bucketSchemas, false); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	flushed(t, ws)

	root := readFile(t, dir, rootfile.GeneratedFileName)
	for _, name := range []string{"logs", "state"} {
		if n := strings.Count(root, `module "`+name+`"`); n > 1 {
			t.Errorf("%d module calls named %s:\n%s", n, name, root)
		}
	}
	for _, want := range []string{`module "logs_2"`, `module "state_2"`} {
		if !strings.Contains(root, want) {
			t.Errorf("generated.tf misses %s:\n%s", want, root)
		}
	}
}

// A provider requirement without a version string, or a Terraform version
// that isn't one, is carried over without one rather than panicking.
func TestModuleVersionsFileSkipsVersionsThatAreNotStrings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.VersionsFileName, `terraform {
  required_version = null
  required_providers {
    aws    = { source = "hashicorp/aws", version = null }
    random = { source = "hashicorp/random", version = 3 }
    time   = { source = "hashicorp/time", version = "~> 0.12" }
  }
}
`)
	got, err := moduleVersionsFile(rootWorkspace(t, dir), nil)
	if err != nil {
		t.Fatal(err)
	}
	versions := squashed(string(got))
	for _, want := range []string{`aws = { source = "hashicorp/aws" }`, `random = { source = "hashicorp/random" }`, `version = ">= 0.12"`} {
		if !strings.Contains(versions, want) {
			t.Errorf("versions.tf misses %q:\n%s", want, got)
		}
	}
}

// queueSchemas are bucketSchemas with SQS queues and the policies that
// extend them, a second shape for the root to lift.
var queueSchemas = func() *tfjson.ProviderSchemas {
	schemas := &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{}}
	aws := &tfjson.ProviderSchema{ResourceSchemas: map[string]*tfjson.Schema{}}
	for typ, schema := range bucketSchemas.Schemas["registry.terraform.io/hashicorp/aws"].ResourceSchemas {
		aws.ResourceSchemas[typ] = schema
	}
	aws.ResourceSchemas["aws_sqs_queue"] = &tfjson.Schema{Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
		"id": {AttributeType: cty.String}, "arn": {AttributeType: cty.String}, "name": {AttributeType: cty.String},
		"kms_master_key_id": {AttributeType: cty.String},
	}}}
	aws.ResourceSchemas["aws_sqs_queue_policy"] = &tfjson.Schema{Block: &tfjson.SchemaBlock{Attributes: map[string]*tfjson.SchemaAttribute{
		"id": {AttributeType: cty.String}, "queue_url": {AttributeType: cty.String}, "policy": {AttributeType: cty.String},
	}}}
	schemas.Schemas["registry.terraform.io/hashicorp/aws"] = aws
	return schemas
}()

// twoQueues are two queues with a policy each, which have the same shape.
const twoQueues = `resource "aws_sqs_queue" "jobs" {
  name = "jobs"
}

resource "aws_sqs_queue" "events" {
  name = "events"
}

resource "aws_sqs_queue_policy" "jobs" {
  queue_url = aws_sqs_queue.jobs.id
  policy    = "{}"
}

resource "aws_sqs_queue_policy" "events" {
  queue_url = aws_sqs_queue.events.id
  policy    = "{}"
}
`

// A value that differs between the clusters of one shape and refers inside
// its cluster can't be a variable: that shape stays in the root, as does
// what refers to the others, and the shapes that can be built move into
// modules.
func TestModularizeSkipsOnlyTheGroupItCantBuild(t *testing.T) {
	t.Parallel()
	buckets := strings.Replace(strings.Replace(twoBuckets,
		"bucket = aws_s3_bucket.logs.bucket", `bucket = "${aws_s3_bucket.logs.bucket}-a"`, 1),
		"bucket = aws_s3_bucket.state.bucket", `bucket = "${aws_s3_bucket.state.bucket}-b"`, 1)
	// A resource of the skipped shape that refers to a queue that moves.
	buckets += `
resource "aws_iam_policy" "queue" {
  policy = aws_sqs_queue.jobs.arn
}
`
	dir, modulesDir := moduleRoot(t, buckets+"\n"+twoQueues)

	ws := rootWorkspace(t, dir)
	created, changed, skipped, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, queueSchemas, false)
	if err != nil || !changed || len(created) != 1 || !strings.HasPrefix(filepath.Base(created[0]), "sqs_queue_") {
		t.Fatalf("want the queues' module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	if len(skipped) != 1 || !strings.HasPrefix(skipped[0], localModuleMark+"2 clusters of aws_s3_bucket.logs, aws_s3_bucket.state stay in the root") ||
		!strings.Contains(skipped[0], "a variable can't pass") {
		t.Errorf("skipped: got %q", skipped)
	}
	root := readFile(t, dir, rootfile.GeneratedFileName)
	for _, want := range []string{`resource "aws_s3_bucket" "logs" {`, `resource "aws_s3_bucket" "state" {`, `resource "aws_s3_bucket_versioning" "state" {`, `module "jobs" {`, `module "events" {`} {
		if !strings.Contains(root, want) {
			t.Errorf("generated.tf misses %q:\n%s", want, root)
		}
	}
	if strings.Contains(root, `resource "aws_sqs_queue"`) {
		t.Errorf("a queue stayed in the root:\n%s", root)
	}
	// What stayed refers to the moved queue by the module's output.
	if !strings.Contains(root, "policy = module.jobs.arn") {
		t.Errorf("the flat policy doesn't read the module's output:\n%s", root)
	}
	if entries, _ := os.ReadDir(modulesDir); len(entries) != 1 {
		t.Errorf("want only the queues' module: %v", entries)
	}
}

// A resource outside the clusters of a shape that refers to an attribute its
// module doesn't output keeps that shape in the root, and so does what the
// others' calls refer to there: they pass the resource's root address as it is.
func TestModularizeSkipsTheGroupOutsideReferencesCantFollow(t *testing.T) {
	t.Parallel()
	// A tag isn't one of the outputs of a bucket's module.
	generated := strings.Replace(twoBuckets, "aws_s3_bucket.logs.arn", "aws_s3_bucket.logs.tags", 1) + "\n" +
		strings.ReplaceAll(twoQueues, `name = "`, "kms_master_key_id = aws_s3_bucket.logs.arn\n  name = \"")
	dir, modulesDir := moduleRoot(t, generated)

	ws := rootWorkspace(t, dir)
	created, changed, skipped, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, queueSchemas, false)
	if err != nil || !changed || len(created) != 1 || !strings.HasPrefix(filepath.Base(created[0]), "sqs_queue_") {
		t.Fatalf("want the queues' module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	if len(skipped) != 1 || !strings.Contains(skipped[0], "aws_s3_bucket.logs.tags is referred to from outside, and the module has no output for it") {
		t.Errorf("skipped: got %q", skipped)
	}
	root := readFile(t, dir, rootfile.GeneratedFileName)
	if !strings.Contains(root, `resource "aws_s3_bucket" "logs" {`) || strings.Contains(root, `module "logs"`) {
		t.Errorf("the buckets moved:\n%s", root)
	}
	// The queue's call passes the bucket where it stayed, not a module's output.
	if !strings.Contains(root, "kms_master_key_id = aws_s3_bucket.logs.arn") || strings.Contains(root, "module.logs") {
		t.Errorf("the call doesn't pass the bucket's root address:\n%s", root)
	}
}

// Every shape skipped leaves the root as it was, and says why for each.
func TestModularizeSkippingEveryGroupChangesNothing(t *testing.T) {
	t.Parallel()
	generated := strings.Replace(twoBuckets, "aws_s3_bucket.logs.arn", "aws_s3_bucket.logs.tags", 1)
	dir, modulesDir := moduleRoot(t, generated)

	ws := rootWorkspace(t, dir)
	created, changed, skipped, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, false)
	if err != nil || changed || len(created) != 0 || len(skipped) != 1 {
		t.Fatalf("want nothing lifted and one skipped, got created=%v changed=%v skipped=%q err=%v", created, changed, skipped, err)
	}
	flushed(t, ws)
	if got := readFile(t, dir, rootfile.GeneratedFileName); got != generated {
		t.Errorf("generated.tf changed:\n%s", got)
	}
}

// The pass reports the clusters it left in the root once it keeps the others'
// modules, and drops the report with the modules the plan undoes.
func TestLiftModulesReportsTheSkippedGroups(t *testing.T) {
	t.Parallel()
	generated := strings.Replace(twoBuckets, "aws_s3_bucket.logs.arn", "aws_s3_bucket.logs.tags", 1) + "\n" + twoQueues
	for name, plans := range map[string][]fakePlan{
		"kept":     nil,
		"rejected": {{summary: tfrun.ChangeSummary{Change: 1}}},
	} {
		dir, modulesDir := moduleRoot(t, generated)
		tf := &fakeTerraform{dir: dir, schemas: queueSchemas, plans: plans}
		ws := rootWorkspace(t, dir)
		d := tidier(tf, ws, Baseline{})
		kept, err := settleEdit(t, d, passLocalModules, liftModules(d.ctx, d.tf, ws, modulesDir, &ModuleRefs{}, nil, false, &d.moduleNotes))
		if err != nil || kept != (name == "kept") {
			t.Fatalf("%s: kept=%v err=%v", name, kept, err)
		}
		if got := len(d.moduleNotes); got != map[bool]int{true: 1, false: 0}[kept] {
			t.Errorf("%s: notes %q", name, d.moduleNotes)
		}
	}
}
