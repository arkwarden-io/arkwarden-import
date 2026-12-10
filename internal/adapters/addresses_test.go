// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// A key a cloud holds is any text: the address HCL reads back must index
// by that text, not by a template or an escape HCL can't read.
func TestIndexedAddressReadsBackTheKey(t *testing.T) {
	t.Parallel()
	for name, key := range map[string]string{
		"plain":            "default--roles/viewer--user:a@b.c",
		"interpolation":    "a${b}",
		"directive":        "%{if}",
		"a tab":            "a\tb",
		"a bell":           "a\ab",
		"a quote and back": `a"b\c`,
	} {
		t.Run(name, func(t *testing.T) {
			address, err := indexedAddress("module.m.r.this", key)
			if err != nil {
				t.Fatal(err)
			}
			if strings.ContainsAny(address, "\a\t\n") {
				t.Errorf("address %q has a raw control byte", address)
			}
			traversal, diags := hclsyntax.ParseTraversalAbs([]byte(address), "", hcl.InitialPos)
			if diags.HasErrors() {
				t.Fatalf("address %q doesn't parse: %s", address, diags)
			}
			index, ok := traversal[len(traversal)-1].(hcl.TraverseIndex)
			if !ok || index.Key.AsString() != key {
				t.Errorf("address %q indexes by %#v, want %q", address, traversal[len(traversal)-1], key)
			}
		})
	}
	if got, _ := indexedAddress("r.this", "plain"); got != `r.this["plain"]` {
		t.Errorf("plain key: got %s", got)
	}
}

// An address HCL can't read declines the cluster: it would otherwise fail
// the whole root.
func TestIndexedAddressDeclinesWhatHCLCannotRead(t *testing.T) {
	t.Parallel()
	_, err := indexedAddress("not an address", "key")
	if !IsDecline(err) {
		t.Errorf("got %v, want a decline", err)
	}
}

// A condition title is free text a person with IAM admin sets: its
// address, which the module's call is retargeted with, must still parse.
func TestGoogleProjectIAMAddressesParseForAnyConditionTitle(t *testing.T) {
	t.Parallel()
	for name, title := range map[string]string{
		"interpolation": `a$${b}`,
		"directive":     `%%{if}`,
		"a tab":         `a\tb`,
		"a bell":        `a\u0007b`,
	} {
		t.Run(name, func(t *testing.T) {
			src := strings.Replace(googleProjectIAMCluster, `"until-2030"`, `"`+title+`"`, 1)
			call, err := googleProjectIAM.Map(cluster(t, src))
			if err != nil {
				t.Fatal(err)
			}
			address := call.Addresses["google_project_iam_member.auditor_alice"]
			if _, diags := hclsyntax.ParseTraversalAbs([]byte("module.project_iam."+address), "", hcl.InitialPos); diags.HasErrors() {
				t.Errorf("address %q doesn't parse: %s", address, diags)
			}
		})
	}
}
