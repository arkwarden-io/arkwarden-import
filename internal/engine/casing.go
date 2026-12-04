// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// CanonicalizeCase spells the string arguments of the resources of f that
// the catalogue lists canonical spellings of (see
// catalogue.Catalogue.CanonicalCase) as the provider validates them: a
// value that differs from a spelling only in case, such as an Azure security
// rule's protocol tcp, which Azure takes and returns as it was written but
// azurerm accepts only as Tcp, is written as the spelling. Terraform writes
// the value the provider read back, and a configuration that spells it any
// other way fails validation, which leaves the resource out of the import.
// It reports whether it changed anything.
func CanonicalizeCase(f *hclfile.File) bool {
	changed := false
	for _, block := range f.Edit().Body().Blocks() {
		if block.Type() != "resource" || len(block.Labels()) != 2 {
			continue
		}
		for argument, spellings := range catalogue.ForType(block.Labels()[0]).CanonicalCase(block.Labels()[0]) {
			value, ok := literalStringAttr(block.Body(), argument)
			if !ok {
				continue
			}
			for _, spelling := range spellings {
				if spelling != value && strings.EqualFold(spelling, value) {
					block.Body().SetAttributeValue(argument, cty.StringVal(spelling))
					changed = true
					break
				}
			}
		}
	}
	return changed
}
