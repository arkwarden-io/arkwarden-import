// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// stableGenerated is what the fake Terraform generates for the stable
// output test: references, repeated literals, several secrets, and enough
// resources of each kind that a map's iteration order would show.
func stableGenerated() (config string, secretLines []int) {
	var b strings.Builder
	b.WriteString(referencingGenerated)
	b.WriteString("\n")
	for i := 1; i <= 6; i++ {
		fmt.Fprintf(&b, "\nresource \"aws_subnet\" \"extra_%d\" {\n  cidr_block = \"10.0.%d.0/24\"\n  vpc_id = \"vpc-0abc1234\"\n}\n", i, 10+i)
	}
	for i := 1; i <= 4; i++ {
		fmt.Fprintf(&b, "\nresource \"aws_route_table\" \"extra_%d\" {\n  vpc_id = \"vpc-0def5678\"\n}\n", i)
	}
	config = b.String()
	for i := 1; i <= 4; i++ {
		block := fmt.Sprintf("\nresource \"aws_ssm_parameter\" \"secret_%d\" {\n  name     = \"/app/secret-%d\"\n  type     = \"SecureString\"\n  value    = null # sensitive\n  value_wo = null # sensitive\n}\n", i, i)
		config += block
		secretLines = append(secretLines, strings.Count(config, "\n")-3)
	}
	return config, secretLines
}

// stableSchemas are the schemas stableGenerated's types have.
func stableSchemas() *tfjson.ProviderSchemas {
	schemas := &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{
		"registry.terraform.io/hashicorp/aws": {ResourceSchemas: map[string]*tfjson.Schema{}},
	}}
	resources := schemas.Schemas["registry.terraform.io/hashicorp/aws"].ResourceSchemas
	for k, v := range taggedSchemas.Schemas["registry.terraform.io/hashicorp/aws"].ResourceSchemas {
		resources[k] = v
	}
	for k, v := range ssmSchemas.Schemas["registry.terraform.io/hashicorp/aws"].ResourceSchemas {
		resources[k] = v
	}
	return schemas
}

// stableImports are the imports of stableGenerated, in the order given by
// rotate and reverse: listings come back in another order from one run to
// the next.
func stableImports(config string, rotate int, reverse bool) []rootfile.Import {
	var imports []rootfile.Import
	for _, block := range strings.Split(config, "\nresource \"")[1:] {
		typ, rest, _ := strings.Cut(block, "\" \"")
		name, _, _ := strings.Cut(rest, "\"")
		imports = append(imports, rootfile.Import{Type: typ, Name: name, ID: typ + "/" + name})
	}
	slices.SortFunc(imports, func(a, b rootfile.Import) int { return strings.Compare(a.ID, b.ID) })
	if reverse {
		slices.Reverse(imports)
	}
	if len(imports) > 0 {
		rotate %= len(imports)
		imports = append(imports[rotate:], imports[:rotate]...)
	}
	return imports
}

// filesUnder returns the content of every file under dir, by path
// relative to it, without Terraform's working directory.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".terraform" {
				return filepath.SkipDir
			}
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(content)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Importing the same estate again gives the same files, byte for byte,
// whatever order the cloud listed the resources in (G7): the same
// configuration, imports, variables, locals and README.
func TestGenerateWritesTheSameFilesEachTime(t *testing.T) {
	t.Parallel()
	config, secretLines := stableGenerated()
	generate := func(rotate int, reverse bool) (map[string]string, *Result) {
		dir := filepath.Join(t.TempDir(), "aws", "111122223333", "us-east-1")
		var diags []tfjson.Diagnostic
		for _, line := range secretLines {
			diags = append(diags, errorAt(line, "Invalid combination of arguments", `"value": one of insecure_value,value,value_wo must be specified`))
		}
		tf := &fakeTerraform{
			dir:       dir,
			generated: config,
			plans:     []fakePlan{{diags: diags}},
			schemas:   stableSchemas(),
			shown:     plannedImports(stableValues()),
		}
		opts := Options{
			Config: map[string][]byte{rootfile.VersionsFileName: []byte("# versions\n"), rootfile.ProvidersFileName: []byte(awsProviders)},
		}
		result, err := Generate(context.Background(), tf, dir, stableImports(config, rotate, reverse), opts)
		if err != nil {
			t.Fatal(err)
		}
		return filesUnder(t, dir), result
	}

	want, wantResult := generate(0, false)
	for _, name := range []string{rootfile.ImportsFileName, rootfile.GeneratedFileName, rootfile.LocalsFileName, rootfile.ReadmeFileName} {
		if want[name] == "" {
			for n, c := range want {
				t.Logf("%s:\n%s", n, c)
			}
			t.Fatalf("the first import wrote no %s: the test checks nothing", name)
		}
	}
	if len(wantResult.Secrets) != 4 {
		t.Fatalf("want 4 secret variables, got %+v", wantResult.Secrets)
	}
	// Each run also reorders the maps Go iterates in a random order.
	for i := 1; i <= 12; i++ {
		got, gotResult := generate(i*3, i%2 == 1)
		for name, content := range want {
			if got[name] != content {
				t.Errorf("run %d: %s differs:\n%s\nwant:\n%s", i, name, got[name], content)
			}
		}
		for name := range got {
			if _, ok := want[name]; !ok {
				t.Errorf("run %d: wrote %s, which the first did not", i, name)
			}
		}
		if !reflect.DeepEqual(gotResult.Addresses, wantResult.Addresses) || !reflect.DeepEqual(gotResult.Secrets, wantResult.Secrets) {
			t.Errorf("run %d: result differs: addresses %v, secrets %v, want %v and %v", i, gotResult.Addresses, gotResult.Secrets, wantResult.Addresses, wantResult.Secrets)
		}
	}
}

// stableValues are what a plan of stableGenerated's imports reports: the
// references' values, and the CIDR blocks of the extra subnets.
func stableValues() map[string]map[string]any {
	values := map[string]map[string]any{}
	for address, attrs := range importedValues {
		values[address] = attrs
	}
	for i := 1; i <= 6; i++ {
		values[fmt.Sprintf("aws_subnet.extra_%d", i)] = map[string]any{
			"id": fmt.Sprintf("subnet-0extra%d", i), "cidr_block": fmt.Sprintf("10.0.%d.0/24", 10+i), "vpc_id": "vpc-0abc1234",
		}
	}
	return values
}
