// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// TagSeedPrefix starts a seed that names resources by a tag or label
// rather than by an ID: tag:<key>=<value>, or tag:<key> for any value.
const TagSeedPrefix = "tag:"

// Seed is where an application starts, as discover --app names it: one
// resource by its ID or ARN, or every resource with a tag.
type Seed struct {
	// Raw is the seed as it was given.
	Raw string
	// ID is the import ID or ARN of the resource, for a seed that isn't a
	// tag.
	ID string
	// Key, Value and AnyValue are the tag of a tag seed: Value is
	// ignored with AnyValue.
	Key, Value string
	AnyValue   bool
	isTag      bool
}

// ParseSeed parses a seed: tag:<key>=<value>, tag:<key>, or an ID or ARN.
func ParseSeed(raw string) (Seed, error) {
	if strings.TrimSpace(raw) == "" {
		return Seed{}, errors.New("an application seed is empty")
	}
	if strings.IndexFunc(raw, unicode.IsControl) >= 0 || raw != strings.TrimSpace(raw) {
		return Seed{}, fmt.Errorf("application seed %q has spaces around it or a control character", raw)
	}
	rest, ok := strings.CutPrefix(raw, TagSeedPrefix)
	if !ok {
		return Seed{Raw: raw, ID: raw}, nil
	}
	key, value, hasValue := strings.Cut(rest, "=")
	if key == "" || (hasValue && value == "") {
		return Seed{}, fmt.Errorf("application seed %q isn't tag:<key>=<value> or tag:<key>", raw)
	}
	return Seed{Raw: raw, Key: key, Value: value, AnyValue: !hasValue, isTag: true}, nil
}

// ParseSeeds parses seeds (see ParseSeed), each once, and returns the
// errors of all that fail together.
func ParseSeeds(raw []string) ([]Seed, error) {
	var seeds []Seed
	var errs []error
	seen := map[string]bool{}
	for _, r := range raw {
		s, err := ParseSeed(r)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !seen[r] {
			seen[r] = true
			seeds = append(seeds, s)
		}
	}
	return seeds, errors.Join(errs...)
}

// AppNode is a listed resource as AppScope sees it: its node (see
// NodeOf) and its tags, as the listing read them.
type AppNode struct {
	Node
	Tags map[string]string
	// Account is the account, subscription or project the resource was
	// listed in, with its provider: what AppScope keeps a reference within,
	// as an ID names one resource only in its own account. Resources listed
	// without one all share the empty account.
	Account string
}

// matches reports whether the seed names n, an ID by the IDs of its node,
// a tag by its tags.
func (s Seed) matches(n AppNode, foldCase []string) bool {
	if s.isTag {
		v, ok := n.Tags[s.Key]
		return ok && (s.AnyValue || v == s.Value)
	}
	want := foldKey(s.ID, foldCase)
	for _, id := range n.IDs {
		if foldKey(id, foldCase) == want {
			return true
		}
	}
	return false
}

// AppScope works out which of nodes belong to the application that seeds
// start: the resources they name, what they refer to, directly or through
// each other, and with dependents what refers to them, directly or through
// each other too. It works from nodes alone, as Dependencies does, so that
// it asks the cloud for nothing, and follows references through every node,
// whether or not it will be imported: the caller decides that, so that a
// resource the cloud manages stays left out, as its dependencies are still
// the application's. A reference is followed only to a node of the same account,
// across its regions and global services, as an ID names one resource only
// in its account; a seed names a node in whichever account lists it. found
// says which seeds named a node. Each node is reached once, so that a cycle
// ends.
func AppScope(nodes []AppNode, seeds []Seed, foldCase []string, dependents bool) (in []bool, found []bool) {
	in, found = make([]bool, len(nodes)), make([]bool, len(seeds))
	seeded := make([]bool, len(nodes))
	plain := make([]Node, len(nodes))
	for i, n := range nodes {
		plain[i] = n.Node
		for j, s := range seeds {
			if s.matches(n, foldCase) {
				in[i], seeded[i], found[j] = true, true, true
			}
		}
	}
	index := newRefIndex(plain, foldCase)
	// referred is what node i refers to, within its own account: across its
	// regions and its global services, but not in another account, where the
	// same ID names another resource.
	referred := func(i int) []int {
		var same []int
		for _, j := range index.referred(plain[i], i) {
			if nodes[j].Account == nodes[i].Account {
				same = append(same, j)
			}
		}
		return same
	}
	var reverse [][]int
	if dependents {
		reverse = make([][]int, len(nodes))
	}
	var queue []int
	for i := range nodes {
		if in[i] {
			queue = append(queue, i)
		}
	}
	// What the seeds refer to, through each other.
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range referred(i) {
			if !in[j] {
				in[j] = true
				queue = append(queue, j)
			}
		}
	}
	if !dependents {
		return in, found
	}
	// What refers to the seeds, through each other: the references the
	// other way round, from the seeds only, not from what they refer to.
	for i := range nodes {
		for _, j := range referred(i) {
			reverse[j] = append(reverse[j], i)
		}
	}
	for i, ok := range seeded {
		if ok {
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		for _, j := range reverse[i] {
			if !seeded[j] {
				seeded[j] = true
				in[j] = true
				queue = append(queue, j)
			}
		}
	}
	return in, found
}
