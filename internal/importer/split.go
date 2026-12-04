// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"maps"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// DefaultSplitThreshold is how many resources a root of the default layout
// may have before the import splits it by service (see Options.SplitThreshold).
// Terraform plans a root as one graph, and the engine plans a root again
// for every tidy step and module move, so the time to generate a root
// grows faster than its size: in the scale tests, 2,500 resources took 21
// minutes in two roots and 12 in seven. At 1,000 a split was still slower
// (681 s in seven roots against 616 s in two), so the default sits above that.
const DefaultSplitThreshold = 1500

// splitDirs returns dirOf, but with each root of the default layout that
// has more than options.SplitThreshold of the resources of byService put
// in a root for each service, under the root's directory, where the
// layout {out}/{provider}/{account}/{region}/{service}/ would have put
// them, and the roots it split for the report. A layout of the command's
// own, one with the configuration file's environments (whose roots merge
// by stack), and a threshold of 0 are never split.
func splitDirs(options Options, layout callLayout, provider harvest.Provider, scope string, byService map[string][]harvest.Resource, dirOf func(string, harvest.Resource) string, envOf func(harvest.Resource) string) (func(string, harvest.Resource) string, []report.SplitRoot) {
	if options.SplitThreshold <= 0 || (options.Layout != "" && options.Layout != DefaultLayout) || len(layout.envNames) > 0 {
		return dirOf, nil
	}
	counts := map[string]int{}
	for service, resources := range byService {
		for _, r := range resources {
			counts[dirOf(service, r)]++
		}
	}
	large := map[string]bool{}
	for dir, n := range counts {
		if n > options.SplitThreshold {
			large[dir] = true
		}
	}
	if len(large) == 0 {
		return dirOf, nil
	}
	byServiceDir := layoutDirs(strings.TrimSuffix(layout.root, "/")+"/{service}/", options.Out, providerDir(provider), envOf)
	split := func(service string, r harvest.Resource) string {
		if dir := dirOf(service, r); !large[dir] {
			return dir
		}
		return byServiceDir(service, r)
	}
	roots := map[string][]string{}
	for service, resources := range byService {
		for _, r := range resources {
			if dir := dirOf(service, r); large[dir] {
				roots[dir] = appendNew(roots[dir], []string{relativePath(options.Out, byServiceDir(service, r))})
			}
		}
	}
	var splits []report.SplitRoot
	for _, dir := range slices.Sorted(maps.Keys(large)) {
		slices.Sort(roots[dir])
		s := report.SplitRoot{Path: relativePath(options.Out, dir), Resources: counts[dir], Threshold: options.SplitThreshold, Roots: roots[dir], Scope: scope}
		splits = append(splits, s)
		logging.Infof("%s: %d resources, more than --split-threshold=%d, so they go in %d roots, one for each service (--split-threshold=0 keeps one root)", s.Path, s.Resources, s.Threshold, len(s.Roots))
	}
	return split, splits
}
