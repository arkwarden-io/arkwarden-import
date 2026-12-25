// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/sentence"
)

// rootIdentity is the identity verify and drift read a root with, in place
// of the run's own credentials.
type rootIdentity struct {
	// from names the environments whose identity it is, such as
	// "environment prod's identity"; "" for the run's own credentials.
	from string
	// env is what the Terraform that reads the root's cloud gets on top of
	// the run's environment.
	env map[string]string
}

// about adds whose identity the root was read with to message.
func (r rootIdentity) about(message string) string {
	if r.from == "" {
		return message
	}
	return "read with " + r.from + ": " + message
}

// over returns base with the identity's environment on top.
func (r rootIdentity) over(base map[string]string) map[string]string {
	if len(r.env) == 0 {
		return base
	}
	return mergeInto(maps.Clone(base), r.env)
}

// identified reports whether an environment of envs gives an identity to
// the scopes of provider.
func identified(envs config.Environments, provider harvest.Provider) bool {
	if provider == nil {
		return false
	}
	command := provider.Profile().Command
	for _, e := range envs {
		if len(e.Identities[command]) > 0 {
			return true
		}
	}
	return false
}

// useRootIdentity makes provider read the root in dir, as environment env
// for a root environments share, with the identity the configuration file
// gives the account, subscription or project the root's provider block
// names, as the import read it. It returns none for a scope no
// environment gives one, and fails, never falling back to the run's own
// credentials, where one is configured and can't be used.
func useRootIdentity(ctx context.Context, envs config.Environments, settings map[string]map[string]any, provider harvest.Provider, dir, env string) (rootIdentity, error) {
	if !identified(envs, provider) {
		return rootIdentity{}, nil
	}
	profile := provider.Profile()
	block, err := readProviderBlock(dir, env, catalogueName(provider.Name()), profile.Scope.Argument)
	if err != nil {
		return rootIdentity{}, err
	}
	if block.scope == "" {
		return rootIdentity{}, fmt.Errorf("environments give identities to %s %ss, but the root's provider block names no %s in %s, so which one reads it isn't known", profile.Command, profile.Scope.Noun, profile.Scope.Noun, profile.Scope.Argument)
	}
	id := envs.IdentityFor(profile, block.scope)
	if len(id) == 0 {
		if env != "" && len(envs[env].Identities[profile.Command]) > 0 {
			return rootIdentity{}, fmt.Errorf("environment %s has an identity, but doesn't name %s %s, which the root is of: add it to the environment's %s", env, profile.Scope.Noun, block.scope, profile.Scope.Field)
		}
		return rootIdentity{}, nil
	}
	var names []string
	for _, name := range slices.Sorted(maps.Keys(envs)) {
		if len(envs[name].Identities[profile.Command]) > 0 && slices.ContainsFunc(envs[name].Scopes(profile.Command), func(s string) bool { return strings.EqualFold(s, block.scope) }) {
			names = append(names, name)
		}
	}
	from := "environment " + sentence.List(names, "and") + "'s identity"
	identifier, ok := provider.(harvest.ProviderWithRootIdentity)
	if !ok {
		return rootIdentity{}, fmt.Errorf("%s can't be used: %s reads with the run's credentials only", from, profile.Command)
	}
	vars, err := identifier.UseIdentity(ctx, harvest.RootIdentity{
		Identity: id, Scope: block.scope, Region: block.region, RoleARN: block.roleARN, Settings: settings[profile.Command],
	})
	if err != nil {
		return rootIdentity{}, fmt.Errorf("%s can't be used, so the root wasn't read: %w", from, err)
	}
	return rootIdentity{from: from, env: vars}, nil
}

// providerBlock is what a root's provider block says of where it reads.
type providerBlock struct {
	scope, region, roleARN string
}

// readProviderBlock reads the provider block without an alias, of the
// provider whose catalogue is name, in dir's providers.tf: its argument
// (the scope), region and assume_role, as environment env sets the
// variables of a root environments share.
func readProviderBlock(dir, env, name, argument string) (providerBlock, error) {
	var block providerBlock
	body, err := parseRootFile(filepath.Join(dir, rootfile.ProvidersFileName))
	if err != nil {
		return block, err
	}
	values, err := rootVariables(dir, env)
	if err != nil {
		return block, err
	}
	text := func(body *hclsyntax.Body, key string) string {
		attr := body.Attributes[key]
		if attr == nil {
			return ""
		}
		v, diags := attr.Expr.Value(&hcl.EvalContext{Variables: map[string]cty.Value{"var": cty.ObjectVal(values)}})
		if diags.HasErrors() || !v.IsWhollyKnown() || v.IsNull() {
			return ""
		}
		// allowed_account_ids is a list, of the one account.
		if (v.Type().IsTupleType() || v.Type().IsListType() || v.Type().IsSetType()) && v.LengthInt() == 1 {
			v = v.AsValueSlice()[0]
		}
		if v.IsNull() || !v.Type().Equals(cty.String) {
			return ""
		}
		return v.AsString()
	}
	for _, b := range body.Blocks {
		if b.Type != "provider" || len(b.Labels) != 1 || catalogueName(b.Labels[0]) != name || b.Body.Attributes["alias"] != nil {
			continue
		}
		block.scope, block.region = text(b.Body, argument), text(b.Body, "region")
		for _, inner := range b.Body.Blocks {
			if inner.Type == "assume_role" {
				block.roleARN = text(inner.Body, "role_arn")
			}
		}
		break
	}
	return block, nil
}

// rootVariables returns what the variables of the root in dir are set to:
// their defaults, and, for environment env of a root environments share,
// its var files' values over them, as Terraform reads them.
func rootVariables(dir, env string) (map[string]cty.Value, error) {
	values := map[string]cty.Value{}
	paths, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	set := func(name string, attr *hclsyntax.Attribute) {
		if v, diags := attr.Expr.Value(nil); !diags.HasErrors() {
			values[name] = v
		}
	}
	for _, path := range paths {
		body, err := parseRootFile(path)
		if err != nil {
			return nil, err
		}
		for _, b := range body.Blocks {
			if b.Type == "variable" && len(b.Labels) == 1 && b.Body.Attributes["default"] != nil {
				set(b.Labels[0], b.Body.Attributes["default"])
			}
		}
	}
	if env == "" {
		return values, nil
	}
	for _, file := range hclfile.ExistingVarFiles(dir, env) {
		body, err := parseRootFile(filepath.Join(dir, filepath.FromSlash(file)))
		if err != nil {
			return nil, err
		}
		for name, attr := range body.Attributes {
			set(name, attr)
		}
	}
	return values, nil
}

// parseRootFile parses the file at path of a root; an empty body for one
// that isn't there.
func parseRootFile(path string) (*hclsyntax.Body, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &hclsyntax.Body{}, nil
	}
	if err != nil {
		return nil, err
	}
	f, diags := hclsyntax.ParseConfig(content, path, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, diags
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return nil, fmt.Errorf("%s: not Terraform configuration", path)
	}
	return body, nil
}
