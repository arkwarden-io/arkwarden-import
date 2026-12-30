// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// isolation is how Terraform runs on roots that may come from someone
// else, for drift and for an incremental import the MCP server runs: the
// CLI configuration that installs only the compiled providers, from their
// registries alone (see untrustedTerraform), and, for each root, a
// TF_DATA_DIR of the run's own, so that the providers and modules in the
// root's .terraform are never used as they are.
type isolation struct {
	// private is the run's own directory, which holds both.
	private string
	env     map[string]string
}

// newIsolation returns the isolation of roots, with the CLI configuration
// for the providers at sources written into private, a directory of the
// run's own.
func newIsolation(private string, sources []string) (*isolation, error) {
	env, err := untrustedTerraform(private, sources)
	if err != nil {
		return nil, err
	}
	return &isolation{private: private, env: env}, nil
}

// over returns what Terraform's environment in dir has on top of the
// run's: the CLI configuration, and a TF_DATA_DIR of dir's own, named
// .terraform so that the paths of its modules read as they do in a root.
func (i *isolation) over(dir string) map[string]string {
	over := maps.Clone(i.env)
	over["TF_DATA_DIR"] = dataDirIn(i.private, dir)
	return over
}

// dataDirIn is the TF_DATA_DIR of dir's own under private.
func dataDirIn(private, dir string) string {
	sum := sha256.Sum256([]byte(filepath.ToSlash(filepath.Clean(dir))))
	return filepath.Join(private, "roots", hex.EncodeToString(sum[:])[:16], ".terraform")
}

// keptDataDirs gives each root that already has a .terraform directory when
// the run first runs Terraform there a TF_DATA_DIR of the run's own: what it
// holds, such as provider binaries matching a lock file beside it, may be
// someone else's, and Terraform would run it. It is left as it is, with the
// backend and workspace it records. A root without one keeps its working
// files in its own .terraform, as Terraform does.
type keptDataDirs struct {
	mu sync.Mutex
	// private is made for the first root that needs it.
	private string
	// found is whether each directory had a .terraform, when first asked.
	found map[string]bool
}

// over returns what Terraform's environment in dir has on top of the run's,
// nil for nothing.
func (k *keptDataDirs) over(dir string) (map[string]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	dir = filepath.Clean(dir)
	found, asked := k.found[dir]
	if !asked {
		_, err := os.Lstat(filepath.Join(dir, ".terraform"))
		found = !errors.Is(err, fs.ErrNotExist)
		if k.found == nil {
			k.found = map[string]bool{}
		}
		k.found[dir] = found
	}
	if !found {
		return nil, nil
	}
	if k.private == "" {
		private, err := tfrun.MkdirTempHeld(tfrun.DriftPattern)
		if err != nil {
			return nil, err
		}
		k.private = private
	}
	return map[string]string{"TF_DATA_DIR": dataDirIn(k.private, dir)}, nil
}

// remove removes the directory over made, if it did.
func (k *keptDataDirs) remove() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.private != "" {
		tfrun.RemoveHeld(k.private)
	}
}

// mergeInto returns base with over on top, as new maps.
func mergeInto(base, over map[string]string) map[string]string {
	all := maps.Clone(base)
	if all == nil {
		all = make(map[string]string, len(over))
	}
	maps.Copy(all, over)
	return all
}

// isolationOf returns the isolation the run's roots take, made once and
// shared by every call of the run, or nil when the options don't
// say the roots may come from someone else. It is removed when the run
// finishes (see shared.removeIsolation).
func (s *shared) isolationOf(options Options) (*isolation, error) {
	if !options.UntrustedRoots {
		return nil, nil
	}
	s.isolationOnce.Do(func() {
		private, err := tfrun.MkdirTempHeld(tfrun.DriftPattern)
		if err != nil {
			s.isolationErr = err
			return
		}
		s.isolation, s.isolationErr = newIsolation(private, options.ProviderSources)
		if s.isolationErr != nil {
			tfrun.RemoveHeld(private)
		} else {
			s.isolationDir = private
		}
	})
	return s.isolation, s.isolationErr
}

// removeIsolation removes the directories isolationOf and dataDirs made, if
// they did.
func (s *shared) removeIsolation() {
	s.dataDirs.remove()
	if s.isolationDir != "" {
		tfrun.RemoveHeld(s.isolationDir)
	}
}

// isolationState is what shared keeps of the isolation of the run's roots.
type isolationState struct {
	isolationOnce sync.Once
	isolation     *isolation
	isolationErr  error
	isolationDir  string
	dataDirs      keptDataDirs
}
