// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// The bounds of the run document's providers (see
// schemas/run-v1.schema.json).
const (
	maxProviders       = 50
	maxProviderSource  = 200
	maxProviderVersion = 64
	// maxLockFiles and maxLockFileSize keep a directory with an unusual
	// number of roots, or a file that isn't a lock file, from costing a run.
	maxLockFiles    = 1000
	maxLockFileSize = 1 << 20
)

// provider is a provider release a root's lock file selected.
type provider struct {
	Source  string `json:"source"`
	Version string `json:"version"`
}

// lockedProviders returns the provider releases the lock files of the roots
// under out record, which are the releases the run's own init selected,
// sorted by source and then version, without repeats and at most
// maxProviders of them. A lock file that can't be read or parsed adds
// nothing, and without any the result is nil: the run document leaves the
// field out, and the export never fails for it.
func lockedProviders(out string) []provider {
	root, err := os.OpenRoot(out)
	if err != nil {
		return nil
	}
	defer root.Close()
	fsys := root.FS()
	var found []provider
	files := 0
	_ = fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // what can't be read adds nothing
		}
		if d.IsDir() {
			if path != "." && skipsLockSearch(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() != tfrun.LockFileName || !d.Type().IsRegular() {
			return nil
		}
		if files++; files > maxLockFiles {
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil || info.Size() > maxLockFileSize {
			return nil //nolint:nilerr // see above
		}
		content, err := fs.ReadFile(fsys, path)
		if err != nil {
			return nil //nolint:nilerr // see above
		}
		found = append(found, parseLockedProviders(content)...)
		return nil
	})
	return normalizeProviders(found)
}

// skipsLockSearch reports whether the directory called name holds no root:
// the reports, Terraform's working directory, the saved inventories and
// repository or dependency directories.
func skipsLockSearch(name string) bool {
	switch name {
	case "_reports", ".terraform", ".git", ".arkwarden-import", "node_modules":
		return true
	}
	return false
}

// parseLockedProviders returns the providers and versions a dependency lock
// file records, or nothing if it doesn't parse. Blocks without a literal
// version are left out.
func parseLockedProviders(lock []byte) []provider {
	f, err := hclfile.Parse(tfrun.LockFileName, lock)
	if err != nil || f == nil || f.Syntax == nil {
		return nil
	}
	var found []provider
	for _, b := range f.Syntax.Blocks {
		if b.Type != "provider" || len(b.Labels) != 1 {
			continue
		}
		attr, ok := b.Body.Attributes["version"]
		if !ok {
			continue
		}
		v, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
			continue
		}
		found = append(found, provider{Source: b.Labels[0], Version: v.AsString()})
	}
	return found
}

// normalizeProviders returns found without what the schema doesn't allow
// (an empty or too long source or version), sorted, without repeats and
// capped, or nil if nothing is left.
func normalizeProviders(found []provider) []provider {
	var kept []provider
	for _, p := range found {
		p.Source, p.Version = strings.TrimSpace(p.Source), strings.TrimSpace(p.Version)
		if p.Source == "" || len(p.Source) > maxProviderSource || p.Version == "" || len(p.Version) > maxProviderVersion {
			continue
		}
		kept = append(kept, p)
	}
	slices.SortFunc(kept, func(a, b provider) int {
		if c := strings.Compare(a.Source, b.Source); c != 0 {
			return c
		}
		return strings.Compare(a.Version, b.Version)
	})
	kept = slices.Compact(kept)
	if len(kept) > maxProviders {
		kept = kept[:maxProviders]
	}
	return kept
}
