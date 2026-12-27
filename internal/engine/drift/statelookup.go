// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// Some backends of Terraform and OpenTofu write an empty state where the
// state is missing, as soon as they open a workspace's state, which init
// does already. Drift never writes a state, so for a backend it has a
// StateLookup of, it looks for the state first and leaves Terraform be
// where there is none. That needs the backend's settings as Terraform takes
// them: where they can't be told for certain, drift refuses the root.

// BackendState is the state a root's backend would open.
type BackendState struct {
	// Settings are the backend's arguments: the backend block's, under the
	// environment's backend settings, all of them literals.
	Settings map[string]cty.Value
	// Workspace is the workspace Terraform has selected.
	Workspace string
}

// StateLookup reports whether the state is there, only reading. It fails
// where it can't tell for certain.
type StateLookup func(context.Context, BackendState) (bool, error)

// stateExists reports whether the state of the session's backend is there,
// without writing anything.
func (s *driftSession) stateExists(ctx context.Context, lookup StateLookup) (bool, error) {
	state, err := backendState(s.dir, s.env, s.opts.DataDir, s.backend, s.files)
	exists := false
	if err == nil {
		exists, err = lookup(ctx, state)
	}
	if err != nil {
		return false, fmt.Errorf("drift can't tell whether the %s backend has the state, and Terraform would create one that is missing: %w", s.backend, err)
	}
	return exists, nil
}

// backendState returns the state the backend of the root in dir, whose
// configuration files are, opens for environment env if not "", where
// Terraform keeps its working files in dataDir ("" for .terraform).
func backendState(dir, env, dataDir, backend string, files []*hclfile.File) (BackendState, error) {
	state := BackendState{Settings: map[string]cty.Value{}}
	settings := map[string]hcl.Expression{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type != "terraform" {
				continue
			}
			for _, inner := range b.Body.Blocks {
				if inner.Type != "backend" || len(inner.Labels) != 1 || inner.Labels[0] != backend {
					continue
				}
				if len(inner.Body.Blocks) > 0 {
					return state, fmt.Errorf("%s: the backend block has a block of its own", f.Path)
				}
				for name, attr := range inner.Body.Attributes {
					settings[name] = attr.Expr
				}
			}
		}
	}
	if env != "" {
		file, err := hclfile.BackendConfigFile(dir, env)
		if err != nil {
			return state, err
		}
		f, err := hclfile.ReadVarFile(file)
		if err != nil || f == nil {
			return state, fmt.Errorf("can't read %s: %w", file, cmp.Or(err, os.ErrNotExist))
		}
		for name, attr := range f.Syntax.Attributes {
			settings[name] = attr.Expr
		}
	}
	for name, expr := range settings {
		v, diags := expr.Value(nil)
		if diags.HasErrors() || !v.IsWhollyKnown() || v.IsNull() {
			return state, fmt.Errorf("the backend's %s isn't a literal: write it out", name)
		}
		state.Settings[name] = v
	}
	var err error
	state.Workspace, err = selectedWorkspace(dir, dataDir)
	return state, err
}

// selectedWorkspace returns the workspace Terraform has selected for the
// root in dir, whose working files are in dataDir ("" for .terraform).
// The Terraform drift runs gets neither TF_WORKSPACE nor the process's
// TF_DATA_DIR (see tfrun.New).
func selectedWorkspace(dir, dataDir string) (string, error) {
	dataDir = cmp.Or(dataDir, ".terraform")
	if !filepath.IsAbs(dataDir) {
		dataDir = filepath.Join(dir, dataDir)
	}
	name, err := os.ReadFile(filepath.Join(dataDir, "environment")) //nolint:gosec // G304: Terraform's record of the root's workspace
	if errors.Is(err, os.ErrNotExist) {
		return "default", nil
	}
	if err != nil {
		return "", fmt.Errorf("the selected workspace: %w", err)
	}
	return cmp.Or(strings.TrimSpace(string(name)), "default"), nil
}

// hiddenBackend refuses a root in dir with a backend or cloud block in a
// file drift doesn't take its backend from, an override file, a .tofu or a
// JSON one: Terraform or OpenTofu would open a backend drift didn't see.
func hiddenBackend(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	parser := hclparse.NewParser()
	for _, e := range entries {
		name := e.Name()
		isJSON := strings.HasSuffix(name, ".tf.json") || strings.HasSuffix(name, ".tofu.json")
		override := name == "override.tf" || strings.HasSuffix(name, "_override.tf")
		if e.IsDir() || !isJSON && !strings.HasSuffix(name, ".tofu") && !override {
			continue
		}
		parse := parser.ParseHCLFile
		if isJSON {
			parse = parser.ParseJSONFile
		}
		found, err := declaresBackend(parse(filepath.Join(dir, name)))
		if err != nil {
			return fmt.Errorf("can't read %s to tell whether it declares a backend: fix or remove it: %w", name, err)
		}
		if found {
			return fmt.Errorf("%s declares a backend or a cloud block, which drift only reads in the root's other .tf files: move it to backend.tf, or remove the file", name)
		}
	}
	return nil
}

// declaresBackend reports whether a parsed file has a terraform block with
// a backend or cloud block.
func declaresBackend(file *hcl.File, diags hcl.Diagnostics) (bool, error) {
	if diags.HasErrors() {
		return false, diags
	}
	content, _, diags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "terraform"}}})
	if diags.HasErrors() {
		return false, diags
	}
	for _, b := range content.Blocks {
		inner, _, diags := b.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "backend", LabelNames: []string{"type"}}, {Type: backendCloud}}})
		if diags.HasErrors() {
			return false, diags
		}
		if len(inner.Blocks) > 0 {
			return true, nil
		}
	}
	return false, nil
}
