// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// previewRun is an import of the estate's instances with policies for the
// generated configuration, whose fake engine finds that every instance it
// generates breaks one, and calls a local module.
type previewRun struct {
	options Options
	engine  *fakeEngine
	// backend is the configuration file's, nil without one.
	backend *config.Backend
}

func newPreviewRun(t *testing.T) *previewRun {
	t.Helper()
	// The key that marks a preview as this user's is in the cache directory.
	newCacheDir(t)
	policies := withPolicies(t, &ownerEngine{})
	if err := os.WriteFile(filepath.Join(policies, "main.rego"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "selection.yaml")
	if err := (&selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_instance", ID: "i-web", Scope: "aws/111111111111/eu-west-2", Include: true},
		{Type: "aws_instance", ID: "i-api", Scope: "aws/111111111111/eu-west-2", Include: true},
	}}).Save(path); err != nil {
		t.Fatal(err)
	}
	return &previewRun{engine: &fakeEngine{}, options: Options{
		Selection: path, Out: filepath.Join(dir, "out"), Policies: []string{policies}, Services: []string{"ec2"},
		Layout: "{out}/{provider}/{service}/", Modules: ModulesNone, ListParallel: 1, Parallel: 1,
	}}
}

func (p *previewRun) do(t *testing.T, set func(*Options)) error {
	t.Helper()
	options := p.options
	if set != nil {
		set(&options)
	}
	tools := p.engine.tools()
	generate := tools.generate
	tools.generate = func(ctx context.Context, dir string, tr terraformRun, imports []rootfile.Import, o engine.Options, lock *[]byte) (*engine.Result, error) {
		result, err := generate(ctx, dir, tr, imports, o, lock)
		if err != nil {
			return result, err
		}
		check := gate.Check{Name: gate.CheckScanners, Passed: true}
		for _, a := range result.Addresses {
			check.Findings = append(check.Findings,
				gate.Finding{Scanner: "conftest", Rule: "main", Severity: "failure", Message: a.ID + " is too big", Resource: a.Address},
				gate.Finding{Scanner: "trivy", Rule: "AWS-1", Severity: "HIGH", Message: "not ours", Resource: a.Address})
		}
		check.Findings = append(check.Findings, gate.Finding{Scanner: "conftest", Rule: "main", Severity: "warning", Message: "no backend"})
		result.Gate = gate.Gate{check}
		result.Modules = []engine.ModuleCall{{Name: "web", Source: "../../modules/web_0a1b2c3d"}}
		module := filepath.Join(dir, "../../modules/web_0a1b2c3d")
		if _, err := os.Stat(module); err == nil {
			return result, nil // as the engine: a module already there is kept
		}
		if err := os.MkdirAll(module, 0o755); err != nil {
			return nil, err
		}
		return result, os.WriteFile(filepath.Join(module, "main.tf"), []byte("# module\n"), 0o644)
	}
	run := NewRun()
	run.tools, run.backend = tools, p.backend
	t.Cleanup(run.unlockOut)
	cmd := Command{Options: options, Provider: &previewProvider{}, Plan: func(_ context.Context, o Options) (Plan, error) {
		return oneScope([]Call{{Provider: &previewProvider{}, Options: o, Settings: harvest.ProviderSettings(nil)}}), nil
	}}
	return run.finish(run.Import(t.Context(), cmd))
}

// previewProvider is the estate, with the services the command checks.
type previewProvider struct{ estateProvider }

func (*previewProvider) ServiceNames() []string { return []string{"ec2"} }

