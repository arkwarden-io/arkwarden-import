// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package fsutil

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CheckNames checks that none of names, slash-separated paths in dir that
// a checkpoint records, is or goes through a symbolic link. A name that is
// inside dir as a path can leave it where a repository commits a link in
// its place; names of files that don't exist are fine.
func CheckNames(dir string, names ...string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range names {
		if err := checkName(root, dir, name); err != nil {
			return err
		}
	}
	return nil
}

// checkName fails if name, in root, is or goes through a symbolic link.
func checkName(root *os.Root, dir, name string) error {
	rel := filepath.FromSlash(name)
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%q is not inside %s", name, dir)
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i := range parts {
		prefix := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link, not a file or directory of %s", filepath.Join(dir, prefix), dir)
		}
	}
	return nil
}

// RemoveIn removes the file name, a slash-separated path in dir, as
// os.Remove does, and nothing if it is gone, and never leaves dir: a name
// that goes through a symbolic link, as a repository can commit, is an
// error, not a removal of what it leads to. A link that is the file itself
// is removed, not what it leads to.
func RemoveIn(dir, name string) error {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	rel := filepath.FromSlash(name)
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%q is not inside %s", name, dir)
	}
	// Only the directories the name goes through must not be links.
	if parent := filepath.Dir(rel); parent != "." {
		if err := checkName(root, dir, filepath.ToSlash(parent)); err != nil {
			return err
		}
	}
	if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
