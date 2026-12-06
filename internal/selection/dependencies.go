// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"maps"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// MaxDependencies is the most resources Dependencies adds to a selection:
// a run that would add more keeps the first it found, in the order it found
// them, and leaves the rest to the data sources and variables that read them.
const MaxDependencies = 500

// Node is a listed resource as Dependencies sees it: the IDs that name
// it, and the values it holds that may name other resources.
type Node struct {
	// IDs name the resource: its import ID, and the ID its lister recorded
	// where that differs.
	IDs []string
	// Inside are the IDs that name the resource itself, which may sit inside
	// another resource's, as an Azure subnet's inside its virtual network's:
	// only the resources they start with count, not an equal ID, which a
	// resource shares with its children and its parent alike.
	Inside []string
	// Refs are what its lister recorded that names the resources it belongs
	// to, such as an AWS subnet's vpc_id (see referenceAttribute).
	Refs []string
}

// NodeOf returns the node of a listed resource with the import ID id,
// from what the listing already holds: its IDs, and the attributes its
// lister recorded that name resources (see referenceAttribute).
func NodeOf(r harvest.Resource, id string) Node {
	n := Node{IDs: []string{id}}
	if r.Observed == nil {
		n.Inside = n.IDs
		return n
	}
	if r.Observed.ID != "" && r.Observed.ID != id {
		n.IDs = append(n.IDs, r.Observed.ID)
	}
	n.Inside = n.IDs
	for _, key := range slices.Sorted(maps.Keys(r.Observed.Attributes)) {
		if value := r.Observed.Attributes[key]; value != "" && referenceAttribute(key) {
			n.Refs = append(n.Refs, value)
		}
	}
	return n
}

// referenceAttribute reports whether a listed attribute named key holds
// the name of another resource, as the listers name them (vpc_id,
// target_group_arn, resource_group_name), which leaves out the flags and
// settings they record besides.
func referenceAttribute(key string) bool {
	for _, suffix := range []string{"_id", "_arn", "_name"} {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}
	return false
}

// Dependencies returns the indexes of the nodes of left that those of
// chosen refer to, directly or through each other, in the order it finds
// them, at most limit; more says it stopped there, with more to add. A
// node refers to another if one of its Refs is one of the other's IDs or
// starts with one and a slash, or one of its Inside IDs starts with one
// and a slash. Case doesn't count in a value that starts with one of
// foldCase's prefixes (see harvest.Traits.CaseInsensitiveIDs). Nothing here
// asks the cloud: the nodes are what the run listed. Each node is added
// once, so that a cycle ends.
func Dependencies(chosen, left []Node, foldCase []string, limit int) (found []int, more bool) {
	index := map[string][]int{}
	for i, n := range left {
		for _, id := range n.IDs {
			if id != "" {
				k := foldKey(id, foldCase)
				index[k] = append(index[k], i)
			}
		}
	}
	type queued struct {
		node Node
		at   int // its index in left, -1 for a chosen node
	}
	added := make([]bool, len(left))
	queue := make([]queued, 0, len(chosen))
	for _, n := range chosen {
		queue = append(queue, queued{n, -1})
	}
	for len(queue) > 0 {
		q := queue[0]
		queue = queue[1:]
		var keys []string
		for _, ref := range q.node.Refs {
			keys = append(keys, keysOf(ref, foldCase, false)...)
		}
		for _, id := range q.node.Inside {
			keys = append(keys, keysOf(id, foldCase, true)...)
		}
		for _, k := range keys {
			for _, j := range index[k] {
				if j == q.at || added[j] {
					continue
				}
				if len(found) >= limit {
					return found, true
				}
				added[j] = true
				found = append(found, j)
				queue = append(queue, queued{left[j], j})
			}
		}
	}
	return found, false
}

// keysOf returns the keys, as foldKey makes them, of the paths the value v is
// inside of: v up to each of its slashes, and, unless inside is set, v
// itself.
func keysOf(v string, foldCase []string, inside bool) []string {
	var keys []string
	if !inside {
		keys = append(keys, foldKey(v, foldCase))
	}
	for i := len(v) - 1; i > 0; i-- {
		if v[i] == '/' {
			keys = append(keys, foldKey(v[:i], foldCase))
		}
	}
	return keys
}

// foldKey is v as an index key: in lower case if it starts like a value whose
// case doesn't count.
func foldKey(v string, foldCase []string) string {
	lower := strings.ToLower(v)
	for _, prefix := range foldCase {
		if strings.HasPrefix(lower, strings.ToLower(prefix)) {
			return lower
		}
	}
	return v
}
