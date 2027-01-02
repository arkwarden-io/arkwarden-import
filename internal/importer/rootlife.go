// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/driftpolicy"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdbound"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/incremental"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// rootMode is what a run does with one of the roots it generates (see
// listedCall.decideRoot).
type rootMode int

const (
	// rootFresh is generated into a directory no import wrote.
	rootFresh rootMode = iota
	// rootRegenerated is a root an earlier import generated, generated
	// again from scratch: with --regenerate, with --resume if that import
	// didn't finish, or with --incremental if it has no resources (see
	// claimRoot).
	rootRegenerated
	// rootResumed is kept as it is, with the result its checkpoint records
	// (--resume).
	rootResumed
	// rootIncremental is added to (--incremental, see addToRoot).
	rootIncremental
	// rootRefused is left as it was, for the decision's reason.
	rootRefused
)

// rootDecision is what a run does with one of its roots, and what it
// found on disk deciding it.
type rootDecision struct {
	mode rootMode
	// reason is why a refused root is left as it was.
	reason error
	// result is what the checkpoint of a resumed root records.
	result *engine.Result
	// premerged says the root is one its stack's merge set aside (see
	// premergeDir), and restore that an incremental import brings it back
	// first, to add to it as it was, then sets it aside again, for the
	// merge phase to merge its stack again (see mergePhase.run).
	premerged, restore bool
	// theirs are the files the user put in the directory of a restored
	// root, which stay there when it is set aside again.
	theirs []string
	// onDisk is what an earlier import left of a root generated again,
	// for claimRoot.
	onDisk rootOnDisk
	// backend is the backend.tf of a root generated again that stays as it
	// is (see keptBackend).
	backend []byte
}

// refused returns d, refused for reason.
func (d rootDecision) refused(reason error) rootDecision {
	d.mode, d.reason = rootRefused, rootRefusal{reason}
	return d
}

// rootRefusal is why a root was left as it was. Its message names the
// flag or the change that lets the root be generated, so checkFailures
// doesn't point at --allow-partial for it.
type rootRefusal struct{ error }

func (r rootRefusal) Unwrap() error { return r.error }

