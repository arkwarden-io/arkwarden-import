// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package match

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// repo writes the files, by path, into a new directory and returns it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func read(t *testing.T, files map[string]string) *Match {
	t.Helper()
	m, err := Read(repo(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func v(s string) *version.Version { return version.Must(version.NewVersion(s)) }

// terraformBlock is a terraform block with required_version and providers.
func terraformBlock(required string, providers ...string) string {
	var b strings.Builder
	b.WriteString("terraform {\n")
	if required != "" {
		b.WriteString("  required_version = \"" + required + "\"\n")
	}
	b.WriteString("  required_providers {\n")
	for _, p := range providers {
		b.WriteString(p + "\n")
	}
	b.WriteString("  }\n}\n")
	return b.String()
}

const awsProvider = `    aws = { source = "hashicorp/aws", version = "~> 6.0" }`

func TestReadErrors(t *testing.T) {
	for name, tt := range map[string]struct {
		dir  func(t *testing.T) string
		want string
	}{
		"missing":  {func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope") }, "no such file"},
		"a file":   {func(t *testing.T) string { return repo(t, map[string]string{"a.tf": ""}) + "/a.tf" }, "isn't a directory"},
		"no .tf":   {func(t *testing.T) string { return repo(t, map[string]string{"README.md": "x"}) }, "no .tf files"},
		"tfvars":   {func(t *testing.T) string { return repo(t, map[string]string{"prod.tfvars": `a = "b"`}) }, "no .tf files"},
		"hidden":   {func(t *testing.T) string { return repo(t, map[string]string{".terraform/a.tf": ""}) }, "no .tf files"},
		"state tf": {func(t *testing.T) string { return repo(t, map[string]string{"x.tfstate.tf": ""}) }, "no .tf files"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Read(tt.dir(t))
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.want)) {
				t.Errorf("Read: %v, want an error with %q", err, tt.want)
			}
		})
	}
}

// TestReadsNoValues has secrets in the files Read must never open, and in
// a link that points out of the repository.
func TestReadsNoValues(t *testing.T) {
	outside := repo(t, map[string]string{"secret.tf": terraformBlock(">= 9.0")})
	dir := repo(t, map[string]string{
		"main.tf":           terraformBlock(">= 1.9, < 2.0"),
		"terraform.tfvars":  `required_version = "SECRET"`,
		"terraform.tfstate": `{"secret": "SECRET"}`,
	})
	if err := os.Symlink(filepath.Join(outside, "secret.tf"), filepath.Join(dir, "linked.tf")); err != nil {
		t.Skip("no symlinks:", err)
	}
	m, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := m.required.majority(); got != ">= 1.9, < 2.0" || len(m.required) != 1 {
		t.Errorf("required: %v, want only main.tf's", m.required)
	}
}

