// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"fmt"
	"sort"
	"strings"
)

// maxSuggestions is how many names a "did you mean" lists.
const maxSuggestions = 5

// nearest returns up to maxSuggestions of candidates that name may be a
// misspelling or an abbreviation of, nearest first: those that start with
// it, then those that contain it, then those a few edits away.
func nearest(name string, candidates []string) []string {
	orig, name := name, strings.ToLower(name)
	type scored struct {
		name  string
		class int
		dist  int
	}
	var found []scored
	for _, c := range candidates {
		lower := strings.ToLower(c)
		switch {
		case c == orig:
			continue
		case lower == name:
			found = append(found, scored{c, 0, 0})
		case name != "" && strings.HasPrefix(lower, name):
			found = append(found, scored{c, 0, len(lower) - len(name)})
		case name != "" && strings.Contains(lower, name):
			found = append(found, scored{c, 1, len(lower) - len(name)})
		default:
			if d := editDistance(name, lower); d <= max(2, len(name)/3) {
				found = append(found, scored{c, 2, d})
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if a.class != b.class {
			return a.class < b.class
		}
		if a.dist != b.dist {
			return a.dist < b.dist
		}
		return a.name < b.name
	})
	if len(found) > maxSuggestions {
		found = found[:maxSuggestions]
	}
	names := make([]string, len(found))
	for i, f := range found {
		names[i] = f.name
	}
	return names
}

// didYouMean returns " (did you mean a, b?)" for the names nearest to name
// among candidates, or "" if none is near.
func didYouMean(name string, candidates []string) string {
	near := nearest(name, candidates)
	if len(near) == 0 {
		return ""
	}
	return fmt.Sprintf(" (did you mean %s?)", strings.Join(near, ", "))
}

// editDistance is the Levenshtein distance between a and b.
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
