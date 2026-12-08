// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/internal/report/mdtext"
)

// Names is what the report finds of the cloud names of what the import
// brought in: the resources whose name the vendor's published rule would
// refuse today, and, where the selection file sets a naming convention,
// those whose name is off it. It is an inventory, nothing more: the import
// renames nothing, and the Terraform it generates is the same. A resource's
// name is read from the plan of the verification gate, which an import
// already runs, so judging asks the cloud for nothing. Refactor checks the
// names of new resources.
type Names struct {
	// Pattern and Presets are the team's convention as the selection file
	// has it, if it sets one: the convention counts and OffConvention are
	// then about it.
	Pattern string   `json:"pattern,omitempty"`
	Presets []string `json:"presets,omitempty"`
	// Clouds count, for each cloud with imported resources, how many of
	// their names could be judged and how many couldn't.
	Clouds []NameCloud `json:"clouds"`
	// Invalid are the imported resources whose name the vendor's rule for
	// its type would refuse.
	Invalid []InvalidName `json:"invalid"`
	// OffConvention are the imported resources whose name is off the
	// team's convention.
	OffConvention []OffConventionName `json:"off_convention"`
}

// NameCloud counts the names of the imported resources of one cloud's
// types (azurerm_, google_ or aws_): Judged were checked against the
// vendor's rule for their type, NotJudged were not, because the vendor
// publishes no rule that can be checked for the type (an AWS resource named
// by its Name tag, a rule stated only in words), the plan didn't show the
// name, or the resource is exempt. ConventionJudged and ConventionNotJudged
// are the same for the team's convention, 0 without one.
type NameCloud struct {
	Cloud               string `json:"cloud"`
	Imported            int    `json:"imported"`
	Judged              int    `json:"judged"`
	NotJudged           int    `json:"not_judged"`
	ConventionJudged    int    `json:"convention_judged"`
	ConventionNotJudged int    `json:"convention_not_judged"`
}

// InvalidName is an imported resource whose name breaks the vendor's rule:
// the root it is in (relative to the output directory, with forward
// slashes), its address there, type and import ID, where it was listed
// (Scope), its name, and why the cloud would refuse it.
type InvalidName struct {
	Root    string   `json:"root"`
	Address string   `json:"address"`
	Type    string   `json:"type"`
	ID      string   `json:"id"`
	Scope   string   `json:"scope,omitempty"`
	Name    string   `json:"name"`
	Reasons []string `json:"reasons"`
}

// OffConventionName is an imported resource whose name is off the team's
// convention, and what the name should look like.
type OffConventionName struct {
	Root    string `json:"root"`
	Address string `json:"address"`
	Type    string `json:"type"`
	ID      string `json:"id"`
	Scope   string `json:"scope,omitempty"`
	Name    string `json:"name"`
	Problem string `json:"problem"`
}

// maxReportedName is the longest name the report quotes: a name is text
// from the cloud.
const maxReportedName = 256

// namedResource is an imported resource of a cloud whose names are judged,
// with the name the plan showed, if it did.
type namedResource struct {
	root, scope, address, typ, id string
	named                         *nomenclature.Named
}

// SetNaming records the team's naming convention, which Finish judges the
// names of what was imported by besides the vendors' rules; nil for none.
func (r *Report) SetNaming(p *nomenclature.Policy) {
	r.naming = p
}

// addNames records the resources of result, the root at path's, that the
// names are judged for. Their names are the plan's, by the address each
// has in the root.
func (r *Report) addNames(path, scope string, imported []Resource, result *engine.Result) {
	for _, res := range imported {
		typ := engine.AddressType(res.Address)
		if nomenclature.CloudOf(typ) == "" {
			continue
		}
		n := namedResource{root: path, scope: scope, address: res.Address, typ: typ, id: res.ID}
		if named, ok := result.Names[res.Address]; ok {
			n.named = &named
		}
		r.named = append(r.named, n)
	}
}