// decideRoot decides, once, what the call does with the root in dir, from
// fingerprint fp, by the run's mode and what earlier imports left on
// disk. A root the call's handovers leave as it was is refused (see
// handovers.refusal); with --resume, one generated from fp whose files are
// there (see resumed); with --incremental, one with resources is
// added to, unless its import didn't finish: with --resume, it is
// generated again, and without, refused, as what it has was never
// checked, and may be only part of it. Any other is generated, afresh or
// again, but for one that would hand over what roots generated before it
// didn't import (see handovers.refuseUnreceived), one its stack's merge
// set aside, which may be in use, without --regenerate, and
// one an earlier import's files or checkpoint refuse (see
// rootOnDisk.refusal). It returns an error only if the call can't go on.
func (c *listedCall) decideRoot(dir, fp string) (rootDecision, error) {
	out, options := c.options.Out, c.options
	if err := c.handovers.refusal(dir); err != nil {
		return rootDecision{}.refused(err), nil //nolint:nilerr // the refusal is the decision, not an error of the call
	}
	if options.previewOf != "" {
		return previewRoot(options.previewOf, dir, fp)
	}
	// A run killed during init left the hold's override, and a root this one
	// keeps or has nothing to add to gets no init that would remove it.
	if err := holdbound.RemoveLeftover(dir); err != nil {
		return rootDecision{}, err
	}
	if options.Resume {
		result, err := resumed(out, dir, fp)
		if err == nil && result == nil {
			result, err = adoptPreview(out, dir, fp)
		}
		if err != nil {
			return rootDecision{}, err
		}
		if result != nil {
			return rootDecision{mode: rootResumed, result: result}, nil
		}
	}
	set, err := premerged(out, dir)
	if err != nil {
		return rootDecision{}, err
	}
	d := rootDecision{premerged: set, restore: set && options.Roots == RootsIncremental}
	// Where the root's files are until the import brings it back.
	files := dir
	if d.restore {
		files = premergeDir(out, dir)
		blocking, err := inTheWay(files, dir)
		if err != nil {
			return rootDecision{}, err
		}
		if len(blocking) > 0 {
			d.restore = false
			return d.refused(restoreRefusal(dir, blocking)), nil
		}
	}
	if options.Roots == RootsIncremental {
		has, err := incremental.HasConfiguration(files)
		if err != nil {
			return rootDecision{}, err
		}
		if has {
			// Terraform runs in it to add to it, so what it reads there that no
			// import wrote refuses it, as it refuses any import.
			foreign, err := foreignContent(files, dir)
			if err != nil {
				return rootDecision{}, err
			}
			if len(foreign) > 0 {
				d.restore = false
				return d.refused(foreignRefusal(dir, foreign)), nil
			}
			// A root whose import didn't finish isn't one to add to: what
			// it has was never checked, and may be only part of it. With
			// --resume, it is generated again; without, it is left as it
			// was, set aside still, as is one it can't tell of.
			unfinished, err := unfinishedRoot(out, dir)
			if err == nil && !unfinished {
				d.mode = rootIncremental
				return d, nil
			}
			// A checkpoint it can't read leaves the root as it was too, with
			// --resume as without: one root's file doesn't stop the others.
			if !options.Resume || err != nil {
				d.restore = false
				if err == nil {
					err = fmt.Errorf("the import that generated %s didn't finish: generate the root again with --resume, then add to it with --incremental", dir)
				}
				return d.refused(err), nil
			}
		}
	}
	// A root an earlier import generated is generated again, from
	// scratch, with --regenerate, or with --resume if that import didn't
	// finish; a directory no import wrote is left alone. With
	// --incremental, a root gets here only if it has no resources or, with
	// --resume, its import didn't finish.
	// A root that would hand over what a root generated before it didn't
	// import is left as it was, still holding it.
	if err := c.handovers.refuseUnreceived(dir); err != nil {
		return d.refused(err), nil
	}
	if set && options.Roots != RootsRegenerate {
		return d.refused(fmt.Errorf("%s was merged into the root its stack's environments share, which may be in use: pass --regenerate to generate both again, or --incremental to add what is new", dir)), nil
	}
	if options.Roots == RootsIncremental {
		// A root with no resources, as all were rejected: the user may be
		// repairing them, which only a checkpoint it can read tells.
		changed, err := changedSince(out, dir)
		if err != nil {
			return d.refused(fmt.Errorf("can't tell what changed in %s since an import wrote it: %w; restore its checkpoint, or pass --regenerate, which overwrites what you changed", dir, err)), nil
		}
		if slices.Contains(changed, rootfile.RejectedFileName) {
			return d.refused(fmt.Errorf("%s was changed since the import wrote it, and its root has no resources to add to: move the blocks you repaired into the root, or pass --regenerate, which overwrites the file", filepath.Join(dir, rootfile.RejectedFileName))), nil
		}
	}
	return d.generated(out, dir, files, options.Resume, options.Roots != RootsFresh), nil
}

// generated returns d, deciding how the root in dir, under out, whose
// files are in files, is generated from what earlier imports left of it
// (see inspectRoot): refused, if that refuses it (see
// rootOnDisk.refusal, with resume and regenerate); else afresh, or again
// if an earlier import generated it.
func (d rootDecision) generated(out, dir, files string, resume, regenerate bool) rootDecision {
	onDisk, err := inspectRoot(out, dir, files)
	if err == nil {
		err = onDisk.refusal(dir, resume, regenerate)
	}
	if err != nil {
		return d.refused(err)
	}
	if !onDisk.checkpointed {
		d.mode = rootFresh
		return d
	}
	d.mode, d.onDisk = rootRegenerated, onDisk
	return d
}

// rootOnDisk is what earlier imports left of a root a run generates: the
// .tf files of its directory, and its checkpoint, if checkpointed, which
// holds content.
type rootOnDisk struct {
	names []string
	// foreign are the files and directories Terraform reads there that no
	// import wrote (see driftpolicy.ForeignContent).
	foreign      []string
	checkpointed bool
	content      []byte
	// c is the checkpoint, if readable; else as of a root whose import
	// didn't finish.
	c        checkpoint
	readable bool
	// path is where the checkpoint is.
	path string
}

