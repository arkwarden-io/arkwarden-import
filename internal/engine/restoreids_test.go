// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
)

// nestedIDSchemas has a launch template block and a notification's queues,
// whose ids OpenTofu leaves out, and a rule whose id it writes.
func nestedIDSchemas() *tfjson.ProviderSchemas {
	text := func(computed bool) *tfjson.SchemaAttribute {
		return &tfjson.SchemaAttribute{AttributeType: cty.String, Optional: true, Computed: computed}
	}
	block := func(attributes map[string]*tfjson.SchemaAttribute) *tfjson.SchemaBlockType {
		return &tfjson.SchemaBlockType{NestingMode: tfjson.SchemaNestingModeList, Block: &tfjson.SchemaBlock{Attributes: attributes}}
	}
	return &tfjson.ProviderSchemas{Schemas: map[string]*tfjson.ProviderSchema{
		"registry.opentofu.org/hashicorp/aws": {ResourceSchemas: map[string]*tfjson.Schema{
			"aws_autoscaling_group": {Block: &tfjson.SchemaBlock{NestedBlocks: map[string]*tfjson.SchemaBlockType{
				"launch_template": block(map[string]*tfjson.SchemaAttribute{"id": text(true), "name": text(true), "version": text(false)}),
				"rule":            block(map[string]*tfjson.SchemaAttribute{"id": text(false), "name": text(false)}),
			}}},
			"aws_s3_bucket_notification": {Block: &tfjson.SchemaBlock{NestedBlocks: map[string]*tfjson.SchemaBlockType{
				"queue": block(map[string]*tfjson.SchemaAttribute{"id": text(true), "queue_arn": text(false)}),
			}}},
		}},
	}}
}

const nestedIDConfig = `resource "aws_autoscaling_group" "a" {
  launch_template {
    name    = "web"
    version = "$Latest"
  }
  rule {
    name = "r"
  }
}

resource "aws_s3_bucket_notification" "b" {
  queue {
    queue_arn = "arn:one"
  }
  queue {
    queue_arn = "arn:two"
  }
}
`

func nestedIDPlan() *tfjson.Plan {
	imported := func(address string, before map[string]any) *tfjson.ResourceChange {
		return &tfjson.ResourceChange{Address: address, Mode: tfjson.ManagedResourceMode, Change: &tfjson.Change{
			Actions: tfjson.Actions{tfjson.ActionNoop}, Before: before, Importing: &tfjson.Importing{ID: address},
		}}
	}
	return &tfjson.Plan{ResourceChanges: []*tfjson.ResourceChange{
		imported("aws_autoscaling_group.a", map[string]any{
			"launch_template": []any{map[string]any{"id": "lt-1", "name": "web", "version": "$Latest"}},
			"rule":            []any{map[string]any{"id": "rule-1", "name": "r"}},
		}),
		imported("aws_s3_bucket_notification.b", map[string]any{
			"queue": []any{map[string]any{"id": "q1", "queue_arn": "arn:one"}, map[string]any{"id": "q2", "queue_arn": "arn:two"}},
		}),
	}}
}

// restored runs restoreNestedIDs on nestedIDConfig, in a root whose
// providers come from registry, and returns generated.tf and the calls.
func restored(t *testing.T, registry string, plan *tfjson.Plan, opts Options, validations ...*tfjson.ValidateOutput) (string, string) {
	t.Helper()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.GeneratedFileName, nestedIDConfig)
	writeConfig(t, dir, ".terraform.lock.hcl", "provider \""+registry+"/hashicorp/aws\" {\n  version = \"6.73.0\"\n}\n")
	tf := &fakeTerraform{dir: dir, schemas: nestedIDSchemas(), validations: validations}
	g := &generation{tf: tf, dir: dir, generated: dir + "/" + rootfile.GeneratedFileName, opts: opts, r: &run.Run{}, result: &Result{}}
	if plan != nil {
		tf.shown = plan
	} else {
		tf.plans = []fakePlan{{diags: []tfjson.Diagnostic{errorAt(1, "No", "plan")}}}
	}
	if err := g.restoreNestedIDs(t.Context()); err != nil {
		t.Fatal(err)
	}
	return readFile(t, dir, rootfile.GeneratedFileName), strings.Join(tf.calls, ",")
}

