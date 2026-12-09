// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdbound

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

const awsRequired = "terraform {\n  required_providers {\n    aws = {\n      source = \"hashicorp/aws\"\n      configuration_aliases = [aws.west]\n    }\n  }\n}\n\nresource \"aws_s3_bucket\" \"b\" {}\n"

// writeTree writes files, by their paths relative to a new directory,
// which it returns.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// boundPattern is the pattern of the bound written for source's type.
func boundPattern(name string) *regexp.Regexp {
	return regexp.MustCompile(name + `\s*=\s*\{\s*source\s*=\s*"hashicorp/` + name + `"\s*version\s*=\s*"<= \d+\.\d+\.\d+"`)
}

// overrideOf runs Dir over dir, as the pre-init step does, and returns the
// override file it wrote for the init, "" if none, after it released it: the
// file is gone then, and so is any other change but the markers of Files.
func overrideOf(t *testing.T, dir string) string {
	t.Helper()
	release, err := Dir(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	got := readFile(dir, tfrun.HoldOverrideFile)
	release()
	if _, err := os.Stat(filepath.Join(dir, tfrun.HoldOverrideFile)); err == nil {
		t.Error("the override is left after its release")
	}
	return got
}

// snapshot is the content of every file of dir, by name.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

// A provider that only a module requires is bounded in the root, which no
// requirement names it in, and a second pass changes nothing.
func TestChildModuleProviderIsBounded(t *testing.T) {
	dir := writeTree(t, map[string]string{"main.tf": "module \"net\" {\n  source = \"./net\"\n}\n", "net/main.tf": awsRequired})
	before := snapshot(t, dir)
	got := overrideOf(t, dir)
	if !boundPattern("aws").MatchString(got) || !strings.Contains(got, "<= "+holdlist.Default().LastGood("hashicorp/aws").String()) {
		t.Fatalf("aws isn't bounded for the init:\n%s", got)
	}
	if again := overrideOf(t, dir); again != got {
		t.Errorf("a second pass changed it:\n%s", again)
	}
	if after := snapshot(t, dir); !maps.Equal(after, before) {
		t.Errorf("the root's files changed:\n%v\nwas:\n%v", after, before)
	}
	if _, err := hclfile.Parse("override.tf", []byte(got)); err != nil {
		t.Errorf("does not parse: %v", err)
	}
}

// A resource of a provider that nothing requires implies HashiCorp's, in
// the root or in a module: it is bounded for the init, and the root's
// files stay as they are.
func TestImpliedProviderIsBounded(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"root, no block": {"main.tf": "resource \"aws_s3_bucket\" \"b\" {}\n"},
		"root, a block of another provider": {
			"main.tf":     "resource \"aws_s3_bucket\" \"b\" {}\n",
			"versions.tf": "terraform {\n  required_providers {\n    random = {\n      source  = \"hashicorp/random\"\n      version = \"~> 3.0\"\n    }\n  }\n}\n",
		},
		"root, a terraform block without one": {
			"main.tf":     "resource \"aws_s3_bucket\" \"b\" {}\n",
			"versions.tf": "terraform {\n  required_version = \">= 1.5\"\n}\n",
		},
		"provider block":    {"main.tf": "provider \"aws\" {}\n"},
		"provider meta":     {"main.tf": "resource \"null_resource\" \"n\" {\n  provider = aws.west\n}\n"},
		"module's provider": {"main.tf": "module \"m\" {\n  source = \"./m\"\n  providers = {\n    aws = aws.east\n  }\n}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "9.9.9", nil)
			dir := writeTree(t, files)
			if name == "module's provider" {
				if err := os.Mkdir(filepath.Join(dir, "m"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshot(t, dir)
			got := overrideOf(t, dir)
			if !boundPattern("aws").MatchString(got) {
				t.Fatalf("aws isn't bounded:\n%s", got)
			}
			// The root keeps its files, with no requirement of its own added.
			if after := snapshot(t, dir); !maps.Equal(after, before) {
				t.Errorf("the root's files changed:\n%v\nwas:\n%v", after, before)
			}
			if _, err := hclfile.Parse("override.tf", []byte(got)); err != nil {
				t.Errorf("does not parse: %v", err)
			}
		})
	}
}

// What the root requires itself, with a version, or from another publisher,
// is left as it is in its files, and a name it uses for another provider
// isn't reused.
func TestRootRequirementsStay(t *testing.T) {
	withLookup(t, "", errors.New("registry down"))
	versioned := "terraform {\n  required_providers {\n    aws = { source = \"hashicorp/aws\", version = \">= 5.0\" }\n  }\n}\n"
	dir := writeTree(t, map[string]string{"main.tf": versioned + "module \"m\" {\n  source = \"./m\"\n}\n", "m/main.tf": awsRequired})
	before := snapshot(t, dir)
	got := overrideOf(t, dir)
	// The one requirement is the root's own, capped for the init.
	if strings.Contains(got, "aws-held") || !strings.Contains(got, `version = ">= 5.0, <= 6.75.0"`) {
		t.Errorf("the root's own requirement isn't capped alone:\n%s", got)
	}
	if after := snapshot(t, dir); !maps.Equal(after, before) {
		t.Errorf("the root's files changed:\n%v\nwas:\n%v", after, before)
	}

	taken := "terraform {\n  required_providers {\n    aws = { source = \"acme/aws\" }\n  }\n}\nmodule \"m\" {\n  source = \"./m\"\n}\n"
	dir = writeTree(t, map[string]string{"main.tf": taken, "m/main.tf": awsRequired})
	before = snapshot(t, dir)
	got = overrideOf(t, dir)
	if !regexp.MustCompile(`aws-held\s*=\s*\{\s*source\s*=\s*"hashicorp/aws"\s*version\s*=\s*"<= `).MatchString(got) || strings.Contains(got, "acme/aws") {
		t.Errorf("hashicorp/aws isn't bounded under another name:\n%s", got)
	}
	if after := snapshot(t, dir); !maps.Equal(after, before) {
		t.Errorf("the root's files changed:\n%v\nwas:\n%v", after, before)
	}
}

// A HashiCorp provider that can't be bounded stops the run, wherever it is
// required from.
func TestUnboundableProviderFails(t *testing.T) {
	module := func(source string) string { return "module \"m\" {\n  source = \"" + source + "\"\n}\n" }
	for name, tc := range map[string]struct {
		files   map[string]string
		wantErr string
	}{
		"no release known, in a module": {map[string]string{"main.tf": module("./m"), "m/main.tf": "resource \"zzz_thing\" \"t\" {}\n"}, "registry down"},
		"no release known, implied":     {map[string]string{"main.tf": "resource \"zzz_thing\" \"t\" {}\n"}, "registry down"},
		"JSON configuration":            {map[string]string{"main.tf": module("./m"), "m/main.tf.json": "{}", "m/extra.tf.json": "{}"}, "--lift-hashicorp-hold"},
		"module not a directory":        {map[string]string{"main.tf": module("./missing")}, "--lift-hashicorp-hold"},
		"module source not a literal":   {map[string]string{"main.tf": "module \"m\" {\n  source = var.s\n}\n"}, "--lift-hashicorp-hold"},
		"module from a registry":        {map[string]string{"main.tf": module("terraform-aws-modules/vpc/aws")}, "can't install modules"},
		"source not a literal":          {map[string]string{"main.tf": module("./m"), "m/main.tf": "terraform {\n  required_providers {\n    aws = {\n      source = var.s\n    }\n  }\n}\n"}, "--lift-hashicorp-hold"},
		"module calls itself":           {map[string]string{"main.tf": module("./m"), "m/main.tf": module("../m")}, "calls itself"},
	} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "", errors.New("registry down"))
			dir := writeTree(t, tc.files)
			before := snapshot(t, dir)
			_, err := Dir(t.Context(), dir)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v, want one with %q", err, tc.wantErr)
			}
			if after := snapshot(t, dir); !maps.Equal(after, before) {
				t.Errorf("wrote files although it failed:\n%v", after)
			}
		})
	}
}

