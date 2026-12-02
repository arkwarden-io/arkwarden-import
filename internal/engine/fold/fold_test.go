// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package fold

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// readDir reads the .tf files of dir.
func readDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(p)] = b
	}
	return files
}

// render shows what folding the files made of them: every file, in order,
// then the report.
func render(files map[string][]byte, r *Result) string {
	merged := map[string][]byte{}
	for k, v := range files {
		merged[k] = v
	}
	for k, v := range r.Files {
		merged[k] = v
	}
	names := make([]string, 0, len(merged))
	for k := range merged {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString("# ---- " + n + "\n" + string(merged[n]) + "\n")
	}
	b.WriteString("# ---- report\n")
	for _, l := range r.Summary() {
		b.WriteString(l + "\n")
	}
	for _, n := range r.Notes {
		b.WriteString("note: " + n + "\n")
	}
	return b.String()
}

// The files of testdata folded are what the golden file has, and fold the
// same on every run.
func TestFoldGolden(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"aws"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := readDir(t, filepath.Join("testdata", name))
			r, err := Files(files, Options{})
			if err != nil {
				t.Fatal(err)
			}
			got := render(files, r)
			golden := filepath.Join("testdata", name+".golden")
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("folded files differ from %s (make golden PKG=./internal/engine/fold):\n%s", golden, got)
			}
			again, err := Files(files, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if render(files, again) != got {
				t.Error("folding twice gave other files")
			}
		})
	}
}

// foldFiles folds files, and returns the result with the files as they are
// after, parsed.
func foldFiles(t *testing.T, files map[string]string, opts Options) (*Result, map[string]string) {
	t.Helper()
	in := map[string][]byte{}
	for k, v := range files {
		in[k] = []byte(v)
	}
	r, err := Files(in, opts)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for k, v := range files {
		out[k] = v
	}
	for k, v := range r.Files {
		out[k] = string(v)
		if _, diags := hclsyntax.ParseConfig(v, k, hcl.InitialPos); diags.HasErrors() {
			t.Errorf("%s doesn't parse: %v", k, diags)
		}
	}
	return r, out
}

const queue = `resource "aws_sqs_queue" "%s" {
  name  = "%s"
  delay = %d
}
`

func queues(labels ...string) string {
	var b strings.Builder
	for i, l := range labels {
		b.WriteString(strings.NewReplacer("%s", l).Replace(strings.Replace(queue, "%d", string(rune('0'+i)), 1)))
		b.WriteString("\n")
	}
	return b.String()
}