// The ids OpenTofu left out come back from what the import read, each in
// its own block, and of a launch template's id and name, which the
// provider doesn't let both be set, the id stays, as with Terraform.
func TestRestoreNestedIDs(t *testing.T) {
	t.Parallel()
	const conflict = "Conflicting configuration arguments"
	got, _ := restored(t, "registry.opentofu.org", nestedIDPlan(), Options{}, &tfjson.ValidateOutput{Diagnostics: []tfjson.Diagnostic{
		errorAt(3, conflict, `"launch_template.0.id": conflicts with launch_template.0.name`),
		errorAt(4, conflict, `"launch_template.0.name": conflicts with launch_template.0.id`),
	}})
	want := `resource "aws_autoscaling_group" "a" {
  launch_template {
    id      = "lt-1"
    version = "$Latest"
  }
  rule {
    name = "r"
  }
}

resource "aws_s3_bucket_notification" "b" {
  queue {
    id        = "q1"
    queue_arn = "arn:one"
  }
  queue {
    id        = "q2"
    queue_arn = "arn:two"
  }
}
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRestoreNestedIDsLeavesAlone(t *testing.T) {
	t.Parallel()
	invalid := &tfjson.ValidateOutput{Diagnostics: []tfjson.Diagnostic{errorAt(1, "Unsupported", "not this")}}
	other := nestedIDPlan()
	other.ResourceChanges[0].Change.Before.(map[string]any)["launch_template"] = []any{}
	other.ResourceChanges[1].Change.Before.(map[string]any)["queue"] = []any{
		map[string]any{"id": "q9", "queue_arn": "arn:nine"}, map[string]any{"id": "", "queue_arn": "arn:two"},
	}
	for name, tc := range map[string]struct {
		registry    string
		plan        *tfjson.Plan
		opts        Options
		validations []*tfjson.ValidateOutput
		noCalls     bool
	}{
		"Terraform's roots":             {registry: "registry.terraform.io", plan: nestedIDPlan(), noCalls: true},
		"objects that aren't the block": {registry: "registry.opentofu.org", plan: other},
		"ids the catalogue leaves out":  {registry: "registry.opentofu.org", plan: nestedIDPlan(), opts: Options{Omit: map[string][]string{"*": {"*.id"}}}},
		"a root that doesn't plan":      {registry: "registry.opentofu.org"},
		"ids that aren't valid":         {registry: "registry.opentofu.org", plan: nestedIDPlan(), validations: []*tfjson.ValidateOutput{invalid, invalid}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, calls := restored(t, tc.registry, tc.plan, tc.opts, tc.validations...)
			if got != nestedIDConfig {
				t.Errorf("changed:\n%s", got)
			}
			if tc.noCalls && calls != "" {
				t.Errorf("calls: %s", calls)
			}
		})
	}
}

// A plan an earlier step made is read again rather than planning anew.
func TestRestoreNestedIDsReusesPlan(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(g *generation){
		"the last plan":          func(g *generation) { g.last = &shownPlan{plan: nestedIDPlan()} },
		"the secrets step's own": func(g *generation) { g.imported = nestedIDPlan() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeConfig(t, dir, rootfile.GeneratedFileName, nestedIDConfig)
			writeConfig(t, dir, ".terraform.lock.hcl", `provider "registry.opentofu.org/hashicorp/aws" {}`)
			tf := &fakeTerraform{dir: dir, schemas: nestedIDSchemas()}
			g := &generation{tf: tf, dir: dir, generated: dir + "/" + rootfile.GeneratedFileName, r: &run.Run{}, result: &Result{}}
			set(g)
			if err := g.restoreNestedIDs(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir, rootfile.GeneratedFileName); !strings.Contains(got, `"lt-1"`) {
				t.Errorf("no id:\n%s", got)
			}
			if calls := strings.Join(tf.calls, ","); strings.Contains(calls, "plan") {
				t.Errorf("planned again: %s", calls)
			}
		})
	}
}