// moduleInit is a root whose terraform get installs a module that requires
// aws, in a TF_DATA_DIR of its own, and records its init.
type moduleInit struct {
	dir      string
	skip     bool // get installs nothing
	inits    *int
	installs *int
	seen     *string // the override at init
}

func (m moduleInit) WorkingDir() string { return m.dir }

func (m moduleInit) Init(context.Context, ...tfexec.InitOption) error {
	*m.inits++
	if m.seen != nil {
		*m.seen = readFile(m.dir, tfrun.HoldOverrideFile)
	}
	return nil
}

func (m moduleInit) InstallModules(context.Context) (string, error) {
	*m.installs++
	if m.skip {
		return "data", nil
	}
	modules := filepath.Join(m.dir, "data", "modules")
	if err := os.MkdirAll(filepath.Join(modules, "vpc"), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(modules, "vpc", "main.tf"), []byte(awsRequired), 0o644); err != nil {
		return "", err
	}
	manifest := `{"Modules":[{"Key":"","Source":"","Dir":"."},{"Key":"vpc","Source":"registry.terraform.io/terraform-aws-modules/vpc/aws","Dir":"data/modules/vpc"}]}`
	return "data", os.WriteFile(filepath.Join(modules, "modules.json"), []byte(manifest), 0o644)
}