// Resources fold where they differ in literal values alone, and not
// otherwise.
func TestFoldWhat(t *testing.T) {
	t.Parallel()
	three := queues("a", "b", "c")
	for _, tc := range []struct {
		name  string
		files map[string]string
		opts  Options
		// groups are the addresses folded, in order; notes are what the
		// report has pieces of.
		groups []string
		notes  []string
		// has and lacks are what the main file has, and doesn't; locals what
		// locals.tf has.
		has, lacks, locals []string
	}{
		{
			name:   "three queues",
			files:  map[string]string{"main.tf": three},
			groups: []string{"aws_sqs_queue.sqs_queues"},
			has:    []string{`resource "aws_sqs_queue" "sqs_queues"`, "for_each = local.sqs_queues", `name  = each.key`, "delay = each.value.delay"},
			locals: []string{"locals {", "sqs_queues = {", "a = {", "delay = 0", "c = {", "delay = 2"},
			lacks:  []string{`"b" {`, `"c" {`},
		},
		{
			name:  "two queues stay",
			files: map[string]string{"main.tf": queues("a", "b")},
			lacks: []string{"for_each"},
		},
		{
			name:   "a smaller minimum folds two",
			files:  map[string]string{"main.tf": queues("a", "b")},
			opts:   Options{Minimum: 2},
			groups: []string{"aws_sqs_queue.sqs_queues"},
			has:    []string{"for_each"},
		},
		{
			name:  "a lifecycle block keeps a resource",
			files: map[string]string{"main.tf": queues("a", "b") + "resource \"aws_sqs_queue\" \"c\" {\n  name = \"c\"\n  delay = 2\n  lifecycle {\n    prevent_destroy = true\n  }\n}\n"},
			notes: []string{"aws_sqs_queue.c stays as it is: it has a lifecycle block"},
			lacks: []string{"for_each"},
		},
		{
			name:  "depends_on, count, for_each and a provisioner keep a resource",
			files: map[string]string{"main.tf": queues("a", "b") + "resource \"aws_sqs_queue\" \"c\" {\n  name = \"c\"\n  delay = 2\n  depends_on = [aws_sqs_queue.a]\n}\nresource \"aws_sqs_queue\" \"d\" {\n  count = 1\n  name = \"d\"\n}\nresource \"aws_sqs_queue\" \"e\" {\n  name = \"e\"\n  provisioner \"local-exec\" {\n    command = \"true\"\n  }\n}\n"},
			notes: []string{"aws_sqs_queue.c stays as it is: it sets depends_on", "aws_sqs_queue.d stays as it is: it sets count", "aws_sqs_queue.e stays as it is: it has a provisioner block"},
			lacks: []string{"each.key"},
		},
		{
			name:   "a different argument set keeps the odd one",
			files:  map[string]string{"main.tf": queues("a", "b", "c") + "resource \"aws_sqs_queue\" \"d\" {\n  name = \"d\"\n}\n"},
			groups: []string{"aws_sqs_queue.sqs_queues"},
			notes:  []string{"aws_sqs_queue.d stays as it is, its blocks differ from the others of the type in more than literal values: delay"},
			has:    []string{"sqs_queues"},
		},
		{
			name: "a reference that differs keeps them apart",
			files: map[string]string{"main.tf": `resource "aws_subnet" "a" {
  vpc_id = aws_vpc.a.id
  cidr_block = "10.0.0.0/24"
}
resource "aws_subnet" "b" {
  vpc_id = aws_vpc.b.id
  cidr_block = "10.0.1.0/24"
}
resource "aws_subnet" "c" {
  vpc_id = aws_vpc.c.id
  cidr_block = "10.0.2.0/24"
}
`},
			notes: []string{"more than literal values: vpc_id"},
			lacks: []string{"for_each"},
		},
		{
			name: "the same reference stays a reference",
			files: map[string]string{"main.tf": `resource "aws_subnet" "a" {
  vpc_id = aws_vpc.main.id
  cidr_block = "10.0.0.0/24"
}
resource "aws_subnet" "b" {
  vpc_id = aws_vpc.main.id
  cidr_block = "10.0.1.0/24"
}
resource "aws_subnet" "c" {
  vpc_id = aws_vpc.main.id
  cidr_block = "10.0.2.0/24"
}
`},
			groups: []string{"aws_subnet.subnets"},
			has:    []string{"vpc_id     = aws_vpc.main.id", "cidr_block = each.value.cidr_block", "for_each = local.subnets"},
			locals: []string{`a = {`, `cidr_block = "10.0.1.0/24"`},
		},
		{
			name:  "a sensitive variable",
			files: map[string]string{"main.tf": "variable \"pw\" {\n  sensitive = true\n}\nresource \"aws_x\" \"a\" {\n  v = var.pw\n  n = 1\n}\nresource \"aws_x\" \"b\" {\n  v = var.pw\n  n = 2\n}\nresource \"aws_x\" \"c\" {\n  v = var.pw\n  n = 3\n}\n"},
			notes: []string{"aws_x a, b, c stay as they are: it reads the sensitive variable pw"},
			lacks: []string{"for_each"},
		},
		{
			name:  "an argument that may hold a secret",
			files: map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  password = \"x1\"\n}\nresource \"aws_x\" \"b\" {\n  password = \"x2\"\n}\nresource \"aws_x\" \"c\" {\n  password = \"x3\"\n}\n"},
			notes: []string{"stay as they are: its argument password may hold a secret"},
			lacks: []string{"for_each"},
		},
		{
			name:  "identical blocks have nothing to put in a map",
			files: map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  n = 1\n}\nresource \"aws_x\" \"b\" {\n  n = 1\n}\nresource \"aws_x\" \"c\" {\n  n = 1\n}\n"},
			notes: []string{"stay as they are: nothing differs between them"},
			lacks: []string{"for_each"},
		},
		{
			name:  "resources that refer to each other stay",
			files: map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  n = 1\n  peer = aws_x.b.id\n}\nresource \"aws_x\" \"b\" {\n  n = 2\n  peer = aws_x.b.id\n}\nresource \"aws_x\" \"c\" {\n  n = 3\n  peer = aws_x.b.id\n}\n"},
			notes: []string{"stay as they are: they refer to each other"},
			lacks: []string{"for_each"},
		},
		{
			name:   "only the key differs",
			files:  map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  n = \"a\"\n  m = \"a\"\n}\nresource \"aws_x\" \"b\" {\n  n = \"b\"\n  m = \"b\"\n}\nresource \"aws_x\" \"c\" {\n  n = \"c\"\n  m = \"c\"\n}\n"},
			groups: []string{"aws_x.xes"},
			has:    []string{`for_each = toset(["a", "b", "c"])`, "n = each.key", "m = each.key"},
		},
		{
			name:   "nested blocks that differ in values fold, repeats by position",
			files:  map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  rule {\n    port = 1\n  }\n  rule {\n    port = 2\n  }\n  tags = { Name = \"a\", Env = \"p\" }\n}\nresource \"aws_x\" \"b\" {\n  rule {\n    port = 1\n  }\n  rule {\n    port = 3\n  }\n  tags = { Name = \"b\", Env = \"p\" }\n}\nresource \"aws_x\" \"c\" {\n  rule {\n    port = 1\n  }\n  rule {\n    port = 4\n  }\n  tags = { Name = \"c\", Env = \"p\" }\n}\n"},
			groups: []string{"aws_x.xes"},
			has:    []string{"port = each.value.rule_1_port", "port = 1\n", "Name = each.key", `Env = "p"`},
		},
		{
			name:   "a block that differs in shape keeps the resource out",
			files:  map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  n = 1\n  rule {\n    port = 1\n  }\n}\nresource \"aws_x\" \"b\" {\n  n = 2\n  rule {\n    port = 1\n  }\n}\nresource \"aws_x\" \"c\" {\n  n = 3\n  rule {\n    port = 1\n  }\n}\nresource \"aws_x\" \"d\" {\n  n = 4\n  rule {\n    other = 1\n  }\n}\n"},
			groups: []string{"aws_x.xes"},
			notes:  []string{"aws_x.d stays as it is, its blocks differ from the others of the type in more than literal values: rule"},
		},
		{
			name:  "lists of different lengths are other shapes",
			files: map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  l = [\"a\"]\n}\nresource \"aws_x\" \"b\" {\n  l = [\"a\", \"b\"]\n}\nresource \"aws_x\" \"c\" {\n  l = [\"a\", \"b\", \"c\"]\n}\n"},
			lacks: []string{"for_each"},
		},
		{
			name:  "a number and a string at one place are other shapes",
			files: map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  v = 1\n}\nresource \"aws_x\" \"b\" {\n  v = \"2\"\n}\nresource \"aws_x\" \"c\" {\n  v = 3\n}\n"},
			lacks: []string{"for_each"},
		},
		{
			name:   "heredocs and strings with interpolation",
			files:  map[string]string{"main.tf": "resource \"aws_x\" \"a\" {\n  doc = <<-EOT\n    one\n  EOT\n  n = \"x-${var.env}\"\n}\nresource \"aws_x\" \"b\" {\n  doc = <<-EOT\n    two\n  EOT\n  n = \"x-${var.env}\"\n}\nresource \"aws_x\" \"c\" {\n  doc = <<-EOT\n    three\n  EOT\n  n = \"x-${var.env}\"\n}\n"},
			groups: []string{"aws_x.xes"},
			has:    []string{"doc = each.value.doc", `n   = "x-${var.env}"`},
			locals: []string{"doc = \"one\\n\"", "doc = \"three\\n\""},
		},
		{
			name:   "the group's label avoids one that is there",
			files:  map[string]string{"main.tf": queues("a", "b", "c") + "resource \"aws_sqs_queue\" \"sqs_queues\" {\n  name = \"x\"\n}\n"},
			groups: []string{"aws_sqs_queue.sqs_queues_2"},
		},
		{
			name:  "the parts of a root fold apart",
			files: map[string]string{"main.tf": queues("a", "b", "c")},
			opts:  Options{Partition: map[string]string{"aws_sqs_queue.a": "x.tf", "aws_sqs_queue.b": "y.tf", "aws_sqs_queue.c": "y.tf"}},
			lacks: []string{"for_each"},
		},
		{
			name:  "resources the caller names stay",
			files: map[string]string{"main.tf": queues("a", "b", "c")},
			opts:  Options{Skip: map[string]string{"aws_sqs_queue.b": "asked"}},
			lacks: []string{"for_each"},
		},
		{
			name:   "two shapes make two groups",
			files:  map[string]string{"main.tf": queues("a", "b", "c") + strings.ReplaceAll(queues("d", "e", "f"), "delay = ", "other = ")},
			groups: []string{"aws_sqs_queue.sqs_queues", "aws_sqs_queue.sqs_queues_2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, out := foldFiles(t, tc.files, tc.opts)
			var groups []string
			for _, g := range r.Groups {
				groups = append(groups, g.Address())
			}
			if !slices.Equal(groups, tc.groups) {
				t.Errorf("folded %v, want %v\n%s", groups, tc.groups, out["main.tf"])
			}
			notes := strings.Join(r.Notes, "\n")
			for _, n := range tc.notes {
				if !strings.Contains(notes, n) {
					t.Errorf("notes lack %q:\n%s", n, notes)
				}
			}
			for _, s := range tc.has {
				if !strings.Contains(out["main.tf"], s) {
					t.Errorf("main.tf lacks %q:\n%s", s, out["main.tf"])
				}
			}
			for _, s := range tc.locals {
				if !strings.Contains(out["locals.tf"], s) {
					t.Errorf("locals.tf lacks %q:\n%s", s, out["locals.tf"])
				}
			}
			for _, s := range tc.lacks {
				if strings.Contains(out["main.tf"], s) {
					t.Errorf("main.tf has %q:\n%s", s, out["main.tf"])
				}
			}
		})
	}
}