// judgeNames sets Names from the imported resources recorded: the counts,
// and the names that break the vendor's rule or the team's convention.
func (r *Report) judgeNames() {
	names := &Names{Clouds: []NameCloud{}, Invalid: []InvalidName{}, OffConvention: []OffConventionName{}}
	if r.naming.HasConvention() {
		names.Pattern = r.naming.Pattern
		names.Presets = r.naming.Presets()
		if len(names.Presets) > 0 && names.Pattern != "" {
			// The pattern wins: the presets say nothing then.
			names.Presets = nil
		}
	}
	// A root generated again by a later call is the same resource once.
	type key struct{ root, address string }
	seen := map[key]bool{}
	byCloud := map[string]*NameCloud{}
	for _, n := range r.named {
		k := key{n.root, n.address}
		if seen[k] {
			continue
		}
		seen[k] = true
		cloud := nomenclature.CloudOf(n.typ)
		c := byCloud[cloud]
		if c == nil {
			c = &NameCloud{Cloud: cloud}
			byCloud[cloud] = c
		}
		c.Imported++
		exempt := r.naming.Exempts(n.address)
		if exempt || n.named == nil {
			c.NotJudged++
			if r.naming.HasConvention() {
				c.ConventionNotJudged++
			}
			continue
		}
		name := shortName(n.named.Name)
		if judged, reasons := nomenclature.Invalid(n.typ, n.named.Name); !judged {
			c.NotJudged++
		} else {
			c.Judged++
			if len(reasons) > 0 {
				names.Invalid = append(names.Invalid, InvalidName{Root: n.root, Address: n.address, Type: n.typ, ID: n.id, Scope: n.scope, Name: name, Reasons: reasons})
			}
		}
		if !r.naming.HasConvention() {
			continue
		}
		if judged, problem := r.naming.OffConvention(n.typ, *n.named); !judged {
			c.ConventionNotJudged++
		} else {
			c.ConventionJudged++
			if problem != "" {
				names.OffConvention = append(names.OffConvention, OffConventionName{Root: n.root, Address: n.address, Type: n.typ, ID: n.id, Scope: n.scope, Name: name, Problem: problem})
			}
		}
	}
	for _, cloud := range []string{"azure", "google", "aws"} {
		if c := byCloud[cloud]; c != nil {
			names.Clouds = append(names.Clouds, *c)
		}
	}
	sort.Slice(names.Invalid, func(i, j int) bool {
		a, b := names.Invalid[i], names.Invalid[j]
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		return a.Address < b.Address
	})
	sort.Slice(names.OffConvention, func(i, j int) bool {
		a, b := names.OffConvention[i], names.OffConvention[j]
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		return a.Address < b.Address
	})
	r.Names = names
}

// shortName returns name as the report quotes it.
func shortName(name string) string {
	if runes := []rune(name); len(runes) > maxReportedName {
		return string(runes[:maxReportedName]) + "…"
	}
	return name
}

// namesMarkdown writes the section of names the vendor's rule would refuse
// or that are off the team's convention, with the counts of what was
// judged; nothing where there are none, up to maxMarkdownFindings lines,
// saying how many it leaves out.
func (r *Report) namesMarkdown(b *strings.Builder) {
	n := r.Names
	if n == nil || len(n.Invalid)+len(n.OffConvention) == 0 {
		return
	}
	b.WriteString("\n## Names\n\nThe cloud names (not the Terraform labels) of the resources the import brought in, judged from the plan its gate ran: nothing is renamed, and the generated Terraform is the same. Renaming a cloud resource usually replaces it, so this is an inventory; ArkWarden Refactor checks the names of new resources.\n\n")
	convention := n.Pattern != "" || len(n.Presets) > 0
	if convention {
		b.WriteString("| Cloud | Imported | Judged by the vendor's rule | Not judged | Judged by your convention | Not judged |\n|---|---|---|---|---|---|\n")
	} else {
		b.WriteString("| Cloud | Imported | Judged by the vendor's rule | Not judged |\n|---|---|---|---|\n")
	}
	for _, c := range n.Clouds {
		fmt.Fprintf(b, "| %s | %d | %d | %d |", c.Cloud, c.Imported, c.Judged, c.NotJudged)
		if convention {
			fmt.Fprintf(b, " %d | %d |", c.ConventionJudged, c.ConventionNotJudged)
		}
		b.WriteString("\n")
	}
	b.WriteString("\nA name is not judged where the vendor publishes no rule for the type that can be checked, such as an AWS resource named by its `Name` tag, where the plan didn't show it, or where the resource is in `naming.exempt`.\n")
	left := maxMarkdownFindings
	if len(n.Invalid) > 0 {
		b.WriteString("\n### The vendor's rule would refuse these\n\nThe cloud refuses names like these when it creates a resource, or accepted them under older rules (a legacy S3 bucket), in which case renaming the resource replaces it.\n\n")
		for _, v := range n.Invalid[:min(left, len(n.Invalid))] {
			fmt.Fprintf(b, "- %s in %s (%s): %s: %s\n", mdtext.Code(v.Address), mdtext.Code(v.Root), mdtext.Code(v.ID), mdtext.Code(v.Name), mdtext.Prose(strings.Join(v.Reasons, "; ")))
		}
		left -= min(left, len(n.Invalid))
		if more := len(n.Invalid) - min(len(n.Invalid), maxMarkdownFindings); more > 0 {
			fmt.Fprintf(b, "\n%d more names aren't listed here: `report.json` has them all.\n", more)
		}
	}
	if len(n.OffConvention) > 0 {
		b.WriteString("\n### Off your naming convention\n\n")
		for _, v := range n.OffConvention[:min(left, len(n.OffConvention))] {
			fmt.Fprintf(b, "- %s in %s (%s): %s %s\n", mdtext.Code(v.Address), mdtext.Code(v.Root), mdtext.Code(v.ID), mdtext.Code(v.Name), mdtext.Prose(v.Problem))
		}
		if more := len(n.OffConvention) - min(left, len(n.OffConvention)); more > 0 {
			fmt.Fprintf(b, "\n%d more names aren't listed here: `report.json` has them all.\n", more)
		}
	}
}
