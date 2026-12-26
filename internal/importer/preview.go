// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

// import --policy-preview imports the selection as any import does, with
// the same calls to the cloud, but into a scratch directory under the
// output's checkpoints, with a report and checkpoints of its own, and puts
// what the policies say about the generated configuration onto the entries
// of the selection file. An import with --resume takes over from there each
// root that would be generated from the same resources and options.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// previewDir is the scratch output of --policy-preview under out.
func previewDir(out string) string {
	return filepath.Join(out, CheckpointDir, "preview")
}

// checkPolicyPreview rejects --policy-preview where it has nothing to
// preview, or can't keep the preview apart from the output.
func checkPolicyPreview(options Options) error {
	if !options.PolicyPreview {
		return nil
	}
	switch {
	case options.discovers():
		return errors.New("--policy-preview is for import: discover judges the selection file's entries with --policy already")
	case options.Selection == "":
		return errors.New("--policy-preview needs --selection: it writes what the policies find onto the entries of a selection file")
	case len(options.Policies) == 0:
		return errors.New("--policy-preview needs --policy: the directories of the OPA policies to run on the generated configuration")
	case options.Roots != RootsFresh:
		return fmt.Errorf("--policy-preview generates in a scratch directory of its own, which has no roots to %s: leave --%s out", options.Roots, options.Roots)
	}
	has, err := gate.HasGeneratedRules(options.Policies)
	if err != nil {
		return fmt.Errorf("--policy: %w", err)
	}
	if !has {
		return fmt.Errorf("--policy-preview: the policies have rules in package %s only, which judge the selection file's entries: import and discover run them without a preview", gate.InventoryNamespace)
	}
	return nil
}

// startPreview locks the output directory and turns options into those of a
// preview, which writes into the scratch directory under it instead.
func (r *Run) startPreview(options *Options) error {
	if err := r.lockOut(*options); err != nil {
		return &ExitError{Code: report.ExitCouldNotRun, Err: err}
	}
	out := previewDir(options.Out)
	if err := fsutil.MkdirPrivate(out); err != nil {
		return &ExitError{Code: report.ExitCouldNotRun, Err: err}
	}
	// Nothing of it, nor the lock beside it, is for a repository, and the
	// output directory may not have its .gitignore yet.
	for _, dir := range []string{filepath.Dir(out), out} {
		if err := fsutil.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0o644); err != nil {
			return &ExitError{Code: report.ExitCouldNotRun, Err: err}
		}
	}
	if err := prunePreview(options.Out); err != nil {
		return &ExitError{Code: report.ExitCouldNotRun, Err: err}
	}
	options.previewOf, options.Out = options.Out, out
	r.options = *options
	return nil
}

// previewRoot decides what a preview does with the root in dir, in its
// scratch directory under out: it keeps the one an earlier preview sealed
// from fp, and otherwise removes what that left and generates it afresh.
func previewRoot(out, dir, fp string) (rootDecision, error) {
	scratch := previewDir(out)
	root, err := openPreviewRoot(out, dir, fp)
	if err != nil {
		logging.Infof("%s: generating it afresh: %v", dir, err)
	} else if root != nil {
		return rootDecision{mode: rootResumed, result: root.result}, nil
	}
	paths := []string{rootCheckpoints.path(scratch, dir)}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return rootDecision{}, err
	}
	for _, e := range entries {
		if !e.IsDir() && e.Name() != ".gitignore" {
			paths = append(paths, filepath.Join(dir, e.Name()))
		}
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return rootDecision{}, err
		}
	}
	return rootDecision{mode: rootFresh}, nil
}