// What refers to a folded resource refers to its instance, an import block
// imports into it, and a moved block moves what state has to it.
func TestFoldFollowsReferences(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"main.tf": queues("a", "b", "c"),
		"outputs.tf": `output "arn" {
  value = aws_sqs_queue.b.arn
}

output "all" {
  value = "${aws_sqs_queue.a.arn},${aws_sqs_queue.c.arn[0]}"
}

output "other" {
  value = data.aws_sqs_queue.b.arn
}
`,
		"imports.tf": "import {\n  to = aws_sqs_queue.a\n  id = \"1\"\n}\n\nimport {\n  to = aws_sqs_queue.b\n  id = \"2\"\n}\n",
		"moves.tf":   "moved {\n  from = aws_sqs_queue.old\n  to   = aws_sqs_queue.a\n}\n",
	}
	r, out := foldFiles(t, files, Options{})
	for file, wants := range map[string][]string{
		"outputs.tf": {`aws_sqs_queue.sqs_queues["b"].arn`, `aws_sqs_queue.sqs_queues["a"].arn`, `aws_sqs_queue.sqs_queues["c"].arn[0]`, "data.aws_sqs_queue.b.arn"},
		"imports.tf": {`to = aws_sqs_queue.sqs_queues["a"]`, `to = aws_sqs_queue.sqs_queues["b"]`},
		"moves.tf": {
			"from = aws_sqs_queue.old", `to   = aws_sqs_queue.sqs_queues["a"]`,
			"from = aws_sqs_queue.a\n", `to   = aws_sqs_queue.sqs_queues["c"]`,
		},
	} {
		for _, w := range wants {
			if !strings.Contains(out[file], w) {
				t.Errorf("%s lacks %q:\n%s", file, w, out[file])
			}
		}
	}
	if len(r.Moves) != 3 || r.Moves[0] != (Move{From: "aws_sqs_queue.a", To: `aws_sqs_queue.sqs_queues["a"]`}) {
		t.Errorf("moves %v", r.Moves)
	}
	// Left to the caller, they are not written.
	r, out = foldFiles(t, files, Options{NoMoves: true})
	if len(r.Moves) != 0 || out["moves.tf"] != files["moves.tf"] && !strings.Contains(out["moves.tf"], `to   = aws_sqs_queue.sqs_queues["a"]`) {
		t.Errorf("with NoMoves: %v\n%s", r.Moves, out["moves.tf"])
	}
	if strings.Contains(out["moves.tf"], "from = aws_sqs_queue.a\n") {
		t.Errorf("with NoMoves, moves.tf moves what is folded:\n%s", out["moves.tf"])
	}
}

