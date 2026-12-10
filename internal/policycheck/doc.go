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
// Evaluate is what discover --policy and the policy command call: it
// judges the entries and records the findings on them, with a header that
// digests the policies and the engine's releases (see Apply). Findings
// are advice by nature: nothing here decides an exit code or changes an
// entry's include. Import --policy calls it too, before it reads anything, and the
// importer decides what --policy-fail-on makes of the findings: the
// findings a file stores never decide that, as anyone can edit the file
// (the digests don't sign them), so the entries are always judged afresh.
package policycheck