// foreignContent returns what Terraform reads in files or dir, a root's
// directory and where its files are until an import brings it back, that no
// import wrote (see driftpolicy.ForeignContent).
func foreignContent(files, dir string) ([]string, error) {
	var names []string
	for _, d := range []string{files, dir} {
		foreign, err := driftpolicy.ForeignContent(d)
		if err != nil {
			return nil, err
		}
		names = append(names, foreign...)
	}
	return slices.Compact(slices.Sorted(slices.Values(names))), nil
}

// foreignRefusal is why the root in dir, which holds names of that kind, is
// refused.
func foreignRefusal(dir string, names []string) error {
	return fmt.Errorf("%s holds %s, which Terraform and OpenTofu read and no import by arkwarden-import wrote, and an import runs Terraform there: remove them, or use an empty output directory", dir, strings.Join(names, ", "))
}

// inspectRoot returns what earlier imports left of the root in dir, under
// out, whose files are in files: dir, or where its stack's merge set them
// aside, for a root the import is to bring back.
func inspectRoot(out, dir, files string) (rootOnDisk, error) {
	var e rootOnDisk
	var err error
	if e.names, err = tfFiles(files); err != nil {
		return e, err
	}
	if e.foreign, err = foreignContent(files, dir); err != nil {
		return e, err
	}
	stored, err := rootCheckpoints.stored(out, dir)
	if err != nil || stored == nil {
		return e, err
	}
	e.checkpointed, e.content, e.path = true, stored.content, rootCheckpoints.path(out, dir)
	if e.readable = stored.err == nil; e.readable {
		e.c = stored.c
	}
	return e, nil
}

// refusal returns why the root in dir isn't generated from what e says an
// earlier import left; nil if it is. A directory no checkpoint says an
// import wrote must hold no .tf files, so that an unrelated root is never
// overwritten. A root an earlier import generated, which may be in use,
// is generated again only with regenerate or, if that import didn't
// finish, with resume, unless no .tf file of it is left.
func (e rootOnDisk) refusal(dir string, resume, regenerate bool) error {
	if len(e.foreign) > 0 {
		return foreignRefusal(dir, e.foreign)
	}
	if !e.checkpointed {
		if len(e.names) > 0 {
			return fmt.Errorf("%s already holds %s, which no import by arkwarden-import wrote: use an empty output directory, or --incremental to add to a root an import generated", dir, strings.Join(e.names, ", "))
		}
		return nil
	}
	// Without its checkpoint, a finished root can't be told from one to
	// finish, nor hand edits from what the import wrote.
	if !e.readable && len(e.names) > 0 && !regenerate {
		return fmt.Errorf("the checkpoint %s can't be read, so what an earlier import generated in %s can't be told from what was changed since: restore the checkpoint, such as by resolving a git conflict in it, or pass --regenerate to generate the root again over its files", e.path, dir)
	}
	finished := e.c.Result != nil
	if len(e.names) > 0 && !regenerate && (finished || !resume) {
		if finished {
			return fmt.Errorf("%s is a root an earlier import generated, which may be in use: pass --regenerate to generate it again, or --incremental to add what is new to it", dir)
		}
		return fmt.Errorf("the import that generated %s didn't finish: pass --resume to generate it again", dir)
	}
	return nil
}

// CheckpointDir holds, in the output directory, a checkpoint of each root
// an import generated, so that --resume can skip it. .gitignore keeps it
// out of version control.
const CheckpointDir = ".arkwarden-import"

// checkpoint records a generated root: what it was generated from, and
// the result, for the report.
type checkpoint struct {
	Fingerprint string         `json:"fingerprint"`
	Result      *engine.Result `json:"result"`
	// Generated are the digests of the root's .tf files as the import left
	// them, by name, so that --resume can say which have changed since (see
	// changedSince).
	Generated map[string]string `json:"generated,omitempty"`
	// Seal marks a root a policy preview generated (see sealPreviewRoot).
	Seal string `json:"seal,omitempty"`
	// Pending are, while a run generates a root an earlier import
	// generated again, where that import's resources were (see
	// indexedRoot.previous), and PendingFiles the files its configuration
	// was in: the checkpoint has no result then, and a run interrupted on
	// the way would otherwise lose them.
	Pending      []engine.Managed `json:"pending,omitempty"`
	PendingFiles []string         `json:"pending_files,omitempty"`
	// PendingMoves are the moved blocks the root's moves.tf had then,
	// which the run removed with the rest.
	PendingMoves []rootfile.Move `json:"pending_moves,omitempty"`
	// PendingBackend is the backend.tf the run keeps (see keptBackend),
	// which is out of the root while it is generated.
	PendingBackend []byte `json:"pending_backend,omitempty"`
	// PendingRemoved are the removed blocks it had then.
	PendingRemoved []rootfile.Removal `json:"pending_removed,omitempty"`
}