// What folds is the same whatever order the files are read in, and what is
// folded folds no more.
func TestFoldIsStable(t *testing.T) {
	t.Parallel()
	in := map[string][]byte{"b.tf": []byte(queues("z", "y", "x")), "a.tf": []byte("resource \"aws_s3_bucket\" \"b\" {\n  bucket = \"b\"\n}\n")}
	var first string
	for i := 0; i < 20; i++ {
		r, err := Files(in, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := render(in, r)
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("run %d differs:\n%s\nfrom\n%s", i, got, first)
		}
	}
	r, _ := Files(in, Options{})
	again, err := Files(map[string][]byte{"b.tf": r.Files["b.tf"]}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Groups) != 0 || len(again.Files) != 0 {
		t.Errorf("folded files fold again: %v", again.Groups)
	}
	// The map lists the keys sorted, whatever the order of the blocks.
	if i, j := strings.Index(first, "x = {"), strings.Index(first, "z = {"); i < 0 || j < i {
		t.Errorf("keys are not in order:\n%s", first)
	}
}

// Files that don't parse are an error, not a fold.
func TestFoldRejectsBadFiles(t *testing.T) {
	t.Parallel()
	if _, err := Files(map[string][]byte{"main.tf": []byte("resource {")}, Options{}); err == nil {
		t.Error("no error for a file that doesn't parse")
	}
}

