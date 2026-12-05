// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"context"
	"fmt"

	"github.com/hashicorp/go-version"
)

// moduleImportsMinimum is the first Terraform release whose import blocks in
// child modules work for every case the engine writes: 1.16.0 added them
// (hashicorp/terraform#38352), but imported only the first instance of a
// resource with a for_each or count, which 1.16.1 fixed (#39068).
var moduleImportsMinimum = version.Must(version.NewVersion("1.16.1"))

// ModuleImportsUnsupported says why the binary b, at execPath, can't run
// import blocks in a child module, or "" if it can: OpenTofu only allows
// them in the root module (opentofu/opentofu#1914), and Terraform before
// 1.16.1 has none or loses some.
func (b Binary) ModuleImportsUnsupported(ctx context.Context, execPath string) (string, error) {
	if b.Name != TerraformBinary.Name {
		return fmt.Sprintf("%s allows import blocks in the root module only", b.Name), nil
	}
	v, err := BinaryVersion(ctx, execPath)
	if err != nil {
		return "", fmt.Errorf("%s at %s: %w", b.Name, execPath, err)
	}
	return moduleImportsReason(b.Name, v), nil
}

// moduleImportsReason is ModuleImportsUnsupported for the Terraform
// release v.
func moduleImportsReason(name string, v *version.Version) string {
	if v.LessThan(moduleImportsMinimum) {
		return fmt.Sprintf("%s %s is older than %s, the first release with import blocks in modules that import every instance", name, v, moduleImportsMinimum)
	}
	return ""
}