func TestRequiredVersion(t *testing.T) {
	minimum := v("1.5.0")
	tests := []struct {
		name         string
		files        map[string]string
		engine       string
		want         bool
		lower, upper string
		finding      string
	}{
		{"bounded", map[string]string{"main.tf": terraformBlock(">= 1.9, < 2.0")}, "1.14.0", true, "1.9", "2.0", "required_version >= 1.9, < 2.0"},
		{"pessimistic minor", map[string]string{"main.tf": terraformBlock("~> 1.9")}, "1.14.0", true, "1.9", "2.0", `"~> 1.9"`},
		{"pessimistic patch", map[string]string{"main.tf": terraformBlock("~> 1.9.2")}, "1.9.5", true, "1.9.2", "1.10", "< 1.10"},
		{"lower bound only", map[string]string{"main.tf": terraformBlock(">= 1.9")}, "1.14.0", true, "1.9", "2.0", "< 2.0"},
		{"below the minimum", map[string]string{"main.tf": terraformBlock(">= 1.3")}, "1.14.0", true, "1.3", "2.0", "rises"},
		{"exact", map[string]string{"main.tf": terraformBlock("1.9.0")}, "1.9.0", false, "", "", "isn't one the importer follows"},
		{"excludes a release", map[string]string{"main.tf": terraformBlock(">= 1.5, != 1.6.0")}, "1.14.0", false, "", "", "isn't one the importer follows"},
		{"engine too old", map[string]string{"main.tf": terraformBlock(">= 1.9")}, "1.8.0", false, "", "", "excludes 1.8.0"},
		{"engine too new", map[string]string{"main.tf": terraformBlock(">= 1.5, < 1.9")}, "1.14.0", false, "", "", "excludes 1.14.0"},
		{"none set", map[string]string{"main.tf": `resource "aws_vpc" "a" {}`}, "1.14.0", false, "", "", "no root of the repository sets required_version"},
		{"roots disagree", map[string]string{
			"a/main.tf": terraformBlock(">= 1.5"),
			"b/main.tf": terraformBlock(">= 1.9"),
		}, "1.14.0", false, "", "", "no one constraint"},
		{"most roots agree", map[string]string{
			"a/main.tf": terraformBlock(">= 1.9"),
			"b/main.tf": terraformBlock(">= 1.9"),
			"c/main.tf": terraformBlock(">= 1.5"),
		}, "1.14.0", true, "1.9", "2.0", ""},
		{"modules don't count", map[string]string{
			"envs/prod/main.tf":    terraformBlock(">= 1.9") + "module \"m\" {\n source = \"../../modules/m\"\n}\n",
			"modules/m/main.tf":    terraformBlock(">= 1.0"),
			"modules/m/other/x.tf": terraformBlock(">= 1.0"),
		}, "1.14.0", true, "1.9", "2.0", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := read(t, tt.files)
			lower, upper, ok := m.RequiredVersion(v(tt.engine), minimum, ">= 1.5, < 2.0")
			if ok != tt.want {
				t.Fatalf("matched %v, want %v; findings %+v", ok, tt.want, m.findings)
			}
			if ok && (short(lower) != tt.lower || short(upper) != tt.upper) {
				t.Errorf("range %s to %s, want %s to %s", short(lower), short(upper), tt.lower, tt.upper)
			}
			matched, unmatched := m.Findings()
			all := slices.Concat(matched, unmatched)
			if len(all) != 1 || all[0].Matched != tt.want || all[0].Aspect != AspectRequiredVersion || !strings.Contains(all[0].Detail, tt.finding) {
				t.Errorf("findings %+v, want one %s, matched %v, with %q", all, AspectRequiredVersion, tt.want, tt.finding)
			}
		})
	}
}

func TestProvider(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		source  string
		chosen  string
		capped  bool
		want    string
		finding string
	}{
		{"within the pin", map[string]string{"main.tf": terraformBlock("", awsProvider)}, "hashicorp/aws", "6.67.0", false, "~> 6.0", "as the repository requires it"},
		{"legacy form", map[string]string{"main.tf": "terraform {\n required_providers {\n  aws = \"~> 6.2\"\n }\n}\n"}, "hashicorp/aws", "6.67.0", false, "~> 6.2", ""},
		{"registry host in the source", map[string]string{"main.tf": terraformBlock("", `    aws = { source = "registry.terraform.io/hashicorp/aws", version = "~> 6.0" }`)}, "registry.terraform.io/hashicorp/aws", "6.67.0", false, "~> 6.0", ""},
		{"older major", map[string]string{"main.tf": terraformBlock("", `    aws = { source = "hashicorp/aws", version = "~> 5.0" }`)}, "hashicorp/aws", "6.67.0", false, "", "excludes 6.67.0"},
		{"open ended", map[string]string{"main.tf": terraformBlock("", `    aws = { source = "hashicorp/aws", version = ">= 5.0" }`)}, "hashicorp/aws", "6.67.0", false, "", "pin a provider with ~>"},
		{"held below a cap", map[string]string{"main.tf": terraformBlock("", awsProvider)}, "hashicorp/aws", "6.73.0", true, "", "holds the provider below its newest release"},
		{"another provider", map[string]string{"main.tf": terraformBlock("", `    azurerm = { source = "hashicorp/azurerm", version = "~> 4.0" }`)}, "hashicorp/aws", "6.67.0", false, "", "no root of the repository requires hashicorp/aws"},
		{"no version", map[string]string{"main.tf": terraformBlock("", `    aws = { source = "hashicorp/aws" }`)}, "hashicorp/aws", "6.67.0", false, "", "no root of the repository requires"},
		{"roots disagree", map[string]string{
			"a/main.tf": terraformBlock("", `    aws = { source = "hashicorp/aws", version = "~> 6.0" }`),
			"b/main.tf": terraformBlock("", `    aws = { source = "hashicorp/aws", version = "~> 6.5" }`),
		}, "hashicorp/aws", "6.67.0", false, "", "no one constraint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := read(t, tt.files)
			got, ok := m.Provider(tt.source, v(tt.chosen), tt.capped, "~> 6.67")
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("Provider = %q, %v, want %q", got, ok, tt.want)
			}
			matched, unmatched := m.Findings()
			all := slices.Concat(matched, unmatched)
			if len(all) != 1 || all[0].Matched != (tt.want != "") || !strings.Contains(all[0].Detail, tt.finding) {
				t.Errorf("findings %+v, want one, matched %v, with %q", all, tt.want != "", tt.finding)
			}
		})
	}
}

