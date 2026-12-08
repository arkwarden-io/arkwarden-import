// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"maps"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
)

// Names reads only what the plan shows of the resources it imports, by
// address, and only for types the naming rules cover.
func TestNames(t *testing.T) {
	notImported := importing("aws_s3_bucket.kept", "aws_s3_bucket", map[string]any{"bucket": "kept"})
	notImported.Change.Importing = nil
	data := importing("data.aws_s3_bucket.read", "aws_s3_bucket", map[string]any{"bucket": "read"})
	data.Mode = tfjson.DataResourceMode
	p := &tfjson.Plan{ResourceChanges: []*tfjson.ResourceChange{
		importing("aws_s3_bucket.logs", "aws_s3_bucket", map[string]any{"bucket": "logs-prod", "region": "eu-west-2", "arn": "arn:aws:s3:::logs-prod"}),
		importing(`module.vpc.aws_vpc.this["a"]`, "aws_vpc", map[string]any{"tags": map[string]any{"Name": "main"}}),
		importing("azurerm_key_vault.app", "azurerm_key_vault", map[string]any{"name": "kv-app", "location": "uksouth", "tenant_id": "secret-ish"}),
		// Not covered, not named, or not imported: left out.
		importing("kubernetes_namespace.x", "kubernetes_namespace", map[string]any{"name": "x"}),
		importing("aws_s3_bucket.unknown", "aws_s3_bucket", map[string]any{}),
		notImported,
		data,
	}}
	want := map[string]nomenclature.Named{
		"aws_s3_bucket.logs":           {Name: "logs-prod", Location: "eu-west-2"},
		`module.vpc.aws_vpc.this["a"]`: {Name: "main"},
		"azurerm_key_vault.app":        {Name: "kv-app", Abbreviation: "kv", Location: "uksouth"},
	}
	if got := Names(p); !maps.Equal(got, want) {
		t.Errorf("Names:\n got %v\nwant %v", got, want)
	}
	if got := Names(nil); got == nil || len(got) != 0 {
		t.Errorf("Names(nil): got %v, want an empty map", got)
	}
}
