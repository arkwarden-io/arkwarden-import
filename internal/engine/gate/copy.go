// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/filelock"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// NewRunner returns a Terraform runner for a directory, such as the
// private copy engine.Verify and envmerge.VerifyMerged check a root in.
type NewRunner func(dir string) (tfrun.Terraform, error)

// verifyCopyInfix is in the name of the copy VerifyCopy makes, after the
// root's, such as .us-east-1-arkwarden-import-verify-123456.
const verifyCopyInfix = "-arkwarden-import-verify-"

// verifyMarker is the file of a copy that says it is one of ours: its
// holder, the run that made it, locks it for as long as it runs, and the
// system lets go of the lock when that run ends, however it ends.
const verifyMarker = ".arkwarden-import-verify"

// IsVerifyCopy reports whether name, a directory's, is that of a copy of
// a root engine.Verify or envmerge.VerifyMerged checks, removed once
// checked, or left by a run that was killed: no root of its own.
func IsVerifyCopy(name string) bool {
	return strings.HasPrefix(name, ".") && strings.Contains(name, verifyCopyInfix)
}

// VerifyCopy copies the root in dir, for its gate to check without its
// backend and without touching the root: beside it, in a hidden directory
// of the same parent, so that the sources of local modules, such as
// ../../modules/<name>, reach the same modules. The copy has the root's
// files and subdirectories, such as vars/, without Terraform's working
// directory or any state, and its top-level .tf files without backend or
// cloud blocks: Terraform refuses to plan a backend that init, run
// without it (-backend=false), hasn't initialised, and a root initialised
// with its backend would plan against its state. checkov's configuration
// files are left out too: checkov reads the one of the directory it scans
// whatever it is told, and a root can come from anyone. So is conftest's. It returns the
// copy and a function that removes it. A run that is killed leaves its
// copy, with what it was given, so the next copy of the root first removes
// the copies of the root that no run holds (see removeLeftCopies).
func VerifyCopy(dir string) (string, func(), error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	removeLeftCopies(filepath.Dir(abs), filepath.Base(abs))
	copied, err := os.MkdirTemp(filepath.Dir(abs), "."+filepath.Base(abs)+verifyCopyInfix)
	if err != nil {
		return "", nil, err
	}
	held, err := filelock.TryLock(filepath.Join(copied, verifyMarker))
	if err != nil {
		_ = os.RemoveAll(copied)
		return "", nil, err
	}
	// Recorded before anything is copied: a later run removes only a copy
	// whose marker names its holder.
	if err := held.Record(); err != nil {
		_ = held.Unlock()
		_ = os.RemoveAll(copied)
		return "", nil, fmt.Errorf("%s: recording this run as the copy's holder: %w", copied, err)
	}
	// What the secrets check does with the root's secrets.auto.tfvars is
	// asked of git about the root, which the copy isn't: it has neither the
	// repository nor the index.
	var decided *SecretsFileVerdict
	if verdict, ok := DecideSecretsFile(context.Background(), abs); ok {
		decided = &verdict
	}
	verifyCopies.Store(copied, decided)
	remove := func() {
		verifyCopies.Delete(copied)
		if err := removeCopy(copied, held); err != nil {
			logging.Warnf("couldn't remove %s: %v", copied, err)
		}
	}
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil || rel == "." {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".terraform" || name == tfrun.WorkspaceStateDir || name == ".arkwarden-import" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(copied, rel), 0o700)
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, tfrun.LocalStateFileName) || name == ".terraform.tfstate.lock.info" || checkovConfig(name) || strings.EqualFold(name, conftestConfig) {
			return nil
		}
		content, err := os.ReadFile(path) //nolint:gosec // G122: walks the user's own directory and reads regular files; no untrusted concurrent writer
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, ".tf") && filepath.Dir(rel) == "." {
			content = hclfile.DropBackend(content)
		}
		return os.WriteFile(filepath.Join(copied, rel), content, 0o600)
	})
	if err != nil {
		remove()
		return "", nil, err
	}
	return copied, remove, nil
}

// removeLeftCopies removes, from parent, the copies of the root called
// base that a run which was killed left (see VerifyCopy). A copy is one
// only if it is a real directory, not a link, called as VerifyCopy names
// them for this root, and holds the marker, a regular file that records a
// holder on this host and whose lock is free: the copy of a run that is
// still going is locked, and one of another host, whose locks can't be
// told from here, is left. Nothing else is touched.
func removeLeftCopies(parent, base string) {
	prefix := "." + base + verifyCopyInfix
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	host, err := os.Hostname()
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		suffix, ok := strings.CutPrefix(name, prefix)
		if !ok || suffix == "" || strings.Trim(suffix, "0123456789") != "" || !e.Type().IsDir() {
			continue
		}
		path := filepath.Join(parent, name)
		marker := filepath.Join(path, verifyMarker)
		if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if holder, ok := filelock.ReadHolder(marker); !ok || holder.Host != host {
			continue
		}
		lock, err := filelock.TryLock(marker)
		if err != nil {
			continue // a run that is going, or a lock that can't be told
		}
		// The run that made it is gone.
		if err := removeCopy(path, lock); err != nil {
			logging.Warnf("couldn't remove %s, which an earlier run left: %v", path, err)
			continue
		}
		logging.Infof("removed %s, which an earlier run that was stopped left", path)
	}
}

// removeCopy removes the copy at path, whose marker held locks. The marker
// goes last: until the files are gone it names its holder, so that a later
// run removes what a run killed here, or a failed removal, leaves. The lock
// goes before the marker, which a platform that can't remove an open file
// needs.
func removeCopy(path string, held *filelock.Lock) error {
	entries, err := os.ReadDir(path)
	if errors.Is(err, fs.ErrNotExist) {
		_ = held.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	// One file that can't be removed doesn't keep the others, which may hold
	// secret values.
	var failed []error
	for _, e := range entries {
		if e.Name() != verifyMarker {
			failed = append(failed, os.RemoveAll(filepath.Join(path, e.Name())))
		}
	}
	// Unlocking clears the holder's record, which what is left still needs.
	if err := errors.Join(failed...); err != nil {
		return err
	}
	_ = held.Unlock()
	return os.RemoveAll(path)
}

// conftestConfig is the configuration file conftest reads from the
// directory it runs in, which conftestScanner tells it not to.
const conftestConfig = "conftest.toml"

// checkovConfig reports whether name is that of a checkov configuration
// file, which checkov reads from the directory it scans, in any case, as a
// case-insensitive file system opens it.
func checkovConfig(name string) bool {
	return strings.EqualFold(name, ".checkov.yaml") || strings.EqualFold(name, ".checkov.yml")
}