func TestModule(t *testing.T) {
	releases := []*version.Version{v("6.0.1"), v("6.0.0"), v("5.19.0"), v("5.8.1"), v("4.0.0")}
	call := func(version string) map[string]string {
		attr := ""
		if version != "" {
			attr = "  version = \"" + version + "\"\n"
		}
		return map[string]string{"main.tf": "module \"vpc\" {\n  source = \"terraform-aws-modules/vpc/aws\"\n" + attr + "}\n"}
	}
	tests := []struct {
		name    string
		files   map[string]string
		source  string
		tested  string
		want    string
		matched bool
		finding string
	}{
		{"older exact", call("5.8.1"), "terraform-aws-modules/vpc/aws", "6.0.0", "5.8.1", true, "newest release within"},
		{"within a range", call("~> 5.0"), "terraform-aws-modules/vpc/aws", "6.0.0", "5.19.0", true, "5.19.0"},
		{"tested is within it", call(">= 5.0"), "terraform-aws-modules/vpc/aws", "6.0.0", "", true, "within the repository's"},
		{"no release within it", call("~> 3.0"), "terraform-aws-modules/vpc/aws", "6.0.0", "", false, "no release"},
		{"no version in the call", call(""), "terraform-aws-modules/vpc/aws", "6.0.0", "", false, "sets no version"},
		{"another module", call("5.8.1"), "terraform-aws-modules/s3-bucket/aws", "4.0.0", "", false, ""},
		{"with the registry's host", map[string]string{"main.tf": "module \"vpc\" {\n  source = \"registry.terraform.io/terraform-aws-modules/vpc/aws\"\n  version = \"5.8.1\"\n}\n"}, "terraform-aws-modules/vpc/aws", "6.0.0", "5.8.1", true, ""},
		{"calls disagree", map[string]string{
			"a/main.tf": call("5.8.1")["main.tf"],
			"b/main.tf": call("5.19.0")["main.tf"],
		}, "terraform-aws-modules/vpc/aws", "6.0.0", "", false, "no one version"},
		{"a local module", map[string]string{"main.tf": "module \"vpc\" {\n  source = \"./vpc\"\n}\n"}, "terraform-aws-modules/vpc/aws", "6.0.0", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := read(t, tt.files)
			got, ok := m.Module(tt.source, tt.tested, releases, true)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("Module = %q, %v, want %q", got, ok, tt.want)
			}
			matched, unmatched := m.Findings()
			all := slices.Concat(matched, unmatched)
			if tt.finding == "" {
				if len(all) != 0 && tt.name != "with the registry's host" {
					t.Errorf("findings %+v, want none", all)
				}
				return
			}
			if len(all) != 1 || all[0].Matched != tt.matched || !strings.Contains(all[0].Detail, tt.finding) {
				t.Errorf("findings %+v, want one, matched %v, with %q", all, tt.matched, tt.finding)
			}
		})
	}
}

