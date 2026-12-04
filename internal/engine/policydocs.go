// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
)

// policyDocumentsHeader starts data.tf where its policy documents are all it
// has.
const policyDocumentsHeader = "# The policies of the resources, written as policy documents.\n"

// PolicyDocuments says how Options.PolicyDocuments writes policies.
type PolicyDocuments = run.PolicyDocuments

// policyNotes say, by resource address and argument, why a policy stayed
// the jsonencode call Terraform wrote.
type policyNotes map[string]string

// list returns the notes as the warnings of the root, in order.
func (n policyNotes) list() []string {
	keys := make([]string, 0, len(n))
	for k := range n {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, "policy-style document: "+k+" stays as Terraform wrote it, not a policy document: "+n[k])
	}
	return out
}

// addPolicyDocuments writes the policies that the arguments of
// Options.PolicyDocuments hold as jsonencode({...}), in generated.tf, as
// aws_iam_policy_document data sources, which it adds to data.tf, and has
// the arguments read their json: assume_role_policy =
// data.aws_iam_policy_document.app.json. A policy is written so only where
// the data source writes the same policy exactly (see parsePolicy and
// checkPolicy); the others stay as they are, and notes says why. It leaves
// the resources in skip as they are (see tidying.settle), and returns the
// resources it changed.
func addPolicyDocuments(ws *run.Workspace, docs PolicyDocuments, taken Names, skip map[string]int, notes policyNotes) (map[string]bool, error) {
	generated, err := ws.Load(rootfile.GeneratedFileName)
	if err != nil {
		return nil, err
	}
	data, err := newDataBlocks(ws, taken)
	if err != nil {
		return nil, err
	}
	edited := map[string]bool{}
	var blocks []*hclwrite.Block
	for _, res := range generated.Resources() {
		typ := AddressType(res.Address)
		for _, argument := range docs.Arguments[typ] {
			attr, ok := res.Syntax.Body.Attributes[argument]
			if !ok {
				continue
			}
			what := res.Address + " " + argument
			doc, err := parsePolicy(attr.Expr, generated.Src)
			if errors.Is(err, errNotJSONEncode) {
				continue
			}
			if err == nil && skip[res.Address] > 0 {
				err = errors.New("the plan changed with the data source")
			}
			var block *hclwrite.Block
			var name string
			if err == nil {
				name = data.name(docs.DataSource, res.Address, argument)
				var provider hclwrite.Tokens
				if p := res.Syntax.Body.Attributes["provider"]; p != nil {
					r := p.Expr.Range()
					provider = hclfile.ParseExpr(string(generated.Src[r.Start.Byte:r.End.Byte]))
				}
				block, err = doc.block(docs.DataSource, name, provider)
			}
			if err == nil {
				err = checkPolicy(attr.Expr, block)
			}
			if err != nil {
				notes[what] = err.Error()
				continue
			}
			delete(notes, what)
			data.used[docs.DataSource+"."+name] = true
			res.Write.Body().SetAttributeTraversal(argument, policyReference(docs.DataSource, name))
			blocks = append(blocks, block)
			edited[res.Address] = true
		}
	}
	if len(edited) == 0 {
		return nil, nil
	}
	ws.Save(generated)
	header := rootfile.DataFileHeader
	if !ws.Has(rootfile.DataFileName) {
		header = policyDocumentsHeader
	}
	return edited, ws.AppendBlocks(rootfile.DataFileName, header, blocks)
}

// checkPolicy fails unless the data source of block writes the policy that
// the jsonencode call value does, as the provider would: where the
// document is constant (see samePolicy). Where it refers to values only a
// plan knows, parsePolicy has kept what it reads of them as written.
func checkPolicy(value hclsyntax.Expression, block *hclwrite.Block) error {
	written, err := providerJSON(block)
	if errors.Is(err, errNotConstant) {
		return nil
	}
	if err != nil {
		return err
	}
	original, ok := policyOf(value)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(written)
	if err != nil {
		return err
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		return err
	}
	if !samePolicy(original, got) {
		return errors.New("the data source writes another policy than this one")
	}
	return nil
}

// name returns the name of the data source that writes the argument of
// the resource at address, other than the names in use: the resource's
// label, for the argument that is the policy of a resource that is one
// (aws_s3_bucket_policy.logs, policy), and the label and what the
// argument is for otherwise (aws_iam_role.app, assume_role_policy:
// app_assume_role).
func (d *dataBlocks) name(source, address, argument string) string {
	typ, label, _ := strings.Cut(address, ".")
	base := label
	switch {
	case argument == "assume_role_policy":
		base = label + "_assume_role"
	case argument == "access_policies":
		base = label + "_access"
	case argument == "policy" && !strings.HasSuffix(typ, "policy"):
		base = label + "_policy"
	}
	name := base
	for n := 2; d.used[source+"."+name]; n++ {
		name = fmt.Sprintf("%s_%d", base, n)
	}
	return name
}

// policyDocuments is the pass that writes the policies of
// Options.PolicyDocuments as data sources (see addPolicyDocuments). If the
// plan rejects them all, they stay as Terraform wrote them, and the notes
// say that instead.
func (t *tidying) policyDocuments() (*tidyEdit, error) {
	opts := t.r.Opts
	if opts.PolicyDocuments == nil {
		return nil, nil
	}
	written := false
	edit := func(skip map[string]int) (map[string]bool, error) {
		edited, err := addPolicyDocuments(t.ws, *opts.PolicyDocuments, t.r.Taken, skip, t.policyNotes)
		written = written || len(edited) > 0
		return edited, err
	}
	return &tidyEdit{edit: resourceEdit(edit), finish: func(kept bool) error {
		if !kept && written {
			clear(t.policyNotes)
			t.policyNotes["the policies"] = "the plan changed with the data sources, so none was written as one"
		}
		return nil
	}}, nil
}
