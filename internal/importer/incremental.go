// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/incremental"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// addToRoot adds to dir, a root an earlier import generated in full (see
// listedCall.decideRoot), the resources of imports it doesn't have yet
// (see incremental.Existing and engine.Add), generating them in a staging
// directory under the output's checkpoints.
// It records the others as excluded, and what the root has that is no
// longer in the cloud (see listedHere.notInCloud), and returns the
// resources it added, the result, and what the root then holds for its
// checkpoint, with its README, which names what is gone too. With
// removeGone, it makes the root forget what is gone (see
// incremental.Forget), once what is new is added. Neither
// result is set if nothing is new, but for what the root holds where it
// forgot what was gone. What an earlier import left out of the root and
// the root still lacks (see stillLeftOut) is in the Rejected of the
// result of what it added, which is set for that alone too; the
// checkpoint's doesn't gain it again. On an error, the resources returned
// are those the error failed: every one of imports until it knows which
// are new.
func (c *callRecorder) addToRoot(ctx context.Context, dir string, imports []rootfile.Import, opts engine.Options, tr terraformRun, removeGone bool) ([]rootfile.Import, *engine.Result, *engine.Result, error) {
	r := c.run
	out := r.options.Out
	previous, err := checkpointResult(out, dir)
	if err != nil {
		return imports, nil, nil, err
	}
	existing, err := incremental.Existing(dir, previous)
	if err != nil {
		return imports, nil, nil, err
	}
	// What the root has that the listing didn't find, where it lists all
	// there is, is gone: the root's next plan would create it again.
	gone := c.here.notInCloud(existing)
	c.recordNotInCloud(dir, gone, removeGone)
	if len(existing) == 0 && len(r.options.ManagedState) == 0 {
		return imports, nil, nil, fmt.Errorf("%s has configuration, but neither its import blocks nor a checkpoint of the import that generated it say which resources it has: pass --managed-state with its state, so that the import leaves them out", dir)
	}
	owned := previouslyOwned(previous, opts)
	rejected, err := stillLeftOut(dir, previous)
	if err != nil {
		return imports, nil, nil, err
	}
	var added []rootfile.Import
	var left []engine.Rejection
	var leftImports []rootfile.Import
	for _, imp := range imports {
		key := engine.ResourceKey(imp.Type, imp.ID)
		if rej, ok := rejected[key]; ok {
			left = append(left, rej)
			leftImports = append(leftImports, imp)
			continue
		}
		if _, ok := existing[key]; ok {
			r.report.Exclude(c.scope, imp.Type, imp.ID, report.InRoot())
			continue
		}
		if owner, ok := owned[key]; ok {
			r.report.Exclude(c.scope, imp.Type, imp.ID, ownedByTags(owner))
			continue
		}
		added = append(added, imp)
	}
	// An error fails what was left out too, so that nothing goes without
	// an outcome.
	failed := slices.Concat(added, leftImports)
	if len(added) == 0 {
		logging.Infof("%s: nothing new to add (--incremental)", dir)
		holds, err := c.forgetGone(dir, previous, nil, gone, removeGone)
		if err != nil {
			return failed, nil, nil, err
		}
		return nil, withLeftOut(nil, left), holds, nil
	}
	logging.Infof("adding %d new resources to %s (--incremental)", len(added), dir)
	staging := stagingDir(out, dir)
	tf, err := tr.in(staging)
	if err != nil {
		return failed, nil, nil, err
	}
	if err := c.lockStaging(staging, dir); err != nil {
		return failed, nil, nil, err
	}
	rootTF, err := tr.in(dir)
	if err != nil {
		return failed, nil, nil, err
	}
	result, err := r.tools.add(ctx, tf, rootTF, staging, dir, added, opts, existing)
	if err != nil {
		// What staging generated may hold secrets in the clear: Add removes
		// it only once it is done.
		return failed, nil, nil, errors.Join(err, os.RemoveAll(staging))
	}
	if r.lock == nil {
		r.lock, _ = os.ReadFile(filepath.Join(dir, tfrun.LockFileName))
	}
	holds, err := c.forgetGone(dir, previous, result, gone, removeGone)
	if err != nil {
		return failed, nil, nil, err
	}
	return added, withLeftOut(result, left), holds, nil
}

// lockStaging gives staging the provider versions of the root in dir, else
// those the run's other roots have.
func (c *callRecorder) lockStaging(staging, dir string) error {
	lock := c.run.lock
	if content, err := os.ReadFile(filepath.Join(dir, tfrun.LockFileName)); err == nil {
		lock = content
	}
	if lock == nil {
		return nil
	}
	return os.WriteFile(filepath.Join(staging, tfrun.LockFileName), lock, 0o644)
}

// stillLeftOut returns, by type and import ID, what the import that
// generated the root in dir, or one that added to it, left out as
// Terraform rejected it, and the root still lacks: no import block of the
// root imports it, and no other resource's block is at its address, as
// one the user moved back is once its import block is deleted.
// --incremental doesn't try these again: rejected.hcl, where their blocks
// are, may hold the user's edits.
func stillLeftOut(dir string, previous *engine.Result) (map[engine.External]engine.Rejection, error) {
	if previous == nil || len(previous.Rejected) == 0 {
		return nil, nil
	}
	imported, err := incremental.Existing(dir, nil)
	if err != nil {
		return nil, err
	}
	blocks, err := incremental.ResourceAddresses(dir)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, address := range imported {
		taken[address] = true
	}
	for _, imp := range previous.Imported {
		taken[imp.Type+"."+imp.Name] = true
	}
	left := map[engine.External]engine.Rejection{}
	for _, rej := range previous.Rejected {
		key := engine.ResourceKey(engine.AddressType(rej.Address), rej.ID)
		_, importedNow := imported[key]
		if importedNow || blocks[rej.Address] && !taken[rej.Address] {
			continue
		}
		rej.Errors = append([]string{fmt.Sprintf("an earlier import left it out, and --incremental doesn't try it again: fix its blocks in %s and move them into the root, leave it out with your selection file, or generate the root again with --regenerate, which overwrites your edits", rootfile.RejectedFileName)}, rej.Errors...)
		left[key] = rej
	}
	return left, nil
}