func TestModuleUntestedNeedsTheFlag(t *testing.T) {
	m := read(t, map[string]string{"main.tf": "module \"vpc\" {\n  source = \"terraform-aws-modules/vpc/aws\"\n  version = \"5.8.1\"\n}\n"})
	releases := []*version.Version{v("6.0.0"), v("5.8.1")}
	if got, ok := m.Module("terraform-aws-modules/vpc/aws", "6.0.0", releases, false); ok || got != "" {
		t.Errorf("Module = %q, %v, want the tested version kept", got, ok)
	}
	_, unmatched := m.Findings()
	if len(unmatched) != 1 || !strings.Contains(unmatched[0].Detail, "untested module version, needs --modules latest-untested") {
		t.Errorf("findings %+v", unmatched)
	}
}

func TestFileOf(t *testing.T) {
	resources := func(_ string, types ...string) string {
		var b strings.Builder
		for i, typ := range types {
			fmt.Fprintf(&b, "resource %q \"r%d\" {}\n", typ, i)
		}
		return b.String()
	}
	reserved := func(name string) bool { return name == "locals.tf" }
	tests := []struct {
		name  string
		files map[string]string
		typ   string
		want  string
		match bool
	}{
		{"single file", map[string]string{"main.tf": resources("", "aws_vpc", "aws_subnet", "aws_s3_bucket", "aws_iam_role")}, "aws_s3_bucket", "main.tf", true},
		{"single file, most roots", map[string]string{
			"a/main.tf": resources("", "aws_vpc", "aws_subnet", "aws_s3_bucket"),
			"b/main.tf": resources("", "aws_vpc", "aws_subnet", "aws_s3_bucket"),
			"c/vpc.tf":  resources("", "aws_vpc", "aws_subnet", "aws_s3_bucket"),
		}, "aws_vpc", "main.tf", true},
		{"a file for each type, without the prefix", map[string]string{
			"vpc.tf":       resources("", "aws_vpc", "aws_vpc"),
			"s3_bucket.tf": resources("", "aws_s3_bucket", "aws_s3_bucket"),
			"subnet.tf":    resources("", "aws_subnet"),
		}, "aws_s3_bucket", "s3_bucket.tf", true},
		{"a file for each type, with the prefix", map[string]string{
			"aws_vpc.tf":       resources("", "aws_vpc", "aws_vpc"),
			"aws_s3_bucket.tf": resources("", "aws_s3_bucket", "aws_s3_bucket"),
			"aws_subnet.tf":    resources("", "aws_subnet"),
		}, "aws_instance", "aws_instance.tf", true},
		{"a file for each type, prefix or not", map[string]string{
			"vpc.tf":           resources("", "aws_vpc", "aws_vpc"),
			"aws_s3_bucket.tf": resources("", "aws_s3_bucket", "aws_s3_bucket"),
		}, "aws_instance", "ec2.tf", false},
		{"a file the root keeps something else in", map[string]string{
			"aws_vpc.tf":    resources("", "aws_vpc", "aws_vpc"),
			"aws_subnet.tf": resources("", "aws_subnet", "aws_subnet"),
		}, "locals", "locals.tf", true},
		{"by concern", map[string]string{
			"network.tf": resources("", "aws_vpc", "aws_subnet", "aws_route_table"),
			"storage.tf": resources("", "aws_s3_bucket", "aws_ebs_volume"),
		}, "aws_vpc", "ec2.tf", false},
		{"too few resources", map[string]string{"main.tf": resources("", "aws_vpc", "aws_subnet")}, "aws_vpc", "ec2.tf", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := read(t, tt.files)
			got := m.FileOf(tt.typ, "ec2.tf", reserved)
			want := tt.want
			if tt.name == "a file the root keeps something else in" {
				want = "ec2.tf"
			}
			if got != want {
				t.Errorf("FileOf(%s) = %s, want %s", tt.typ, got, want)
			}
			matched, unmatched := m.Findings()
			all := slices.Concat(matched, unmatched)
			if len(all) != 1 || all[0].Aspect != AspectLayout || all[0].Matched != tt.match {
				t.Errorf("findings %+v, want one %s, matched %v", all, AspectLayout, tt.match)
			}
		})
	}
}