// checkpointTree is one of the trees of checkpoints under CheckpointDir,
// each checkpoint at its root's path relative to out, with .json after
// it: the roots' (rootCheckpoints), and the merged roots' (mergeCheckpoints).
type checkpointTree[T any] struct {
	// name is the directory of the tree under CheckpointDir.
	name string
}

var (
	rootCheckpoints  = checkpointTree[checkpoint]{name: "checkpoints"}
	mergeCheckpoints = checkpointTree[mergeCheckpoint]{name: "merge"}
)

// base is where the tree is, under out.
func (t checkpointTree[T]) base(out string) string {
	return filepath.Join(out, CheckpointDir, t.name)
}

// path returns where the checkpoint of the root in dir, under out, is.
func (t checkpointTree[T]) path(out, dir string) string {
	return filepath.Join(t.base(out), filepath.FromSlash(relativePath(out, dir))+".json")
}

// dirs returns the directories of the roots the tree's checkpoints under
// out record, sorted.
func (t checkpointTree[T]) dirs(out string) ([]string, error) {
	base := t.base(out)
	var dirs []string
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		rel, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		dirs = append(dirs, filepath.Join(out, strings.TrimSuffix(rel, ".json")))
		return nil
	})
	sort.Strings(dirs)
	return dirs, err
}