// A module from a registry is installed, without its providers, before
// init, so that what it requires is bounded too; one that isn't installed
// stops the run before init.
func TestRegistryModuleProviderIsBounded(t *testing.T) {
	const call = "module \"vpc\" {\n  source  = \"terraform-aws-modules/vpc/aws\"\n  version = \"5.0.0\"\n}\n"
	var inits, installs int
	var seen string
	dir := writeRoot(t, map[string]string{"main.tf": call})
	if err := tfrun.Init(t.Context(), moduleInit{dir: dir, inits: &inits, installs: &installs, seen: &seen}); err != nil {
		t.Fatal(err)
	}
	if !boundPattern("aws").MatchString(seen) || inits != 1 || installs != 1 {
		t.Fatalf("inits %d, installs %d, override at init:\n%s", inits, installs, seen)
	}
	if _, err := os.Stat(filepath.Join(dir, "versions.tf")); err == nil {
		t.Error("wrote a versions.tf")
	}
	if _, err := os.Stat(filepath.Join(dir, tfrun.HoldOverrideFile)); err == nil {
		t.Error("the override is left after the init")
	}

	inits, installs = 0, 0
	dir = writeRoot(t, map[string]string{"main.tf": call})
	err := tfrun.Init(t.Context(), moduleInit{dir: dir, skip: true, inits: &inits, installs: &installs})
	if err == nil || !strings.Contains(err.Error(), "didn't install") || inits != 0 {
		t.Fatalf("error %v, inits %d, want an error and no init", err, inits)
	}

	// With the hold lifted nothing is installed or written.
	inits, installs = 0, 0
	dir = writeRoot(t, map[string]string{"main.tf": call})
	if err := tfrun.Init(holdlist.WithPolicy(t.Context(), holdlist.Policy{Lifted: true}), moduleInit{dir: dir, inits: &inits, installs: &installs}); err != nil || installs != 0 || inits != 1 {
		t.Fatalf("error %v, installs %d, inits %d", err, installs, inits)
	}
}

// A constraint of a HashiCorp provider that admits releases above the bound,
// loose or pessimistic, written as an object or as the shorthand, gets the
// cap in the override of the init; an exact pin at or below it, or a range
// that already ends there, needs none. The file keeps its text either way,
// and a second pass writes the same override.
func TestLooseConstraintsAreCapped(t *testing.T) {
	// 6.75.0 is the last good release of hashicorp/aws.
	for name, tc := range map[string]struct{ entry, want string }{
		"loose":             {`{ source = "hashicorp/aws", version = ">= 5.0" }`, `version = ">= 5.0, <= 6.75.0"`},
		"pessimistic":       {`{ source = "hashicorp/aws", version = "~> 6.0" }`, `version = "~> 6.0, <= 6.75.0"`},
		"open above":        {`{ source = "hashicorp/aws", version = "> 6.0, < 7.0" }`, `version = "> 6.0, < 7.0, <= 6.75.0"`},
		"shorthand":         {`"~> 6.0"`, `version = "~> 6.0, <= 6.75.0"`},
		"aliases, version":  {"{\n    source = \"hashicorp/aws\"\n    version = \"~> 6.0\" # lower\n    configuration_aliases = [aws.west]\n  }", `version = "~> 6.0, <= 6.75.0"`},
		"exact pin":         {`{ source = "hashicorp/aws", version = "6.70.0" }`, ""},
		"exact pin with =":  {`{ source = "hashicorp/aws", version = "= 6.70.0" }`, ""},
		"pin at the bound":  {`{ source = "hashicorp/aws", version = "6.75.0" }`, ""},
		"an older bound":    {`{ source = "hashicorp/aws", version = ">= 5.0, <= 6.0.0" }`, ""},
		"already capped":    {`{ source = "hashicorp/aws", version = "~> 6.0, <= 6.75.0" }`, ""},
		"another publisher": {`{ source = "acme/aws", version = "~> 6.0" }`, ""},
		"no version":        {`{ source = "acme/aws" }`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "", errors.New("registry down"))
			original := "terraform {\n  required_providers {\n    aws = " + tc.entry + "\n  }\n}\n"
			dir := writeTree(t, map[string]string{"main.tf": original})
			got := overrideOf(t, dir)
			if tc.want == "" {
				if got != "" {
					t.Errorf("wrote an override:\n%s", got)
				}
			} else {
				if !strings.Contains(got, tc.want) || !strings.Contains(got, `source  = "hashicorp/aws"`) {
					t.Fatalf("lacks %q:\n%s", tc.want, got)
				}
				if _, err := hclfile.Parse("override.tf", []byte(got)); err != nil {
					t.Errorf("does not parse: %v", err)
				}
				if again := overrideOf(t, dir); again != got {
					t.Errorf("a second pass changed it:\n%s", again)
				}
			}
			if after := read(t, dir, "main.tf"); after != original {
				t.Errorf("the file changed:\n%s", after)
			}
		})
	}
}

