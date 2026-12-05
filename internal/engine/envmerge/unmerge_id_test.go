// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package envmerge

import (
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// The import block of a resource that is no longer in the cloud writes its
// ID as a literal: an ID with a template sequence, a quote or a control
// character, as an IAM policy path can have, reads back as the same string
// and never as an expression.
func TestUnmergedImportIDIsLiteral(t *testing.T) {
	t.Parallel()
	dir := writeUnmergeRoot(t)
	for _, id := range []string{
		"arn:aws:iam::1:policy/${path.cwd}/p",
		"arn:aws:iam::1:policy/%{ if true }x%{ endif }/p",
		`arn:aws:iam::1:policy/${"a"}/p`,
		"arn:aws:iam::1:policy/a\tb\\c\x01/p",
	} {
		blocks, why, err := UnmergedBlocks(dir, devEnv, map[string]string{"aws_sqs_queue.orders": id})
		if err != nil || why != "" {
			t.Fatalf("%q: %q %v", id, why, err)
		}
		f, diags := hclsyntax.ParseConfig([]byte(blocks["aws_sqs_queue.orders"].Import), "imports.tf", hcl.InitialPos)
		if diags.HasErrors() {
			t.Errorf("%q: the import block doesn't parse: %s\n%s", id, diags, blocks["aws_sqs_queue.orders"].Import)
			continue
		}
		attr := f.Body.(*hclsyntax.Body).Blocks[0].Body.Attributes["id"]
		got, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || got.AsString() != id {
			t.Errorf("%q: the id reads back as %#v (%s)", id, got, diags)
		}
	}
}
