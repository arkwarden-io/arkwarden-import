// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

// The preview's directory is under the output, which can arrive with a
// checkout, so a root in it is used only with a seal: an HMAC, by a key in
// the user's cache directory, of its checkpoint's result and of every file
// of it and of the local modules it calls. A checkpoint and files alone
// prove nothing, as whoever writes one writes the other. A root without a
// seal that holds is generated afresh.

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// sealedFile is a file of a sealed root or module, as it was read to check
// the seal, which is what is copied.
type sealedFile struct {
	content []byte
	mode    fs.FileMode
}

// sealedRoot is a preview's root whose seal holds.
type sealedRoot struct {
	result *engine.Result
	files  map[string]sealedFile
	// modules are the local modules it calls, by their source.
	modules map[string]map[string]sealedFile
}

// previewKey returns the key of the user's seals, making it if there is
// none.
func previewKey() ([]byte, error) {
	dir, err := arkwardenImportCacheDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "preview.key")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		key := make([]byte, sha256.Size)
		_, _ = rand.Read(key) // it never fails
		_, err = f.Write(key)
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, errors.Join(err, os.Remove(path))
		}
		return key, nil
	case !errors.Is(err, fs.ErrExist):
		return nil, err
	}
	key, err := os.ReadFile(path)
	if err == nil && len(key) != sha256.Size {
		err = fmt.Errorf("%s isn't a key: delete it", path)
	}
	return key, err
}

// realDirs checks that every part of path below base is a directory, and
// not a link to one.
func realDirs(base, path string) error {
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return err
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		base = filepath.Join(base, part)
		info, err := os.Lstat(base)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s isn't a directory", base)
		}
	}
	return nil
}

// flatFiles reads the files of dir, which must hold nothing but regular
// files.
func flatFiles(dir string) (map[string]sealedFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := map[string]sealedFile{}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if !e.Type().IsRegular() {
			return nil, fmt.Errorf("%s isn't a file the import generates", path)
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(f)
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		files[e.Name()] = sealedFile{content: content, mode: info.Mode().Perm()}
	}
	return files, nil
}

// readSealed reads the root in dir, in the preview's directory under out,
// with the modules its checkpoint c, as stored in content, says it calls,
// and returns it with the seal it should have.
func readSealed(out, dir string, c checkpoint, content []byte) (*sealedRoot, string, error) {
	scratch := previewDir(out)
	if err := realDirs(out, dir); err != nil {
		return nil, "", err
	}
	root := &sealedRoot{result: c.Result, modules: map[string]map[string]sealedFile{}}
	var err error
	if root.files, err = flatFiles(dir); err != nil {
		return nil, "", err
	}
	for _, m := range c.Result.Modules {
		if !strings.HasPrefix(m.Source, ".") {
			continue // a registry module
		}
		source := filepath.Join(dir, filepath.FromSlash(m.Source))
		if filepath.Dir(source) != filepath.Join(scratch, hclfile.ModulesDirName) {
			return nil, "", fmt.Errorf("%s isn't a module of the preview", source)
		}
		if err := realDirs(out, source); err != nil {
			return nil, "", err
		}
		if root.modules[m.Source], err = flatFiles(source); err != nil {
			return nil, "", err
		}
	}
	// The result as the file has it, which decoding and encoding it again
	// may not give.
	var stored struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(content, &stored); err != nil {
		return nil, "", err
	}
	digests := func(files map[string]sealedFile) map[string]string {
		sums := map[string]string{}
		for name, f := range files {
			sum := sha256.Sum256(f.content)
			sums[name] = hex.EncodeToString(sum[:])
		}
		return sums
	}
	modules := map[string]map[string]string{}
	for source, files := range root.modules {
		modules[source] = digests(files)
	}
	message, err := json.Marshal([]any{relativePath(scratch, dir), c.Fingerprint, stored.Result, digests(root.files), modules})
	if err != nil {
		return nil, "", err
	}
	key, err := previewKey()
	if err != nil {
		return nil, "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	return root, hex.EncodeToString(mac.Sum(nil)), nil
}

// sealPreviewRoot seals the root a preview under out just generated in dir.
func sealPreviewRoot(out, dir string) error {
	scratch := previewDir(out)
	// The engine's working directory, which nothing takes from the preview.
	if err := os.RemoveAll(filepath.Join(dir, ".terraform")); err != nil {
		return err
	}
	s, err := rootCheckpoints.stored(scratch, dir)
	if err != nil {
		return err
	}
	if s == nil || s.err != nil || s.c.Result == nil {
		return fmt.Errorf("%s has no checkpoint", dir)
	}
	_, seal, err := readSealed(out, dir, s.c, s.content)
	if err != nil {
		return err
	}
	s.c.Seal = seal
	return rootCheckpoints.write(scratch, dir, s.c)
}

// openPreviewRoot returns the root a preview under out sealed in dir, if it
// is as it was: nil without one, and an error saying why if dir has one that
// can't be used. An empty fp takes a root of any fingerprint.
func openPreviewRoot(out, dir, fp string) (*sealedRoot, error) {
	scratch := previewDir(out)
	s, err := rootCheckpoints.stored(scratch, dir)
	if err != nil || s == nil {
		return nil, err
	}
	if s.err != nil || s.c.Result == nil || (fp != "" && s.c.Fingerprint != fp) {
		return nil, nil //nolint:nilerr // not a root of these resources and options
	}
	root, seal, err := readSealed(out, dir, s.c, s.content)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal([]byte(seal), []byte(s.c.Seal)) {
		return nil, fmt.Errorf("%s isn't as a preview on this machine generated it", dir)
	}
	return root, nil
}

// prunePreview removes everything in the preview's directory under out but
// the roots whose seal holds, with their checkpoints and modules: what else
// is there may have come with a checkout, and Terraform would read it, or
// the engine take it for a module it wrote.
func prunePreview(out string) error {
	scratch := previewDir(out)
	keep := map[string]bool{filepath.Join(scratch, ".gitignore"): true}
	dirs, err := rootCheckpoints.dirs(scratch)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		root, err := openPreviewRoot(out, dir, "")
		if err != nil || root == nil {
			continue // removed, and so generated again
		}
		keep[rootCheckpoints.path(scratch, dir)] = true
		for name := range root.files {
			keep[filepath.Join(dir, name)] = true
		}
		for source, files := range root.modules {
			for name := range files {
				keep[filepath.Join(dir, filepath.FromSlash(source), name)] = true
			}
		}
	}
	// Removed through the root, so that nothing outside the preview is.
	inside, err := os.OpenRoot(scratch)
	if err != nil {
		return err
	}
	defer func() { _ = inside.Close() }()
	var directories []string
	err = filepath.WalkDir(scratch, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if path != scratch {
				directories = append(directories, path)
			}
		case !keep[path]:
			rel, err := filepath.Rel(scratch, path)
			if err != nil {
				return err
			}
			return inside.Remove(rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Deepest first, so that one left empty goes too.
	for _, dir := range slices.Backward(directories) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			if err := os.Remove(dir); err != nil {
				return err
			}
		}
	}
	return nil
}

// sameFiles reports whether dir holds the files of want and nothing else.
func sameFiles(dir string, want map[string]sealedFile) bool {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	got, err := flatFiles(dir)
	if err != nil || len(got) != len(want) {
		return false
	}
	for name, f := range want {
		if g, ok := got[name]; !ok || !bytes.Equal(g.content, f.content) {
			return false
		}
	}
	return true
}
