// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// publicAccessTally counts the answers of --check-public-access over the
// command's Import calls, for the log. Which resource got which is only in
// the private files (see exposure.Dir).
type publicAccessTally struct {
	// reset removes, once, the answers of earlier runs.
	reset sync.Once
	mu    sync.Mutex
	// checked says some call was checked.
	checked bool
	answers map[string]int
}

// resetPublicAccess removes the answers an earlier run left in the output
// directory, so that no export says what this run didn't find. An import
// that reuses what discover listed, with the check on, reads discover's.
func (r *Run) resetPublicAccess(options Options) error {
	if options.CheckPublicAccess && options.ReuseInventory {
		return nil
	}
	var err error
	r.shared.public.reset.Do(func() {
		err = os.RemoveAll(filepath.Join(options.Out, exposure.Dir))
	})
	return err
}

// exposurePath is where the answers of the call whose inventory is at
// inventory go.
func exposurePath(out, inventory string) string {
	return filepath.Join(out, exposure.Dir, filepath.Base(inventory))
}

// savedPublicAccess returns the answers saved at path for a call that
// listed scope, false if there are none that can be read.
func savedPublicAccess(path, scope string) (exposure.File, bool) {
	f, err := exposure.ReadFile(path)
	return f, err == nil && f.Scope == scope
}

// reusePublicAccess reports whether an import can reuse the inventory at
// path for a call that listed scope. The check reads what the listers are
// answered with, which the inventory doesn't keep: with the check on and
// nothing saved by discover, the call lists again. A preview takes a copy of
// what was saved.
func reusePublicAccess(provider harvest.Provider, options Options, path, scope string) (bool, error) {
	if _, ok := provider.(harvest.ProviderWithPublicAccess); !ok || !options.CheckPublicAccess {
		return true, nil
	}
	out := cmp.Or(options.previewOf, options.Out)
	saved, found := savedPublicAccess(exposurePath(out, path), scope)
	if !found {
		logging.Infof("%s: discover didn't check public access for the saved inventory (%s): listing again", provider.Name(), path)
		return false, nil
	}
	if options.previewOf == "" {
		return true, nil
	}
	return true, writeExposure(exposurePath(options.Out, path), saved)
}

// checkPublicAccess asks provider which of the listed resources are open to
// everyone, and writes the answers to path, keyed by the ID Terraform
// imports each by, as an export knows them.
func checkPublicAccess(ctx context.Context, provider harvest.ProviderWithPublicAccess, c *callContext, listed listing, name, path string) error {
	var resources []harvest.Resource
	for _, rs := range listed.resources {
		resources = append(resources, rs...)
	}
	ids := map[[2]string]string{}
	for _, r := range resources {
		if c.importID == nil {
			break
		}
		if id, ok := c.importID(r); ok && id != "" {
			ids[[2]string{r.Address.Type, r.Observed.ID}] = id
		}
	}
	if timeout := c.options.ListTimeout; timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	file := exposure.File{Version: exposure.Version, Provider: name, Scope: c.scope, Records: []exposure.Record{}}
	for _, f := range provider.PublicAccess(ctx, resources) {
		id := cmp.Or(ids[[2]string{f.Type, f.ID}], f.ID)
		file.Records = append(file.Records, exposure.NewRecord(f.Type, id, f.Answer))
	}
	slices.SortFunc(file.Records, func(a, b exposure.Record) int {
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.ID, b.ID))
	})
	return writeExposure(path, file)
}

// writeExposure writes file at path, which only the owner may read.
func writeExposure(path string, file exposure.File) error {
	content, err := file.Encode()
	if err != nil {
		return err
	}
	if err := fsutil.MkdirPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	return harvest.WriteSecretFile(path, content)
}

// countPublicAccess adds the answers of one call to the command's counts.
func (r *Run) countPublicAccess(path string) {
	f, err := exposure.ReadFile(path)
	if err != nil {
		return
	}
	t := &r.shared.public
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.answers == nil {
		t.answers = map[string]int{}
	}
	t.checked = true
	for _, record := range f.Records {
		t.answers[record.Public]++
	}
}

// logPublicAccess says what the check of the command found, in counts only,
// or that there was none.
func (r *Run) logPublicAccess(provider harvest.Provider, options Options) {
	if !options.CheckPublicAccess {
		logging.Infof("Public access: not checked (--check-public-access).")
		return
	}
	if _, ok := provider.(harvest.ProviderWithPublicAccess); !ok {
		logging.Infof("Public access: the check is not available for %s yet.", provider.Name())
		return
	}
	t := &r.shared.public
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.checked {
		logging.Infof("Public access: %d public, %d not public, %d unknown (details: .arkwarden-import/exposure/).",
			t.answers[exposure.Yes.String()], t.answers[exposure.No.String()], t.answers[exposure.Unknown.String()])
	}
}