// A constraint the cap leaves admitting nothing, or that can't be read,
// stops the run before init, and changes nothing.
func TestUncappableConstraintFails(t *testing.T) {
	for name, entry := range map[string]string{
		"above the bound":    `{ source = "hashicorp/aws", version = "~> 6.80" }`,
		"exact pin above":    `{ source = "hashicorp/aws", version = "6.80.0" }`,
		"pessimistic beyond": `{ source = "hashicorp/aws", version = "~> 7.0" }`,
		"not a literal":      `{ source = "hashicorp/aws", version = var.v }`,
	} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "", errors.New("registry down"))
			original := "terraform {\n  required_providers {\n    aws = " + entry + "\n  }\n}\n"
			dir := writeTree(t, map[string]string{"main.tf": original})
			before := snapshot(t, dir)
			_, err := Dir(t.Context(), dir)
			if err == nil || !strings.Contains(err.Error(), "--lift-hashicorp-hold") {
				t.Fatalf("error %v, want one that names --lift-hashicorp-hold", err)
			}
			if after := snapshot(t, dir); !maps.Equal(after, before) {
				t.Errorf("changed files although it failed:\n%v", after)
			}
		})
	}
}

// A constraint that the cap leaves admitting nothing names the flag that
// lifts the hold, and the version that can't be held.
func TestImpossibleConstraintError(t *testing.T) {
	dir := writeTree(t, map[string]string{"main.tf": "terraform {\n  required_providers {\n    aws = { source = \"hashicorp/aws\", version = \"~> 7.0\" }\n  }\n}\n"})
	_, err := Dir(t.Context(), dir)
	if err == nil || !strings.Contains(err.Error(), "--lift-hashicorp-hold") || !strings.Contains(err.Error(), "~> 7.0") || !strings.Contains(err.Error(), "6.75.0") {
		t.Fatalf("error %v", err)
	}
}

// What terraform init sees is the root's constraint with the cap, and
// everything else about the root is what its files were: after the init,
// whether it succeeded or failed, no override is left and no file differs,
// so versions.tf, as written out, keeps the repository's constraint.
func TestWrittenFilesKeepTheirConstraints(t *testing.T) {
	versions := "terraform {\n  required_version = \">= 1.9, < 2.0\"\n  required_providers {\n    aws    = \"~> 6.0\"\n    random = { source = \"hashicorp/random\", version = \"~> 3.0\" }\n  }\n}\n"
	for name, initErr := range map[string]error{"init succeeds": nil, "init fails": errors.New("boom")} {
		t.Run(name, func(t *testing.T) {
			withLookup(t, "3.7.0", nil)
			dir := writeTree(t, map[string]string{"versions.tf": versions, "main.tf": "module \"m\" {\n  source = \"./m\"\n}\n", "m/main.tf": "resource \"null_resource\" \"n\" {}\n"})
			before := snapshot(t, dir)
			var seen string
			err := tfrun.Init(t.Context(), failingInit{moduleInit{dir: dir, inits: new(int), installs: new(int), seen: &seen}, initErr})
			if !errors.Is(err, initErr) {
				t.Fatalf("error %v, want %v", err, initErr)
			}
			for _, want := range []string{`version = "~> 6.0, <= 6.75.0"`, `version = "~> 3.0, <= 3.7.0"`, `version = "<= 3.7.0"`} {
				if !strings.Contains(seen, want) {
					t.Errorf("init saw no %q:\n%s", want, seen)
				}
			}
			if after := snapshot(t, dir); !maps.Equal(after, before) {
				t.Errorf("files differ after the init:\n%v\nwas:\n%v", after, before)
			}
		})
	}
}

// failingInit is a moduleInit whose init returns err, after it records the
// override.
type failingInit struct {
	moduleInit
	err error
}

func (f failingInit) Init(ctx context.Context, opts ...tfexec.InitOption) error {
	if err := f.moduleInit.Init(ctx, opts...); err != nil {
		return err
	}
	return f.err
}