// withLeftOut returns added, the result of what was added to a root, if
// any, with left, what an earlier import left out of it, as rejected too,
// for the report; added itself if left is empty.
func withLeftOut(added *engine.Result, left []engine.Rejection) *engine.Result {
	if len(left) == 0 {
		return added
	}
	result := &engine.Result{}
	if added != nil {
		clone := *added
		result = &clone
	}
	result.Rejected = append(slices.Clip(result.Rejected), left...)
	return result
}

// forgetGone returns what the root in dir holds, as previous, the result
// of the import that generated it, with added, what this one added, if
// any; nil if previous is nil and nothing was added. It first has the
// root forget gone, the resources of the root no longer in the cloud, if
// removeGone (see incremental.Forget), and rewrites the root's README,
// which names what is gone, or forgotten, still, if there is an earlier
// result: without it, the README stays as it is.
func (c *callRecorder) forgetGone(dir string, previous, added *engine.Result, gone []rootfile.Import, removeGone bool) (*engine.Result, error) {
	var forgotten []rootfile.Import
	if removeGone && len(gone) > 0 {
		var err error
		if err = editRoot(c.run.options.Out, dir, func() (err error) {
			forgotten, gone, err = incremental.Forget(dir, gone)
			return err
		}); err != nil {
			return nil, err
		}
		c.recordForgotten(dir, forgotten)
	}
	holds := previous
	if added != nil {
		holds = previous.With(added)
	}
	if holds == nil || previous == nil {
		return holds, nil
	}
	if added == nil {
		clone := *previous
		holds = &clone
	}
	holds = holds.Without(forgotten)
	holds.NotInCloud = gone
	holds.Forgotten = forgotten
	if added == nil && len(forgotten) == 0 {
		// Nothing changed in the root.
		return nil, nil
	}
	edited, err := editedReadme(c.run.options.Out, dir)
	if err != nil {
		return nil, err
	}
	if edited {
		w := fmt.Sprintf("%s was changed since the import wrote it: kept as it is, so it doesn't say what this import changed. Delete it, and the next import that changes the root writes it again", filepath.Join(dir, rootfile.ReadmeFileName))
		logging.Warnf("%s", w)
		c.run.report.AddWarning(w)
		return holds, nil
	}
	return holds, c.run.tools.writeReadme(dir, holds)
}

// previouslyOwned returns, by type and import ID, who manages each
// resource the import that generated a root left out because its tags,
// as Terraform generated them, say another tool manages it (see
// engine.Result.Owned): the listing may not see those tags, so without
// this every incremental import would generate those resources again only
// to leave them out again. None are returned when opts keep owned
// resources, and a resource opts keep is left to generate. Resources are
// told apart as in a root (see engine.ResourceKey), so that one whose ID
// ends with another ?api-version= than the checkpoint's is still the same.
func previouslyOwned(previous *engine.Result, opts engine.Options) map[engine.External]engine.Owner {
	if previous == nil || opts.IncludeOwned {
		return nil
	}
	kept := map[engine.External]bool{}
	for k := range opts.KeepOwned {
		if typ, id, ok := strings.Cut(k, " "); ok {
			kept[engine.ResourceKey(typ, id)] = true
		}
	}
	owned := map[engine.External]engine.Owner{}
	for _, o := range previous.Owned {
		key := engine.ResourceKey(engine.AddressType(o.Address), o.ID)
		if kept[key] {
			continue
		}
		owned[key] = o.Owner
	}
	return owned
}

// stagingDir is where an incremental import into dir generates what it
// adds, a directory of its own under the output's checkpoints, which
// engine.Add empties: at dir's path relative to the output, or, as
// --layout need not put dir under the output, at a hash of dir's
// path when the relative path would lead out of there.
func stagingDir(out, dir string) string {
	base := filepath.Join(out, CheckpointDir, "incremental")
	if rel, err := filepath.Rel(out, dir); err == nil && rel != "." && !filepath.IsAbs(rel) {
		staging := filepath.Join(base, rel)
		inside, err := filepath.Rel(base, staging)
		if err == nil && inside != "." && inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
			return staging
		}
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(filepath.Clean(dir))))
	return filepath.Join(base, hex.EncodeToString(sum[:])[:16])
}

// leaveOutHeld removes from byDir the imports of what another root holds
// (see outputIndex.heldElsewhere), recording each as excluded, with the root, and
// drops the roots it leaves with nothing to import. It returns what it
// left out, for the roots that remain to refer to (see referToKept).
func (c *callRecorder) leaveOutHeld(byDir map[string][]rootfile.Import, held map[engine.External]string) []keptElsewhere {
	if len(held) == 0 {
		return nil
	}
	var left []keptElsewhere
	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		var kept []rootfile.Import
		for _, imp := range byDir[dir] {
			if root, ok := held[engine.ResourceKey(imp.Type, imp.ID)]; ok {
				c.run.report.Exclude(c.scope, imp.Type, imp.ID, report.InOtherRoot(root))
				left = append(left, keptElsewhere{imp: imp, root: root})
				continue
			}
			kept = append(kept, imp)
		}
		if len(kept) == 0 {
			logging.Infof("%s: each of its resources is in another root of the output (--incremental)", dir)
			delete(byDir, dir)
			continue
		}
		byDir[dir] = kept
	}
	return left
}
