// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"cmp"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// InputVersion is the version of the input document, which
// schemas/policy-input-v1.schema.json describes.
const InputVersion = 1

// Input is what a policy sees about one selection entry, as input.
type Input struct {
	Version  int      `json:"version"`
	Resource Resource `json:"resource"`
}

// Resource is the entry a policy judges, input.resource.
type Resource struct {
	// Key names the entry, as findings refer to it.
	Key      string            `json:"key"`
	Provider string            `json:"provider"`
	Scope    string            `json:"scope"`
	Type     string            `json:"type"`
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Service  string            `json:"service"`
	Tags     map[string]string `json:"tags"`
	Reason   string            `json:"reason"`
	Include  bool              `json:"include"`
	// Unread lists the fields the entry has no value for, which a policy
	// treats as unknown, not as missing.
	Unread []string `json:"unread"`
}

// Inputs returns the input of each entry of f, in the order of their
// keys: scope, type, then ID. The same file gives the same inputs in the
// same order. Rules and defaults decide nothing here: only the entries
// are judged, with the include they have.
func Inputs(f *selection.File) []Input {
	inputs := make([]Input, 0, len(f.Resources))
	for _, r := range f.Resources {
		inputs = append(inputs, inputOf(r))
	}
	slices.SortStableFunc(inputs, func(a, b Input) int {
		return cmp.Or(
			cmp.Compare(a.Resource.Scope, b.Resource.Scope),
			cmp.Compare(a.Resource.Type, b.Resource.Type),
			cmp.Compare(a.Resource.ID, b.Resource.ID),
		)
	})
	return inputs
}

func inputOf(r selection.Resource) Input {
	// As the file is written: a policy, its findings and the report that
	// carries them never see a tag that looks like a secret, whatever a
	// hand edit left in the file.
	tags := map[string]string{}
	for k, v := range selection.MaskTags(r.Tags) {
		tags[k] = v
	}
	unread := []string{}
	// The query service lists through list resources, which return no
	// tags: unless the provider read some, an empty set is unknown there.
	if r.TagsUnread() {
		unread = append(unread, "tags")
	}
	return Input{Version: InputVersion, Resource: Resource{
		Key:      keyOf(r),
		Provider: providerOf(r),
		Scope:    r.Scope,
		Type:     r.Type,
		ID:       r.ID,
		Name:     r.Name,
		Service:  r.Service,
		Tags:     tags,
		Reason:   r.Reason,
		Include:  r.Include,
		Unread:   unread,
	}}
}

// keyOf returns the key of an entry: its scope, type and ID, the scope
// left out of an entry that has none.
func keyOf(r selection.Resource) string {
	key := r.Type + " " + r.ID
	if r.Scope != "" {
		key = r.Scope + " " + key
	}
	return key
}

// providerOf returns the provider that lists the entry: the first part of
// its scope, else the part of its type before the first underscore.
func providerOf(r selection.Resource) string {
	if provider, _, ok := strings.Cut(r.Scope, "/"); ok && provider != "" {
		return provider
	}
	provider, _, _ := strings.Cut(r.Type, "_")
	return provider
}
