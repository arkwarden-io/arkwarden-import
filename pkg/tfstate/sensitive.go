// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"encoding/json"
	"slices"
)

// tagAttributes are the attributes Instance.Tags is read from.
var tagAttributes = []string{"labels", "tags", "tags_all"}

// sensitiveTags is what a resource instance's sensitive_attributes say of
// its tag attributes (see tagAttributes): which keys Terraform marks
// sensitive, and whether it marks a whole attribute. It is decoded
// leniently, as the state's other fields are: anything that is not a path
// of steps Terraform writes is left out, rather than failing the state.
//
// Terraform and OpenTofu write sensitive_attributes as an array of paths, a
// path being an array of steps: {"type": "get_attr", "value": "tags"} for an
// attribute, and {"type": "index", "value": {"value": "Secret", "type":
// "string"}} for a key of a map. Of the paths, only those into a tag
// attribute are kept; the others are dropped as they are read.
type sensitiveTags struct {
	// whole is set when a whole tag attribute is marked.
	whole bool
	// keys are the keys marked in a tag attribute.
	keys map[string]struct{}
}

// pathStep is one step of a path in sensitive_attributes, as Terraform
// writes it.
type pathStep struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value"`
}

// UnmarshalJSON reads the paths of sensitive_attributes, keeping those into
// a tag attribute. It never fails.
func (s *sensitiveTags) UnmarshalJSON(b []byte) error {
	var paths []json.RawMessage
	_ = json.Unmarshal(b, &paths) // not an array: no paths
	for _, raw := range paths {
		var steps []pathStep
		if json.Unmarshal(raw, &steps) != nil || len(steps) == 0 {
			continue
		}
		attr, ok := stepName(steps[0])
		if !ok || steps[0].Type != "get_attr" || !slices.Contains(tagAttributes, attr) {
			continue
		}
		if len(steps) == 1 {
			s.whole = true
			continue
		}
		// A key of a map is an index step; a map that Terraform types as an
		// object, rather than a map of strings, has it as an attribute.
		if key, ok := stepKey(steps[1]); ok {
			if s.keys == nil {
				s.keys = map[string]struct{}{}
			}
			s.keys[key] = struct{}{}
		}
	}
	return nil
}

// stepName returns the attribute name of a get_attr step.
func stepName(step pathStep) (string, bool) {
	var name string
	if json.Unmarshal(step.Value, &name) != nil {
		return "", false
	}
	return name, true
}

// stepKey returns the key of a map that an index or get_attr step names.
// Terraform writes an index key as a value with its type, such as
// {"value": "Secret", "type": "string"}.
func stepKey(step pathStep) (string, bool) {
	switch step.Type {
	case "get_attr":
		return stepName(step)
	case "index":
		var key struct {
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(step.Value, &key) != nil {
			return "", false
		}
		var s string
		if json.Unmarshal(key.Value, &s) == nil {
			return s, true
		}
	}
	return "", false
}

// keysFor returns the sorted keys of tags that the sensitive paths mark: the
// keys they name, and every key where a whole tag attribute is marked; nil
// where none is. A named key tags lacks is left out, so a caller counting
// what it drops counts only tags it had.
func (s sensitiveTags) keysFor(tags map[string]string) []string {
	var keys []string
	for k := range tags {
		if _, named := s.keys[k]; named || s.whole {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

// TagSensitive reports whether Terraform marks the tag with the key sensitive
// in the state: that is, whether key is in SensitiveTagKeys. A caller that
// stores or shows tags drops the tag where it is.
func (i Instance) TagSensitive(key string) bool {
	_, found := slices.BinarySearch(i.SensitiveTagKeys, key)
	return found
}
