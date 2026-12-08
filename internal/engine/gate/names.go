// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
)

// Names returns the cloud name of each resource the plan imports, by
// address, for the types the naming rules cover (see
// nomenclature.NamedFrom): the value of the argument that holds the name,
// or the Name tag, the vendor's abbreviation for the resource, and where
// it is. A resource whose name the plan doesn't show is left out. It reads
// only values the gate's plan already holds, so it costs no Terraform or
// cloud call, and keeps nothing else of them.
func Names(p *tfjson.Plan) map[string]nomenclature.Named {
	names := map[string]nomenclature.Named{}
	if p == nil {
		return names
	}
	for _, rc := range p.ResourceChanges {
		if rc.Mode != tfjson.ManagedResourceMode || rc.Change == nil || rc.Change.Importing == nil {
			continue
		}
		after, ok := rc.Change.After.(map[string]any)
		if !ok {
			continue
		}
		if n, ok := nomenclature.NamedFrom(rc.Type, after); ok {
			names[rc.Address] = n
		}
	}
	return names
}