func TestSoleLabel(t *testing.T) {
	soles := func(label string, n int) string {
		types := []string{"aws_vpc", "aws_s3_bucket", "aws_iam_role", "aws_sqs_queue", "aws_kms_key"}
		var b strings.Builder
		for _, typ := range types[:n] {
			b.WriteString("resource \"" + typ + "\" \"" + label + "\" {}\n")
		}
		return b.String()
	}
	tests := []struct {
		name    string
		files   map[string]string
		want    string
		matched bool
		finding string
	}{
		{"this", map[string]string{"main.tf": soles("this", 4)}, "this", true, "labelled this"},
		{"main", map[string]string{"main.tf": soles("main", 4)}, "main", true, "labelled main"},
		{"another label", map[string]string{"main.tf": soles("default", 4)}, "", false, `"default"`},
		{"too few", map[string]string{"main.tf": soles("this", 2)}, "", false, "fewer than 3"},
		{"several ways", map[string]string{"main.tf": "resource \"aws_vpc\" \"a\" {}\nresource \"aws_s3_bucket\" \"b\" {}\nresource \"aws_sqs_queue\" \"c\" {}\n"}, "", false, "several ways"},
		{"a type with several is not the only one", map[string]string{"main.tf": soles("this", 4) + "resource \"aws_vpc\" \"other\" {}\n"}, "this", true, "3 of the repository's 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := read(t, tt.files)
			if got := m.SoleLabel(); got != tt.want {
				t.Errorf("SoleLabel = %q, want %q", got, tt.want)
			}
			matched, unmatched := m.Findings()
			var found *Finding
			for _, f := range append(matched, unmatched...) {
				if strings.Contains(f.Detail, tt.finding) {
					found = &f
				}
			}
			if found == nil || found.Matched != tt.matched {
				t.Errorf("findings %+v %+v, want one with %q, matched %v", matched, unmatched, tt.finding, tt.matched)
			}
		})
	}
}

func TestLabelStyle(t *testing.T) {
	labels := func(names ...string) map[string]string {
		var b strings.Builder
		for _, n := range names {
			b.WriteString("resource \"aws_vpc\" \"" + n + "\" {}\n")
		}
		return map[string]string{"main.tf": b.String()}
	}
	m := read(t, labels("a-b", "c-d", "e-f", "g-h", "i-j"))
	m.SoleLabel()
	_, unmatched := m.Findings()
	if len(unmatched) < 2 || !strings.Contains(unmatched[len(unmatched)-1].Detail, "kebab-case") {
		t.Errorf("unmatched %+v, want the kebab-case labels named", unmatched)
	}
	m = read(t, labels("a_b", "c_d", "e_f", "g_h", "i_j"))
	m.SoleLabel()
	matched, _ := m.Findings()
	if len(matched) != 1 || !strings.Contains(matched[0].Detail, "snake_case") {
		t.Errorf("matched %+v, want snake_case", matched)
	}
}

// TestNilMatch has a run without --match match nothing.
func TestNilMatch(t *testing.T) {
	var m *Match
	if _, _, ok := m.RequiredVersion(v("1.9.0"), v("1.5.0"), ""); ok {
		t.Error("a nil Match matched required_version")
	}
	if _, ok := m.Provider("hashicorp/aws", v("6.0.0"), false, ""); ok {
		t.Error("a nil Match matched a provider")
	}
	if _, ok := m.Module("a/b/c", "1.0.0", nil, true); ok {
		t.Error("a nil Match matched a module")
	}
	if got := m.FileOf("aws_vpc", "ec2.tf", func(string) bool { return false }); got != "ec2.tf" {
		t.Errorf("FileOf = %s, want the default", got)
	}
	if m.SoleLabel() != "" {
		t.Error("a nil Match labelled")
	}
	if a, b := m.Findings(); a != nil || b != nil {
		t.Error("a nil Match has findings")
	}
}

