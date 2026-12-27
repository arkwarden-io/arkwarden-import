// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package envmerge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// VerifyMerged runs the verification gate on the root environments share
// in root as environment env plans it, with a Terraform runner newTF
// returns with env's credentials, on a private copy of the root without
// its backend (see gate.VerifyCopy): with its var files,
// vars/common.tfvars, vars/<env>/terraform.tfvars and, until it is
// deleted after the first apply, vars/<env>/imports.tfvars, whose every
// import the plan must make. It initialises the copy without a backend,
// as engine.Verify does. The gate checks what opts.Gate does, as
// MergeRoots's, with the plan's state-only arguments of opts.StateOnly.
// Secret variables need values, from TF_VAR_ environment variables or a
// git-ignored secrets.auto.tfvars file (see gate.SecretsFile).
func VerifyMerged(ctx context.Context, newTF gate.NewRunner, root, env string, opts MergeOptions) (gate.Gate, error) {
	dir, remove, err := gate.VerifyCopy(root)
	if err != nil {
		return nil, err
	}
	defer remove()
	// What a sensitive variable is set to stays out of every check and
	// error (see secret.InputValues).
	_, varFiles, err := tfrun.VarFileOptions(dir, hclfile.ExistingVarFiles(dir, env))
	if err != nil {
		return nil, err
	}
	forms := secret.TextForms(secret.InputValues(dir, varFiles...))
	tf, err := newTF(dir)
	if err != nil {
		return nil, err
	}
	tf = tfrun.WithTimeout(tf, opts.CommandTimeout)
	if err := tfrun.Init(ctx, tf, tfexec.Backend(false)); err != nil {
		return nil, secret.RedactError(fmt.Errorf("terraform init: %w", err), forms)
	}
	vars, _, err := tfrun.VarFileOptions(dir, hclfile.ExistingVarFiles(dir, env))
	if err != nil {
		return nil, err
	}
	expected := 0
	if _, err := os.Stat(filepath.Join(dir, rootfile.ImportsFileName)); err == nil {
		ids, err := hclfile.MergedImportIDs(dir, env)
		if err != nil {
			return nil, err
		}
		expected = len(ids)
	}
	policy := opts.Gate
	policy.Plan = func() (gate.Check, []string, error) {
		p, _, diags, err := tfrun.ShowPlan(ctx, tf, vars)
		if err != nil {
			return gate.Check{}, nil, err
		}
		check := gate.PlanCheck(p, diags, nil, opts.StateOnly, expected)
		check.Details = append([]string{"environment " + env}, check.Details...)
		return check, secret.InPlan(p), nil
	}
	checks, _, err := policy.Run(ctx, tf, dir)
	gate.HideValues(checks, forms)
	return checks, secret.RedactError(err, forms)
}
