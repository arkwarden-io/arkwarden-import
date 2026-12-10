// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// indexedAddress returns base[key], the address of a resource, or output
// path, a module keys by a name a cloud holds: key is written as HCL
// writes a string, which doubles a template sequence and escapes a
// control byte, where strconv.Quote leaves ${ and %{ live and writes
// escapes HCL can't read. A key HCL can't write as a string literal,
// such as invalid UTF-8, declines the cluster, as an address nothing
// can parse would fail the whole root.
func indexedAddress(base, key string) (string, error) {
	address := base + "[" + string(hclwrite.TokensForValue(cty.StringVal(key)).Bytes()) + "]"
	if _, diags := hclsyntax.ParseTraversalAbs([]byte(address), "", hcl.InitialPos); diags.HasErrors() {
		return "", Declinef("%s isn't an address HCL can read: %s", base, diags.Error())
	}
	return address, nil
}