// write writes c as the checkpoint of the root in dir under out.
func (t checkpointTree[T]) write(out, dir string, c T) error {
	path := t.path(out, dir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// Private, as the inventories are: a checkpoint names every resource
	// of its root.
	return fsutil.WriteFile(path, append(content, '\n'), 0o600)
}

// storedCheckpoint is a checkpoint file as it is: its content, and what
// it records, unless err says it can't be read.
type storedCheckpoint[T any] struct {
	content []byte
	c       T
	err     error
}

// checkedCheckpoint is a checkpoint that says whether what it names is
// sound.
type checkedCheckpoint interface{ validate() error }

// decodeCheckpoint decodes content into c, and checks it if it can be.
// The output directory can come from a repository, so a checkpoint is not
// trusted for the paths it names.
func decodeCheckpoint[T any](content []byte, c *T) error {
	if err := json.Unmarshal(content, c); err != nil {
		return err
	}
	if v, ok := any(c).(checkedCheckpoint); ok {
		return v.validate()
	}
	return nil
}

// stored returns the checkpoint file of the root in dir under out; nil if
// there is none. A file that isn't a checkpoint is no error here: see err.
func (t checkpointTree[T]) stored(out, dir string) (*storedCheckpoint[T], error) {
	content, err := os.ReadFile(t.path(out, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := &storedCheckpoint[T]{content: content}
	if s.err = decodeCheckpoint(content, &s.c); s.err != nil {
		var none T
		s.c = none
	}
	return s, nil
}

// read returns the checkpoint of the root in dir under out; nil if there
// is none.
func (t checkpointTree[T]) read(out, dir string) (*T, error) {
	s, err := t.stored(out, dir)
	if err != nil || s == nil {
		return nil, err
	}
	if s.err != nil {
		return nil, fmt.Errorf("%s: %w", t.path(out, dir), s.err)
	}
	return &s.c, nil
}

// resumed returns the result a checkpoint recorded for dir, if it has the
// same fingerprint and the root's files are still there (see
// engine.ResultFiles); nil otherwise.
// A root its stack's merge set aside counts as there where its set-aside
// copy is (see premergeDir).
func resumed(out, dir, fp string) (*engine.Result, error) {
	s, err := rootCheckpoints.stored(out, dir)
	if err != nil || s == nil {
		return nil, err
	}
	if s.err != nil || s.c.Fingerprint != fp || s.c.Result == nil {
		return nil, nil //nolint:nilerr // an unreadable checkpoint means generating again
	}
	c := s.c
	// A root its stack's merge set aside is resumed from there.
	dir = rootSource(out, dir)
	names, err := engine.ResultFiles(dir, c.Result)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return nil, nil //nolint:nilerr // a missing file means generating again
		}
	}
	return c.Result, nil
}

// saveCheckpoint records that dir was generated from fp, with result.
func saveCheckpoint(out, dir, fp string, result *engine.Result) error {
	c := checkpoint{Fingerprint: fp, Result: result}
	if result != nil {
		var err error
		if c.Generated, err = digestConfiguration(dir); err != nil {
			return err
		}
	}
	return rootCheckpoints.write(out, dir, c)
}

// saveHeld records what dir holds, result, from fp, keeping the digests of
// its files as the checkpoint has them.
func saveHeld(out, dir, fp string, result *engine.Result) error {
	c := checkpoint{Fingerprint: fp, Result: result}
	// An unreadable checkpoint has no digests to keep.
	if s, err := rootCheckpoints.stored(out, dir); err == nil && s != nil && s.err == nil {
		c.Generated = s.c.Generated
	}
	return rootCheckpoints.write(out, dir, c)
}

// changedWarning says that the root changed names, which were kept and
// not checked.
func changedWarning(names []string) string {
	return fmt.Sprintf("changed since the import that generated it: %s. The root was kept as it is, and the checks reported here didn't see these changes: run terraform plan on it", strings.Join(names, ", "))
}

// editGenerated runs edit, which changes the configuration in dir, and
// records in recorded, the digests of its files, what it changed of the
// files that were as recorded: the tool's own edits aren't a person's.
func editGenerated(dir string, digest digester, recorded map[string]string, edit func() error) error {
	before, err := digest(dir)
	if err != nil {
		return err
	}
	if err := edit(); err != nil {
		return err
	}
	after, err := digest(dir)
	if err != nil || recorded == nil {
		return err
	}
	for name, sum := range after {
		if sum != before[name] && before[name] == recorded[name] {
			recorded[name] = sum
		}
	}
	for name, sum := range before {
		if _, ok := after[name]; !ok && sum == recorded[name] {
			delete(recorded, name)
		}
	}
	return nil
}

// editRoot is editGenerated of the root in dir, under out, recorded in its
// checkpoint, if it has one.
func editRoot(out, dir string, edit func() error) error {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil {
		// Nothing is recorded of it, and an unreadable checkpoint says
		// nothing.
		return edit()
	}
	if err := editGenerated(dir, digestConfiguration, c.Generated, edit); err != nil {
		return err
	}
	return rootCheckpoints.write(out, dir, *c)
}

// digester returns the digests of the files of a root in dir, by path in
// it with forward slashes.
type digester func(dir string) (map[string]string, error)

// digestMergedRoot is digestConfiguration of a root environments share,
// whose values are in vars/<env>/*.tfvars and backend settings in
// vars/<env>/backend.hcl too.
func digestMergedRoot(dir string) (map[string]string, error) {
	digests, err := digestConfiguration(dir)
	if err != nil {
		return nil, err
	}
	envs, err := os.ReadDir(filepath.Join(dir, hclfile.VarsDir))
	if errors.Is(err, fs.ErrNotExist) {
		return digests, nil
	}
	if err != nil {
		return nil, err
	}
	for _, env := range envs {
		if !env.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(dir, hclfile.VarsDir, env.Name()))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if !f.Type().IsRegular() || filepath.Ext(f.Name()) != ".tfvars" && f.Name() != hclfile.BackendConfigFileName {
				continue
			}
			content, err := os.ReadFile(filepath.Join(dir, hclfile.VarsDir, env.Name(), f.Name())) //nolint:gosec // G304: a var file of the user's own root
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(content)
			digests[path.Join(hclfile.VarsDir, env.Name(), f.Name())] = hex.EncodeToString(sum[:])
		}
	}
	return digests, nil
}

// digestConfiguration returns the digests of the .tf files of dir, by name,
// and of its README and rejected.hcl, if it has them.
func digestConfiguration(dir string) (map[string]string, error) {
	names, err := tfFiles(dir)
	if err != nil {
		return nil, err
	}
	digests := map[string]string{}
	for _, name := range append(names, rootfile.ReadmeFileName, rootfile.RejectedFileName) {
		content, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		digests[name] = digest(content)
	}
	return digests, nil
}

