// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package match reads an existing Terraform repository, locally, and says
// how its team writes Terraform: the Terraform and provider versions its
// roots require, how it spreads resources over files, what it labels the
// only resource of a type, and which registry modules it calls at which
// versions. The importer applies each only where that keeps the output
// what it promises (see the output standards in the engine), and records,
// for the report, what it matched and what it kept as it was, with why.
//
// Reading is of .tf files only, as text: nothing is evaluated, fetched or
// run, and no .tfvars, .tfstate or .tf.json file is opened, as they can
// hold secrets. Anything the repository doesn't settle, such as two roots
// that require different versions, leaves the importer's own behaviour.
package match

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Layout is how a repository spreads the resources of a root over files.
type Layout string

const (
	// LayoutNone is no pattern the importer follows: it keeps a file for
	// each service.
	LayoutNone Layout = ""
	// LayoutSingle is every resource in main.tf.
	LayoutSingle Layout = "single"
	// LayoutPerType is a file for each resource type, named after it.
	LayoutPerType Layout = "per-type"
)

// Aspects of a finding, as the report names them.
const (
	AspectRequiredVersion = "required_version"
	AspectProvider        = "provider"
	AspectLayout          = "layout"
	AspectLabels          = "labels"
	AspectModule          = "module"
	// AspectFiles is the files of the repository that weren't read.
	AspectFiles = "files"
)

// Finding is one thing the importer matched to the repository, or kept as
// it was.
type Finding struct {
	Aspect  string
	Matched bool
	// Detail says what the repository has and what the output has.
	Detail string
}

// Match is what an existing repository says of how its team writes
// Terraform, and the findings of what the importer took from it. Its
// methods are safe to call from several goroutines, and from a nil Match,
// which matches nothing.
type Match struct {
	// Dir is the repository's directory, as given.
	Dir string

	roots int
	// required, providers and modules count each constraint the roots have.
	required  counts
	providers map[string]counts
	modules   map[string]counts

	layout       Layout
	layoutDetail string
	// perTypePrefixed says the per-type files keep the provider's prefix
	// (aws_s3_bucket.tf), rather than leave it out (s3_bucket.tf).
	perTypePrefixed bool

	// soleLabel is what the repository labels the only resource of a type
	// ("" for no pattern), with soleDetail saying how clear it is.
	soleLabel  string
	soleDetail string
	// labelStyle is "" when the labels are snake_case, or the other style
	// most use.
	labelStyle string
	labelCount int

	mu         sync.Mutex
	findings   []Finding
	seen       map[Finding]bool
	layoutOnce sync.Once
	labelOnce  sync.Once
}

// Read reads the Terraform repository in dir. It fails when dir isn't a
// directory or has no .tf files.
func Read(dir string) (*Match, error) {
	dirs, skipped, err := scan(dir)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("%s %w", dir, errNoTerraform)
	}
	m := &Match{Dir: dir, providers: map[string]counts{}, modules: map[string]counts{}, seen: map[Finding]bool{}}
	rootDirs := roots(dirs)
	m.roots = len(rootDirs)
	m.required = counts{}
	for _, d := range rootDirs {
		for _, v := range d.required {
			m.required[v]++
		}
		for _, p := range d.providers {
			if m.providers[p.source] == nil {
				m.providers[p.source] = counts{}
			}
			m.providers[p.source][p.version]++
		}
		for _, c := range d.modules {
			if m.modules[c.source] == nil {
				m.modules[c.source] = counts{}
			}
			m.modules[c.source][c.version]++
		}
	}
	for _, s := range skipped {
		m.record(AspectFiles, false, "%s", s)
	}
	m.readLayout(rootDirs)
	m.readLabels(rootDirs)
	return m, nil
}

// counts counts values.
type counts map[string]int

// majority returns the value more than half of the count has, and false
// when none does: two roots that disagree settle nothing.
func (c counts) majority() (string, bool) {
	total, top, best := 0, 0, ""
	for _, v := range sortedKeys(c) {
		total += c[v]
		if c[v] > top {
			top, best = c[v], v
		}
	}
	return best, total > 0 && 2*top > total
}

// list returns the values with their counts, most used first, for a
// message.
func (c counts) list() string {
	keys := sortedKeys(c)
	sort.SliceStable(keys, func(i, j int) bool { return c[keys[i]] > c[keys[j]] })
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%q (%d)", k, c[k])
	}
	return strings.Join(parts, ", ")
}

// sortedKeys returns c's keys in order.
func sortedKeys(c counts) []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// record adds a finding, once.
func (m *Match) record(aspect string, matched bool, format string, args ...any) {
	f := Finding{Aspect: aspect, Matched: matched, Detail: fmt.Sprintf(format, args...)}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.seen[f] {
		return
	}
	m.seen[f] = true
	m.findings = append(m.findings, f)
}

// Findings returns what the importer matched and what it kept as it was,
// in the order the aspects are above, each by its detail, so that the
// report doesn't depend on the order goroutines found them in.
func (m *Match) Findings() (matched, unmatched []Finding) {
	if m == nil {
		return nil, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	all := append([]Finding(nil), m.findings...)
	order := []string{AspectRequiredVersion, AspectProvider, AspectModule, AspectLayout, AspectLabels, AspectFiles}
	rank := func(f Finding) int {
		for i, a := range order {
			if a == f.Aspect {
				return i
			}
		}
		return len(order)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if ri, rj := rank(all[i]), rank(all[j]); ri != rj {
			return ri < rj
		}
		return all[i].Detail < all[j].Detail
	})
	for _, f := range all {
		if f.Matched {
			matched = append(matched, f)
		} else {
			unmatched = append(unmatched, f)
		}
	}
	return matched, unmatched
}