// Dir reads the .tf files of a directory and Write writes what changed.
func TestFoldDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(queues("a", "b", "c")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("resource {"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Dir(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "main.tf"))
	if err != nil || !strings.Contains(string(got), "for_each") {
		t.Errorf("main.tf: %v\n%s", err, got)
	}
	moved, err := os.ReadFile(filepath.Join(dir, DefaultMovesFile))
	if err != nil || strings.Count(string(moved), "moved {") != 3 {
		t.Errorf("moves.tf: %v\n%s", err, moved)
	}
}

// Only folds the groups at the addresses, named over all the files, and
// fails on an address that is no group.
func TestOnly(t *testing.T) {
	t.Parallel()
	files := readDir(t, filepath.Join("testdata", "aws"))
	full, err := Files(files, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Groups) < 2 {
		t.Fatalf("the files fold into %d groups, the test needs two", len(full.Groups))
	}
	for _, g := range full.Groups {
		r, err := Files(files, Options{Only: []string{g.Address()}})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Groups) != 1 || r.Groups[0].Address() != g.Address() || !slices.Equal(r.Groups[0].Keys, g.Keys) {
			t.Errorf("Only %s: groups %+v, want %+v", g.Address(), r.Groups, g)
		}
		if len(r.Moves) != len(g.Keys) {
			t.Errorf("Only %s: %d moves for %d keys", g.Address(), len(r.Moves), len(g.Keys))
		}
	}
	if _, err := Files(files, Options{Only: []string{"aws_sqs_queue.nope"}}); err == nil || !strings.Contains(err.Error(), "aws_sqs_queue.nope") {
		t.Errorf("an address that is no group: %v", err)
	}
}
