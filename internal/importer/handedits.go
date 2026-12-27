// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// keptBackend returns the backend.tf of the root in dir, under out, which
// generating the root again leaves as it is: one no import wrote and,
// without regenerate, one changed since an import wrote it; nil if there
// is none such.
func keptBackend(out, dir string, regenerate bool) ([]byte, error) {
	stored, err := rootCheckpoints.stored(out, dir)
	if err != nil {
		return nil, err
	}
	var recorded string
	var pending []byte
	if stored != nil && stored.err == nil {
		recorded, pending = stored.c.Generated[BackendFileName], stored.c.PendingBackend
	}
	content, err := os.ReadFile(filepath.Join(rootSource(out, dir), BackendFileName))
	if errors.Is(err, fs.ErrNotExist) {
		// A run that stopped while generating the root had taken it out.
		return pending, nil
	}
	if err != nil || recorded != "" && (regenerate || digest(content) == recorded) {
		return nil, err
	}
	return content, nil
}

// writeBackend writes content as the backend.tf of the root in dir, under
// out, and records it in the root's checkpoint. It leaves a file there
// that says otherwise and that no import wrote, or that was changed since
// one did, and returns a warning saying so.
func writeBackend(out, dir string, content []byte) (string, error) {
	path := filepath.Join(rootSource(out, dir), BackendFileName)
	stored, err := rootCheckpoints.stored(out, dir)
	if err != nil {
		return "", err
	}
	var recorded map[string]string
	if stored != nil && stored.err == nil {
		recorded = stored.c.Generated
	}
	old, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case !bytes.Equal(old, content) && digest(old) != recorded[BackendFileName]:
		return fmt.Sprintf("%s isn't what an import last wrote there: it is kept as it is. To use the configuration file's backend, delete it and run the import again with --resume", path), nil
	}
	if err := fsutil.WriteFile(path, content, 0o644); err != nil {
		return "", err
	}
	if recorded == nil {
		return "", nil
	}
	recorded[BackendFileName] = digest(content)
	return "", rootCheckpoints.write(out, dir, stored.c)
}

// editedReadme reports whether the README of the root in dir, under out,
// was changed since an import wrote it, or is the user's own.
func editedReadme(out, dir string) (bool, error) {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil || c.Generated == nil {
		return false, err
	}
	content, err := os.ReadFile(filepath.Join(dir, rootfile.ReadmeFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return digest(content) != c.Generated[rootfile.ReadmeFileName], nil
}

// replacedDirName holds, under the output's checkpoints, copies of the
// files of the user's own that generating a root again removes.
const replacedDirName = "replaced"

// saveAddedFiles copies the files the user added to the root in dir, under
// out, which its stack's merge set aside, to under replacedDirName, and
// returns their names: the merge that follows generating the root again
// empties where they are.
func saveAddedFiles(out, dir string) ([]string, error) {
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil || c.Generated == nil {
		// Nothing says what the import wrote.
		return nil, nil //nolint:nilerr // an unreadable checkpoint says nothing
	}
	source := rootSource(out, dir)
	entries, err := os.ReadDir(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	written := append(clearedNames(out, source), rootfile.VersionsFileName, rootfile.ProvidersFileName, tfrun.LockFileName, ".gitignore")
	if c.Result != nil {
		written = append(written, c.Result.Files...)
	}
	added, err := engine.AddedFiles(source)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		_, generated := c.Generated[name]
		if !e.Type().IsRegular() || tfrun.LocalStateFile(name) || generated || slices.Contains(written, name) || slices.Contains(added, filepath.Join(source, name)) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			return nil, err
		}
		saved := filepath.Join(replacedDir(out, dir), name)
		if err := os.MkdirAll(filepath.Dir(saved), 0o755); err != nil {
			return nil, err
		}
		if err := fsutil.WriteFile(saved, content, 0o600); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

// replacedDir is where the copies of the user's files of the root in dir,
// under out, go.
func replacedDir(out, dir string) string {
	return filepath.Join(out, CheckpointDir, replacedDirName, filepath.FromSlash(relativePath(out, dir)))
}

// addedWarning says that generating the root in dir, under out, again left
// out names, files the user added to it.
func addedWarning(out, dir string, names []string) string {
	return fmt.Sprintf("generated again without the files you added to it: %s. Copies are in %s: copy back what you still need", strings.Join(names, ", "), replacedDir(out, dir))
}
