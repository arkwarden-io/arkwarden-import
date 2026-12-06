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
		type key struct {
			k   string
			ref *Ref // what it came from, nil for an Inside ID
		}
		var keys []key
		for _, ref := range q.node.Refs {
			for _, k := range keysOf(ref.Value, foldCase, false) {
				keys = append(keys, key{k, &ref})
			}
		}
		for _, id := range q.node.Inside {
			for _, k := range keysOf(id, foldCase, true) {
				keys = append(keys, key{k, nil})
			}
		}
		for _, k := range keys {
			for _, j := range index[k.k] {
				if j == q.at || added[j] || (k.ref != nil && !k.ref.fits(left[j].Type)) {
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