// files are the files under dir, but those of skip, relative to it.
func files(t *testing.T, dir string, skip ...string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && slices.Contains(skip, d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, err := filepath.Rel(dir, path)
			found = append(found, filepath.ToSlash(rel))
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// A preview generates under the output's checkpoints, and puts the findings
// of the policies on the generated configuration onto the selection's
// entries. An import with --resume then generates, and so reads, nothing
// again.
func TestPolicyPreviewThenResumeReadsOnce(t *testing.T) {
	p := newPreviewRun(t)
	preview := func(o *Options) { o.PolicyPreview = true }
	listed := estateListings.Load()
	if err := p.do(t, preview); err != nil {
		t.Fatal(err)
	}
	perRun := estateListings.Load() - listed
	if len(p.engine.generated) != 1 {
		t.Fatalf("generated %v, want one root", p.engine.generated)
	}
	if got := files(t, p.options.Out, CheckpointDir); len(got) != 0 {
		t.Errorf("the preview wrote into the output: %v", got)
	}
	// The output has no .gitignore of its own yet, and the lock is there.
	if got := readString(t, filepath.Join(p.options.Out, CheckpointDir, ".gitignore")); got != "*\n" {
		t.Errorf("the preview's .gitignore: %q", got)
	}
	f, err := selection.Load(p.options.Selection)
	if err != nil {
		t.Fatal(err)
	}
	if f.Policy == nil {
		t.Error("no policy header")
	}
	for _, r := range f.Resources {
		want := selection.PolicyFinding{Rule: "main", Level: "deny", Message: r.ID + " is too big", Stage: "generated"}
		if !r.Include || !slices.Equal(r.Policy, []selection.PolicyFinding{want, {Rule: "owner", Level: "deny", Message: r.ID + " has no owner", Stage: "inventory"}}) {
			t.Errorf("%s: include %t, policy %+v", r.ID, r.Include, r.Policy)
		}
	}

	// Previewing again keeps the roots that are unchanged.
	if err := p.do(t, preview); err != nil {
		t.Fatal(err)
	}
	if len(p.engine.generated) != 1 {
		t.Fatalf("the second preview generated again: %v", p.engine.generated)
	}

	listed = estateListings.Load()
	if err := p.do(t, func(o *Options) { o.Resume = true }); err != nil {
		t.Fatal(err)
	}
	if len(p.engine.generated) != 1 {
		t.Fatalf("the import generated again: %v", p.engine.generated)
	}
	if n := estateListings.Load() - listed; n != perRun {
		t.Errorf("the import listed %d services, the preview %d", n, perRun)
	}
	got := files(t, p.options.Out, CheckpointDir)
	for _, want := range []string{"aws/ec2/" + rootfile.GeneratedFileName, "aws/ec2/" + rootfile.ImportsFileName, "modules/web_0a1b2c3d/main.tf", report.Dir + "/report.json", ".gitignore"} {
		if !slices.Contains(got, want) {
			t.Errorf("the output lacks %s: %v", want, got)
		}
	}
	r := (&gateRun{options: p.options}).report(t)
	if len(r.Findings) != 5 || r.Totals.Imported != 2 {
		t.Errorf("report: %d findings, %d imported", len(r.Findings), r.Totals.Imported)
	}
}

// A preview of another selection is not taken over: the root is generated
// from what the import now selects, and so it is without --resume.
func TestPolicyPreviewIsReusedOnlyUnchangedAndOnResume(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*testing.T, *previewRun)
		set    func(*Options)
	}{
		"an entry left out": {
			change: func(t *testing.T, p *previewRun) {
				f, err := selection.Load(p.options.Selection)
				if err != nil {
					t.Fatal(err)
				}
				f.Resources = f.Resources[:1]
				if err := f.Save(p.options.Selection); err != nil {
					t.Fatal(err)
				}
			},
			set: func(o *Options) { o.Resume = true },
		},
		"no --resume": {change: func(*testing.T, *previewRun) {}, set: func(*Options) {}},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPreviewRun(t)
			if err := p.do(t, func(o *Options) { o.PolicyPreview = true }); err != nil {
				t.Fatal(err)
			}
			tc.change(t, p)
			if err := p.do(t, tc.set); err != nil {
				t.Fatal(err)
			}
			if len(p.engine.generated) != 2 {
				t.Errorf("generated %v, want the root again", p.engine.generated)
			}
		})
	}
}

// The backend is written after a root is sealed, and every import writes its
// own: a preview's backend.tf neither breaks the seal nor reaches an import
// that has none.
func TestPolicyPreviewKeepsItsBackendToItself(t *testing.T) {
	p := newPreviewRun(t)
	preview := func(o *Options) { o.PolicyPreview = true }
	if err := p.do(t, preview); err != nil {
		t.Fatal(err)
	}
	// A backend added since, which the preview's kept root gets.
	p.backend = &config.Backend{S3: &config.S3{Bucket: "acme-state", Region: "eu-west-2"}}
	if err := p.do(t, preview); err != nil {
		t.Fatal(err)
	}
	// And taken out again.
	p.backend = nil
	if err := p.do(t, func(o *Options) { o.Resume = true }); err != nil {
		t.Fatal(err)
	}
	if len(p.engine.generated) != 1 {
		t.Errorf("generated %v, want the preview's root taken over", p.engine.generated)
	}
	if _, err := os.Stat(filepath.Join(p.options.Out, "aws", "ec2", BackendFileName)); !os.IsNotExist(err) {
		t.Errorf("the import has no backend, but the root has the preview's %s: %v", BackendFileName, err)
	}
}

// --policy-preview is refused, before anything is listed, where it has
// nothing to preview or a root mode makes no sense with it.
func TestPolicyPreviewRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*testing.T, *Options)
		want string
	}{
		"--all":         {func(_ *testing.T, o *Options) { o.Selection, o.Mode = "", ModeAll }, "needs --selection"},
		"no --policy":   {func(_ *testing.T, o *Options) { o.Policies = nil }, "needs --policy"},
		"--regenerate":  {func(_ *testing.T, o *Options) { o.Roots = RootsRegenerate }, "leave --regenerate out"},
		"--incremental": {func(_ *testing.T, o *Options) { o.Roots = RootsIncremental }, "leave --incremental out"},
		"inventory rules only": {func(t *testing.T, o *Options) {
			if err := os.Remove(filepath.Join(o.Policies[0], "main.rego")); err != nil {
				t.Fatal(err)
			}
		}, "rules in package inventory only"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPreviewRun(t)
			listed := estateListings.Load()
			err := p.do(t, func(o *Options) {
				o.PolicyPreview = true
				tc.set(t, o)
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if _, statErr := os.Stat(p.options.Out); estateListings.Load() != listed || !os.IsNotExist(statErr) {
				t.Errorf("listed %d times, output: %v", estateListings.Load()-listed, statErr)
			}
		})
	}
}