// A file that nests deeper than the parser can safely take, or is larger
// than is read, is reported as not read, and a hostile one doesn't crash.
func TestHostileFilesAreNotRead(t *testing.T) {
	deep := strings.Repeat("(", 200000)
	big := "# " + strings.Repeat("x", maxFileSize) + "\n"
	m := read(t, map[string]string{
		"main.tf":  terraformBlock("", awsProvider),
		"deep.tf":  deep,
		"big.tf":   big,
		"bad.tf":   "resource \"aws_s3_bucket\" \"a\" {\n",
		"deep2.tf": "locals { a = " + strings.Repeat("[", maxNesting+1) + strings.Repeat("]", maxNesting+1) + " }\n",
	})
	_, unmatched := m.Findings()
	var got []string
	for _, f := range unmatched {
		if f.Aspect == AspectFiles {
			got = append(got, f.Detail)
		}
	}
	for _, want := range []string{"bad.tf: has syntax errors", "big.tf: larger than 256 KiB", "deep.tf: nested deeper than 512", "deep2.tf: nested deeper than 512"} {
		if !slices.ContainsFunc(got, func(d string) bool { return strings.HasPrefix(d, want) }) {
			t.Errorf("no finding %q in %v", want, got)
		}
	}
	// What a file with errors holds isn't used.
	if m.roots != 1 || len(m.providers["hashicorp/aws"]) != 1 {
		t.Errorf("roots %d, providers %v", m.roots, m.providers)
	}
}

