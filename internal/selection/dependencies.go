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
	// Type is the resource type, which a reference to it must fit (see
	// Ref.fits); empty, any reference may.
	Type string
	// Refs are what its lister recorded that names the resources it belongs
	// to, such as an AWS subnet's vpc_id (see referenceAttribute).
	Refs []Ref
}

// Ref is a value a lister recorded that names another resource, and the
// attribute it recorded it under, which says what kind of resource it names.
type Ref struct {
	Attr, Value string
}

// NodeOf returns the node of a listed resource with the import ID id,
// from what the listing already holds: its IDs, and the attributes its
// lister recorded that name resources (see referenceAttribute).
func NodeOf(r harvest.Resource, id string) Node {
	n := Node{IDs: []string{id}}
	if r.Address != nil {
		n.Type = r.Address.Type
	}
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
			n.Refs = append(n.Refs, Ref{key, value})
		}
	}
	return n
}

// referenceAttribute reports whether a listed attribute named key may hold
// the name of another resource, as the listers name them (vpc_id,
// target_group_arn, resource_group_name), which leaves out the flags and
// settings they record besides. Whether it does for a resource of a given
// type is for Ref.fits to say.
func referenceAttribute(key string) bool {
	_, _, ok := splitReference(key)
	return ok
}

// splitReference splits an attribute named like a reference into what it
// names (vpc, target_group) and how (_id, _arn or _name).
func splitReference(key string) (stem, suffix string, ok bool) {
	for _, suffix := range []string{"_id", "_arn", "_name"} {
		if stem, found := strings.CutSuffix(key, suffix); found && stem != "" {
			return stem, suffix, true
		}
	}
	return "", "", false
}

// untyped are the stems of attributes that name a resource of any of
// several types, such as an event source mapping's event_source_arn.
var untyped = map[string]bool{
	"target": true, "target_resource": true, "resource": true, "parent": true,
	"member": true, "owner": true, "source": true, "event_source": true, "principal": true,
}

// fits reports whether a resource of type typ may be what the reference
// names. An ARN or a path is a full ID, which no other resource has. A bare
// value, a name above all, is the ID of resources of other types too, so
// the attribute has to name the kind of resource: function_name a
// lambda_function, vpc_id a vpc. An attribute that names no kind (see
// untyped) fits any type by an ID, but not by a name; one that names none
// we know fits none.
func (ref Ref) fits(typ string) bool {
	if typ == "" || strings.HasPrefix(ref.Value, "arn:") || strings.HasPrefix(ref.Value, "/") {
		return true
	}
	stem, suffix, ok := splitReference(ref.Attr)
	if !ok {
		return false
	}
	if untyped[stem] {
		return suffix != "_name"
	}
	// The type without its provider, aws_lb_target_group: lb_target_group.
	_, kind, _ := strings.Cut(typ, "_")
	return kind == stem || strings.HasSuffix(kind, "_"+stem)
}

// Dependencies returns the indexes of the nodes of left that those of
// chosen refer to, directly or through each other, in the order it finds
// them, at most limit; more says it stopped there, with more to add. A
// node refers to another if one of its Refs is one of the other's IDs or
// starts with one and a slash, and fits its type (see Ref.fits), or one of its Inside IDs starts with one
// and a slash. Case doesn't count in a value that starts with one of
// foldCase's prefixes (see harvest.Traits.CaseInsensitiveIDs). Nothing here
// asks the cloud: the nodes are what the run listed. Each node is added
// once, so that a cycle ends.
func Dependencies(chosen, left []Node, foldCase []string, limit int) (found []int, more bool) {
	index := newRefIndex(left, foldCase)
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
		for _, j := range index.referred(q.node, q.at) {
			if added[j] {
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
	return found, false
}

// refIndex finds the nodes of a list that another node refers to, by the
// IDs that name them.
type refIndex struct {
	nodes    []Node
	byID     map[string][]int
	foldCase []string
}

// newRefIndex indexes nodes by their IDs.
func newRefIndex(nodes []Node, foldCase []string) *refIndex {
	x := &refIndex{nodes: nodes, byID: map[string][]int{}, foldCase: foldCase}
	for i, n := range nodes {
		for _, id := range n.IDs {
			if id != "" {
				k := foldKey(id, foldCase)
				x.byID[k] = append(x.byID[k], i)
			}
		}
	}
	return x
}

// referred returns the indexes of the nodes that n, which is the node at
// index at (-1 if it isn't one of them), refers to directly (see
// Dependencies), in the order it finds them, a node more than once if
// several of n's values name it.
func (x *refIndex) referred(n Node, at int) []int {
	var found []int
	for _, ref := range n.Refs {
		for _, k := range keysOf(ref.Value, x.foldCase, false) {
			for _, j := range x.byID[k] {
				if j != at && ref.fits(x.nodes[j].Type) {
					found = append(found, j)
				}
			}
		}
	}
	for _, id := range n.Inside {
		for _, k := range keysOf(id, x.foldCase, true) {
			for _, j := range x.byID[k] {
				if j != at {
					found = append(found, j)
				}
			}
		}
	}
	return found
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
