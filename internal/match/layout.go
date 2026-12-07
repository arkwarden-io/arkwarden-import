// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package match

import (
	"fmt"
	"strings"
)

const (
	// mainFile is the file a single-file layout puts every resource in.
	mainFile = "main.tf"
	// minResources is how many resources a root needs to show a layout or
	// a labelling.
	minResources = 3
	// minLabels is how many labels it takes to say how they are written.
	minLabels = 5
)

// dirLayout is how one root spreads its resources over files.
type dirLayout struct {
	resources int
	inMain    int
	// named counts the resources in files named after their type, with
	// those files by name, and how many of them keep the provider's prefix.
	named    int
	files    map[string]bool
	prefixed int
}

// kind classifies a root: its resources all in main.tf, a file for each
// type, or neither.
func (l dirLayout) kind() Layout {
	switch {
	case l.inMain*10 >= l.resources*9:
		return LayoutSingle
	case l.named*10 >= l.resources*8 && len(l.files) >= 2:
		return LayoutPerType
	}
	return LayoutNone
}

// readLayout settles the repository's layout from its roots that have
// enough resources to show one: the one more than half of them follow.
func (m *Match) readLayout(roots []*dirData) {
	kinds := counts{}
	prefixed, bare := 0, 0
	classified := 0
	for _, d := range roots {
		if len(d.resources) < minResources {
			continue
		}
		l := dirLayout{resources: len(d.resources), files: map[string]bool{}}
		for _, r := range d.resources {
			base := strings.TrimSuffix(r.file, ".tf")
			switch {
			case r.file == mainFile:
				l.inMain++
			case base == r.typ:
				l.named++
				l.files[r.file] = true
				l.prefixed++
			case base == withoutPrefix(r.typ):
				l.named++
				l.files[r.file] = true
			}
		}
		classified++
		kind := l.kind()
		kinds[string(kind)]++
		if kind == LayoutPerType {
			prefixed += l.prefixed
			bare += l.named - l.prefixed
		}
	}
	if classified == 0 {
		m.layoutDetail = fmt.Sprintf("none of the repository's roots has %d resources to show a layout; kept a file for each service", minResources)
		return
	}
	winner, ok := kinds.majority()
	switch Layout(winner) {
	case LayoutSingle:
		m.layout = LayoutSingle
		m.layoutDetail = fmt.Sprintf("every resource in main.tf, as %d of the repository's %d roots with %d or more resources have it", kinds[winner], classified, minResources)
	case LayoutPerType:
		if prefixed == bare {
			m.layoutDetail = "the repository has a file for each resource type, but names them with and without the provider's prefix alike; kept a file for each service"
			return
		}
		m.layout = LayoutPerType
		m.perTypePrefixed = prefixed > bare
		example := "s3_bucket.tf"
		if m.perTypePrefixed {
			example = "aws_s3_bucket.tf"
		}
		m.layoutDetail = fmt.Sprintf("a file for each resource type named after it, such as %s, as %d of the repository's %d roots with %d or more resources do", example, kinds[winner], classified, minResources)
	default:
		if !ok {
			m.layoutDetail = "the repository's roots lay their resources out in different ways; kept a file for each service"
		} else {
			m.layoutDetail = "the repository groups its resources by concern in files of its own names; kept a file for each service, which groups them by service"
		}
	}
}

// withoutPrefix returns a resource type without its provider, such as
// s3_bucket for aws_s3_bucket.
func withoutPrefix(typ string) string {
	_, rest, ok := strings.Cut(typ, "_")
	if !ok {
		return typ
	}
	return rest
}

// FileOf returns the file of a root, such as main.tf or s3_bucket.tf, that
// the resources of type typ go in as the repository lays its own out, or
// def where it has no layout the importer follows, or the file it would
// name is one a root keeps something else in (reserved).
func (m *Match) FileOf(typ, def string, reserved func(string) bool) string {
	if m == nil {
		return def
	}
	m.layoutOnce.Do(func() {
		m.record(AspectLayout, m.layout != LayoutNone, "%s", m.layoutDetail)
	})
	switch m.layout {
	case LayoutSingle:
		return mainFile
	case LayoutPerType:
		name := withoutPrefix(typ)
		if m.perTypePrefixed {
			name = typ
		}
		if name += ".tf"; !reserved(name) {
			return name
		}
	}
	return def
}

// readLabels settles what the repository labels the only resource of a
// type, and whether its labels are snake_case.
func (m *Match) readLabels(roots []*dirData) {
	sole := counts{}
	total, kebab, camel, all := 0, 0, 0, 0
	for _, d := range roots {
		perType := counts{}
		for _, r := range d.resources {
			perType[r.typ]++
			all++
			switch {
			case strings.Contains(r.label, "-"):
				kebab++
			case r.label != strings.ToLower(r.label):
				camel++
			}
		}
		for _, r := range d.resources {
			if perType[r.typ] == 1 {
				sole[r.label]++
				total++
			}
		}
	}
	m.labelCount = all
	switch {
	case all < minLabels:
	case 2*kebab > all:
		m.labelStyle = "kebab-case"
	case 2*camel > all:
		m.labelStyle = "camelCase"
	}
	if total < minResources {
		m.soleDetail = fmt.Sprintf("the repository has fewer than %d resources that are the only one of their type in a root, to show how it labels them; kept main", minResources)
		return
	}
	label, ok := sole.majority()
	switch {
	case !ok:
		m.soleDetail = fmt.Sprintf("the repository labels the only resource of a type in several ways (%s); kept main", sole.list())
	case label == "main" || label == "this":
		m.soleLabel = label
		m.soleDetail = fmt.Sprintf("the only resource of a type is labelled %s, as in %d of the repository's %d", label, sole[label], total)
	default:
		m.soleDetail = fmt.Sprintf("the repository labels the only resource of a type %q (%d of %d); the importer writes main or this, so kept main", label, sole[label], total)
	}
}

// SoleLabel returns what the repository labels the only resource of a type
// in a root, this or main, or "" where it has no such habit or one the
// importer can't follow.
func (m *Match) SoleLabel() string {
	if m == nil {
		return ""
	}
	m.labelOnce.Do(func() {
		m.record(AspectLabels, m.soleLabel != "", "%s", m.soleDetail)
		switch {
		case m.labelStyle != "":
			m.record(AspectLabels, false, "the repository's labels are %s; the importer writes snake_case, which Terraform and the names in the cloud both take", m.labelStyle)
		case m.labelCount >= minLabels:
			m.record(AspectLabels, true, "labels are snake_case, as the repository's are")
		}
	})
	return m.soleLabel
}
