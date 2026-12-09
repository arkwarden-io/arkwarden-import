// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package policycheck judges the entries of a selection file against the
// user's OPA policies before anything is imported: the inventory stage of
// the policy checks (stage 1 of plan B in the planning docs).
//
// Inputs turns a loaded selection file into one input document per entry,
// as schemas/policy-input-v1.schema.json describes, in a deterministic
// order. Check writes them where conftest reads them, runs conftest on
// them in the namespace "inventory" with the policies' directories, and
// reads its report as Findings. The package makes no cloud call: the
// input is the selection file alone, so it works offline, in CI and from
// a reviewed file.
//
// A policy is Rego in package inventory. It sees one entry as
// input.resource and says what is wrong with deny and warn rules, which
// return a message, or an object with a msg and the rule's name in rule:
//
//	package inventory
//
//	import rego.v1
//
//	deny contains {"msg": "no owner tag", "rule": "owner-tag"} if {
//		input.resource.include
//		not "tags" in input.resource.unread
//		not input.resource.tags.owner
//	}
//
// Policies run as the gate's do: only local directories, nothing fetched,
// and without the built-in functions that reach the network or read files
// (see gate.ConftestCapabilities).
//
// The package is not used yet. The CLI wiring (B2 of the plan) is next:
// discover --policy and a policy subcommand call Check, and the results
// go inline on the selection entries; B3 then adds --policy-fail-on and
// exit code 6. Until then findings are advisory by nature: nothing here
// decides an exit code or changes an entry's include.
package policycheck