// adoptPreview copies into dir, under out, the root a preview generated
// there from fp, with the local modules it calls, and returns its result,
// so that --resume takes it as generated. It does so only where the preview's
// root is as this machine sealed it, no import has written the root, and no
// module there differs: otherwise, and without such a preview, the result
// is nil.
func adoptPreview(out, dir, fp string) (*engine.Result, error) {
	scratch := previewDir(out)
	from := filepath.Join(scratch, filepath.FromSlash(relativePath(out, dir)))
	declined := func(why any) {
		logging.Infof("%s: not taken from the policy preview, so generated as without one: %v", dir, why)
	}
	root, err := openPreviewRoot(out, from, fp)
	if err != nil {
		declined(err)
		return nil, nil
	}
	if root == nil {
		return nil, nil
	}
	if merged, err := premerged(out, dir); err != nil || merged {
		return nil, err
	}
	onDisk, err := inspectRoot(out, dir, dir)
	if err != nil || onDisk.checkpointed || len(onDisk.names) > 0 || len(onDisk.foreign) > 0 {
		return nil, err
	}
	// Every import writes its own backend, or has none.
	delete(root.files, BackendFileName)
	for name := range root.files {
		if exists, err := fileExists(filepath.Join(dir, name)); err != nil || exists {
			if exists {
				declined(filepath.Join(dir, name) + " already exists")
			}
			return nil, err
		}
	}
	// The modules to copy, decided before anything is written. A module is
	// named after its content, so one already there has to be the same.
	missing := map[string]map[string]sealedFile{}
	for source, files := range root.modules {
		to := filepath.Join(dir, filepath.FromSlash(source))
		if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
			missing[to] = files
		} else if !sameFiles(to, files) {
			declined(to + " differs from the preview's module")
			return nil, nil
		}
	}
	// Before any file: a copy that stops leaves a root --resume generates.
	if err := saveCheckpoint(out, dir, fp, nil); err != nil {
		return nil, err
	}
	if err := writeSealed(dir, root.files); err != nil {
		return nil, err
	}
	for to, files := range missing {
		if err := writeSealed(to, files); err != nil {
			return nil, err
		}
	}
	if err := writeGitignore(out); err != nil {
		return nil, err
	}
	logging.Infof("%s: taken from the policy preview", dir)
	return root.result, saveCheckpoint(out, dir, fp, root.result)
}

// writeSealed writes files into dir, with their modes.
func writeSealed(dir string, files map[string]sealedFile) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, f := range files {
		if err := fsutil.WriteFile(filepath.Join(dir, name), f.content, f.mode); err != nil {
			return err
		}
	}
	return nil
}

// judgePreview writes onto the entries of the selection file what the
// policies said about the entries and about the configuration the preview
// generated, and logs it.
func (r *Run) judgePreview(ctx context.Context, options Options) error {
	ctx, cancel := context.WithTimeout(ctx, judgeTimeout)
	defer cancel()
	f, err := selection.Load(options.Selection)
	if err != nil {
		return fmt.Errorf("--selection: %w", err)
	}
	// The gate's own findings on the roots, of the policies alone.
	found := slices.DeleteFunc(slices.Clone(r.report.Findings), func(finding report.Finding) bool { return finding.Scanner != gate.ConftestBinary })
	unmatched, err := policycheck.Preview(ctx, policyEngine, f, options.Policies, found)
	if err != nil {
		return fmt.Errorf("--policy-preview: could not judge the selection file's entries, so %s is unchanged: %w", options.Selection, err)
	}
	if err := f.Save(options.Selection); err != nil {
		return err
	}
	if err := sweepOutput(options.Out, options.Selection); err != nil {
		return err
	}
	logging.Info(policycheck.Summarize(f).Line())
	logging.Infof("policy preview: %d findings on the generated configuration, %d of them on no entry of %s; the findings are on its entries, and nothing was written to %s but %s", len(found), len(unmatched), options.Selection, options.previewOf, previewDir(options.previewOf))
	for _, finding := range unmatched {
		logging.Infof("  %s %s: [%s] %s", finding.Root, finding.Address, finding.Rule, finding.Message)
	}
	inModules := 0
	for _, d := range r.report.Directories {
		for _, m := range d.Modules {
			if m.Declined == "" {
				inModules += len(m.Resources)
			}
		}
	}
	if inModules > 0 {
		logging.Warnf("policy preview: %d resources are written as module calls, whose insides the policies don't see: pass --modules none to the preview and the import to judge them", inModules)
	}
	if len(r.failures) > 0 {
		logging.Warnf("policy preview: some resources weren't generated, so weren't judged")
	}
	logging.Infof("to import with what the preview generated, run the same command without --policy-preview and with --resume")
	return nil
}