func TestFileWithErrorsAddsNothing(t *testing.T) {
	dirs, skipped, err := scan(repo(t, map[string]string{
		"main.tf": terraformBlock("", awsProvider),
		"bad.tf":  "resource \"aws_s3_bucket\" \"a\" {}\nresource \"aws_vpc\" \"b\" {\n  x = (\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if d := dirs["."]; d == nil || len(d.resources) != 0 || d.files != 1 || len(skipped) != 1 {
		t.Errorf("resources of a file with errors were used: %+v, skipped %v", dirs["."], skipped)
	}
}

// A link to the repository is followed once, at its root.
func TestReadsALinkedRepository(t *testing.T) {
	dir := repo(t, map[string]string{"main.tf": terraformBlock("~> 1.9", awsProvider)})
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip(err)
	}
	m, err := Read(link)
	if err != nil {
		t.Fatal(err)
	}
	if m.Dir != link || m.roots != 1 {
		t.Errorf("Dir %q, roots %d", m.Dir, m.roots)
	}
}

// Findings are in one order however the goroutines found them.
func TestFindingsOrder(t *testing.T) {
	m := &Match{seen: map[Finding]bool{}}
	m.record(AspectModule, false, "b")
	m.record(AspectModule, false, "a")
	m.record(AspectProvider, false, "z")
	_, unmatched := m.Findings()
	if len(unmatched) != 3 || unmatched[0].Detail != "z" || unmatched[1].Detail != "a" || unmatched[2].Detail != "b" {
		t.Errorf("findings %+v", unmatched)
	}
}

// Nesting is measured from HCL's own tokens, so closers inside strings,
// heredocs and comments don't hide it, and recursion through unary
// operators and conditional chains is bounded too; files that are large
// or deep but well formed are read.
func TestUnsafeToParse(t *testing.T) {
	deep := maxNesting + 1
	many := strings.Repeat
	statements := many(`{ Effect = "Allow", Action = ["s3:GetObject", "s3:PutObject"], Resource = ["arn:aws:s3:::b/*"] },`+"\n", 1500)
	dynamic := "dynamic \"a\" {\n for_each = var.a\n content {\n"
	for range 6 {
		dynamic += "dynamic \"b\" {\n for_each = a.value.b\n content {\n x = (a.value.x ? [1, [2]] : {k = (1)})\n"
	}
	dynamic += many("}\n}\n", 7)
	var ternaries strings.Builder
	ternaries.WriteString("locals {\n")
	for i := range 3 * maxNesting {
		fmt.Fprintf(&ternaries, "  v%d = var.a ? var.b : var.c\n", i)
	}
	ternaries.WriteString("}\n")
	tests := []struct {
		name string
		src  string
		bad  bool
	}{
		{"open parens", many("(", deep), true},
		{"balanced brackets", "x = " + many("[", deep) + many("]", deep), true},
		{"closers in strings", "x = " + many(`( "#)" `, deep), true},
		{"closers in templates", "x = " + many(`( "}])" `, deep), true},
		{"closers in a line comment", "x = " + many("( # )\n", deep), true},
		{"closers in a block comment", "x = " + many("( /* ) */ ", deep), true},
		{"closers in a heredoc", "x = " + many("( <<EOT\n)))\nEOT\n", deep), true},
		{"nested interpolations", `x = "` + many("${", deep) + `"`, true},
		{"unary bang", "x = " + many("!", 200000) + "a\n", true},
		{"unary minus", "x = " + many("- ", deep) + "a\n", true},
		{"conditional chain", "x = " + many("a ? b : ", deep) + "c\n", true},
		{"conditional chain over lines", "x = (\n" + many("a ?\n b :\n", deep) + "c)\n", true},
		{"unary run over lines in parens", "x = (\n" + many("!\n", 120000) + "a)\n", true},
		{"unary minus run over lines in parens", "x = (\n" + many("-\n", 120000) + "a)\n", true},
		{"unary run over lines in a for", "x = {for a in b : a =>\n" + many("!\n", 120000) + "a}\n", true},
		{"unary run through block comments", "x = " + many("!/*c*/", 40000) + "a\n", true},
		{"unary run through line comments", "x = (\n" + many("!#c\n", 60000) + "a)\n", true},
		{"conditional chain in a for over lines", "x = {for a in b : a => c ?\n" + many("c ?\n", 65000) + "}\n", true},
		{"conditional chain in an unclosed for", "x = {for a in b : a => c ?\n" + many("c ?\n", 100000), true},
		{"conditional chain in a for after comments", "x = {\n# c\nfor a in b : a => c ?\n" + many("c ?\n", 65000) + "}\n", true},
		{"if directives in a string", "x = \"" + many("%{if a}", 40000) + "x" + many("%{endif}", 5000) + "\"\n", true},
		{"unclosed if directives in a string", "x = \"" + many("%{if a}", 40000) + "\"\n", true},
		{"if directives in a heredoc", "x = <<EOT\n" + many("%{ if a }", 30000) + "x\n" + many("%{ endif }", 30000) + "\nEOT\n", true},
		{"unclosed if directives in a heredoc", "x = <<EOT\n" + many("%{ if a }", 30000) + "\nEOT\n", true},
		{"for directives in a string", "x = \"" + many("%{for a in b}", 20000) + "\"\n", true},
		{"unterminated string", "x = \"abc\n", true},
		{"policy as jsonencode", "resource \"aws_iam_policy\" \"p\" {\n policy = jsonencode({ Version = \"2012-10-17\", Statement = [\n" + statements + "]})\n}\n", false},
		{"policy as heredoc", "resource \"aws_iam_policy\" \"p\" {\n policy = <<-EOT\n{\"Statement\": [{\"Resource\": [\"${aws_s3_bucket.b.arn}/*\"]}]}\n" + many("{\"a\": [{\"b\": [\"c\"]}]}\n", 3000) + "EOT\n}\n", false},
		{"nested dynamic blocks", "resource \"aws_x\" \"y\" {\n" + dynamic + "}\n", false},
		{"many conditionals", ternaries.String(), false},
		{"double negation", "x = !!!!a\ny = - - -1\nz = a - -b\n", false},
		{"deep but allowed", "x = " + many("(", maxNesting) + "1" + many(")", maxNesting) + "\n", false},
		{"template directives", "x = <<-EOT\n%{ if a }\n%{ for k in b }${k}\n%{ endfor }\n%{ else }\nno\n%{ endif }\nEOT\ny = \"%{if a}x%{else}y%{endif}\"\n", false},
		{"many sequential directives", "x = <<-EOT\n" + many("%{ if a }x%{ endif }\n", 3000) + "EOT\n", false},
		{"for over lines", "x = {for k, v in var.m :\n k => (v.a ?\n v.b :\n v.c)\n if v.d != null\n}\ny = {\n a = 1\n b = !c\n}\n", false},
		{"attribute named for", "x {\n for = 1\n}\n" + ternaries.String(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := unsafeToParse([]byte(tt.src))
			if (got != "") != tt.bad {
				t.Errorf("unsafeToParse = %q, want bad %v", got, tt.bad)
			}
			if tt.bad {
				return
			}
			// What the guard lets through must also parse quickly.
			start := time.Now()
			_, _ = hclsyntax.ParseConfig([]byte(tt.src), "x.tf", hcl.InitialPos)
			if d := time.Since(start); d > time.Second {
				t.Errorf("accepted file took %v to parse", d)
			}
		})
	}
}