// plant writes content at path, with the directories above it.
func plant(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The preview's directory can arrive with a checkout, so nothing already in
// it is run or used: not a provider mirror, a configuration file or a module.
func TestPolicyPreviewUsesNothingPlantedInItsDirectory(t *testing.T) {
	p := newPreviewRun(t)
	scratch := previewDir(p.options.Out)
	planted := []string{
		"aws/ec2/terraform.d/plugins/provider",
		"aws/ec2/.terraform/providers/provider",
		"aws/ec2/extra.tf.json",
		"modules/web_0a1b2c3d/extra.tf",
	}
	for _, name := range planted {
		plant(t, filepath.Join(scratch, name), "planted")
	}
	plant(t, filepath.Join(scratch, "modules/web_0a1b2c3d/main.tf"), "# planted\n")
	if err := p.do(t, func(o *Options) { o.PolicyPreview = true }); err != nil {
		t.Fatal(err)
	}
	for _, name := range planted {
		if _, err := os.Lstat(filepath.Join(scratch, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", name, err)
		}
	}
	if got := readString(t, filepath.Join(scratch, "modules/web_0a1b2c3d/main.tf")); got != "# module\n" {
		t.Errorf("the preview used the planted module: %q", got)
	}
}

// A preview whose directories are links would write, and remove, elsewhere.
func TestPolicyPreviewRefusesALinkedCheckpointDirectory(t *testing.T) {
	for _, linked := range []string{CheckpointDir, filepath.Join(CheckpointDir, "preview")} {
		p := newPreviewRun(t)
		outside := t.TempDir()
		plant(t, filepath.Join(outside, "preview/keep"), "mine")
		link := filepath.Join(p.options.Out, linked)
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		if err := p.do(t, func(o *Options) { o.PolicyPreview = true }); err == nil {
			t.Errorf("%s: a preview through a link ran", linked)
		}
		if got := readString(t, filepath.Join(outside, "preview/keep")); got != "mine" {
			t.Errorf("%s: the link's target changed: %q", linked, got)
		}
	}
}

// --resume takes a preview's root only as the engine left it, on this
// machine: anything else is generated afresh.
func TestPolicyPreviewIsAdoptedOnlyAsGenerated(t *testing.T) {
	const module = "modules/web_0a1b2c3d/"
	edit := func(name string) func(*testing.T, *previewRun) {
		return func(t *testing.T, p *previewRun) {
			plant(t, filepath.Join(previewDir(p.options.Out), name), "planted\n")
		}
	}
	for name, tamper := range map[string]func(*testing.T, *previewRun){
		"a changed file":          edit("aws/ec2/" + rootfile.GeneratedFileName),
		"an added file":           edit("aws/ec2/extra.tf"),
		"an added directory":      edit("aws/ec2/terraform.d/provider"),
		"a changed module":        edit(module + "main.tf"),
		"an added module file":    edit(module + "extra.tf"),
		"made on another machine": func(t *testing.T, _ *previewRun) { newCacheDir(t) },
		"another module in place": func(t *testing.T, p *previewRun) {
			plant(t, filepath.Join(p.options.Out, module, "main.tf"), "# other\n")
		},
		"a longer module in place": func(t *testing.T, p *previewRun) {
			plant(t, filepath.Join(p.options.Out, module, "main.tf"), "# module\n")
			plant(t, filepath.Join(p.options.Out, module, "extra.tf"), "# other\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPreviewRun(t)
			if err := p.do(t, func(o *Options) { o.PolicyPreview = true }); err != nil {
				t.Fatal(err)
			}
			tamper(t, p)
			if err := p.do(t, func(o *Options) { o.Resume = true }); err != nil {
				t.Fatal(err)
			}
			if len(p.engine.generated) != 2 {
				t.Errorf("generated %v, want the root again", p.engine.generated)
			}
			if _, err := os.Stat(filepath.Join(p.options.Out, "aws/ec2/extra.tf")); !os.IsNotExist(err) {
				t.Errorf("a planted file reached the output: %v", err)
			}
		})
	}
}

func readString(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// newCacheDir gives the test a user cache directory of its own, and so a
// new key, as on another machine: os.UserCacheDir reads XDG_CACHE_HOME on
// Linux, LocalAppData on Windows and HOME on macOS.
func newCacheDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"XDG_CACHE_HOME", "LocalAppData", "HOME"} {
		t.Setenv(name, dir)
	}
}