// digest returns the digest of a file's content, as checkpoints record it.
func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// changedSince returns what of the configuration of the root in dir, under
// out, was changed, added or removed since its checkpoint recorded it,
// sorted. imports.tf and moves.tf may be removed: the root's README says to
// delete them once it is applied. So may the README and rejected.hcl, which
// Terraform doesn't read. It isn't a seal: whoever can write the
// output can write the checkpoint too.
func changedSince(out, dir string) ([]string, error) {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil {
		return nil, err
	}
	return changedFiles(rootSource(out, dir), dir, digestConfiguration, c.Generated)
}

// changedFiles is changedSince of the files in files, the root in dir's,
// against recorded, their digests; none are told where nothing is recorded.
func changedFiles(files, dir string, digest digester, recorded map[string]string) ([]string, error) {
	if recorded == nil {
		return nil, nil
	}
	now, err := digest(files)
	if err != nil {
		return nil, err
	}
	// What Terraform reads there that no import writes, such as .tofu files.
	changed, err := foreignContent(files, dir)
	if err != nil {
		return nil, err
	}
	for name, sum := range now {
		if recorded[name] != sum {
			changed = append(changed, name)
		}
	}
	for name := range recorded {
		if _, ok := now[name]; !ok && name != rootfile.ImportsFileName && name != rootfile.MovesFileName && path.Base(name) != hclfile.ImportVarsFileName && name != rootfile.ReadmeFileName && name != rootfile.RejectedFileName {
			changed = append(changed, name)
		}
	}
	return slices.Compact(slices.Sorted(slices.Values(changed))), nil
}

// checkpointResult returns the result the checkpoint of dir records, from
// whichever run; nil if there is none.
func checkpointResult(out, dir string) (*engine.Result, error) {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil {
		return nil, err
	}
	return c.Result, nil
}

// clearGenerated removes what a previous run generated in dir, so that the
// root can be generated again: the files the engine generates (see
// engine.GeneratedFiles), the backend's, the files its checkpoint under
// out says the configuration was split into, and the files --incremental
// added (see engine.AddedFiles), which the checkpoint names too.
func clearGenerated(out, dir string) error {
	for _, name := range clearedNames(out, dir) {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	added, err := engine.AddedFiles(dir)
	if err != nil {
		return err
	}
	for _, path := range added {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// clearedNames are the files clearGenerated removes from dir by name.
func clearedNames(out, dir string) []string {
	names := append(engine.GeneratedFiles(), BackendFileName)
	if s, err := rootCheckpoints.stored(out, dir); err == nil && s != nil && s.err == nil {
		listed := s.c.PendingFiles
		if s.c.Result != nil {
			listed = append(slices.Clip(listed), s.c.Result.Files...)
		}
		for _, name := range listed {
			if generatedName(name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// unfinishedRoot reports whether dir is what an import that didn't finish
// generating it left: its checkpoint records that the generation started
// (see claimRoot) and no result or, without a checkpoint, its files are
// what an unfinished generation left (see engine.Unfinished), where they
// are (see rootSource).
func unfinishedRoot(out, dir string) (bool, error) {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil {
		return false, err
	}
	if c != nil {
		return c.Result == nil, nil
	}
	return engine.Unfinished(rootSource(out, dir))
}

// premerged reports whether the root in dir, under out, is one its
// stack's merge set aside (see premergeDir): its files are there, and dir
// has no configuration of its own.
func premerged(out, dir string) (bool, error) {
	set, err := fileExists(filepath.Join(premergeDir(out, dir), rootfile.VersionsFileName))
	if err != nil || !set {
		return false, err
	}
	names, err := tfFiles(dir)
	return len(names) == 0, err
}

// rootSource returns where the files of the root in dir, under out, are:
// in dir, or where its stack's merge set them aside.
func rootSource(out, dir string) string {
	if set, err := premerged(out, dir); err == nil && set {
		return premergeDir(out, dir)
	}
	return dir
}

// fileExists reports whether path exists.
func fileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// generatedName reports whether name, read from a root's checkpoint, can be
// a configuration file the engine split the root into: a .tf file of the
// root itself, not hidden. A checkpoint can come from a repository, so
// anything else it names (another directory, a dot file, a variables or
// lock file) is never removed.
func generatedName(name string) bool {
	return filepath.Base(name) == name && strings.HasSuffix(name, ".tf") && !strings.HasPrefix(name, ".")
}
