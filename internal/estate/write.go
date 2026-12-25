// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/report/mdtext"
)

// The formats a report is written in.
const (
	FormatMarkdown = "markdown"
	FormatJSON     = "json"
)

// Formats are the formats, for a flag's help.
var Formats = []string{FormatMarkdown, FormatJSON}

// Write writes the report in format.
func (r *Report) Write(w io.Writer, format string) error {
	switch format {
	case FormatMarkdown:
		_, err := io.WriteString(w, r.Markdown())
		return err
	case FormatJSON:
		content, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		_, err = w.Write(append(content, '\n'))
		return err
	}
	return fmt.Errorf("unknown --format %q: use %s", format, strings.Join(Formats, " or "))
}

// percentText is a coverage for people: 62.5%, or "none" where there was
// nothing to count.
func percentText(p *float64) string {
	if p == nil {
		return "none"
	}
	return strconv.FormatFloat(*p, 'f', -1, 64) + "%"
}

// unlistedText is the number of types a listing left out for a table, or a
// dash where the listing can't say.
func unlistedText(l Listing) string {
	if l.UnlistedTypes == nil {
		return "-"
	}
	return strconv.Itoa(*l.UnlistedTypes)
}

// Markdown renders the report for people. Names, IDs and scopes come from
// the cloud, so they go through mdtext.
func (r *Report) Markdown() string {
	var b strings.Builder
	t := r.Totals
	b.WriteString("# Unmanaged estate\n\n")
	if t.Listed == 0 {
		b.WriteString("No resources were listed.\n")
		return b.String()
	}
	fmt.Fprintf(&b, "Discover listed %s: Terraform manages %d, another tool manages %d, and nothing manages %d (coverage %s).", plural(t.Listed, "resource"), t.Managed, t.OtherIaC, t.Unmanaged, percentText(t.CoveragePercent))
	if t.CloudManaged > 0 || t.Excluded > 0 {
		fmt.Fprintf(&b, " The cloud manages %d itself and the selection file leaves %d out by hand: neither counts.", t.CloudManaged, t.Excluded)
	}
	if t.OtherTeam > 0 {
		fmt.Fprintf(&b, " Other teams own %d, which don't count either.", t.OtherTeam)
	}
	if t.OwnerUnclear > 0 {
		fmt.Fprintf(&b, " The owner is unclear for %d of those nothing manages: someone has to decide.", t.OwnerUnclear)
	}
	b.WriteString("\n")
	if partial := r.partialScopes(); partial > 0 {
		fmt.Fprintf(&b, "\nNot every scope was listed in full: the listing of %d of %d is partial or can't be told, so what is missing from it is missing from these counts.\n", partial, len(r.Scopes))
	}

	b.WriteString("\n## Scopes\n\n")
	b.WriteString("| Scope | Listed | Managed | Other IaC | Unmanaged | Cloud-managed | Left out | Coverage | Listing | Unlisted types |\n|---|---|---|---|---|---|---|---|---|---|\n")
	for _, s := range r.Scopes {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %s | %s | %s |\n", mdtext.Cell(mdtext.Code(scopeText(s.Scope))),
			s.Listed, s.Managed, s.OtherIaC, s.Unmanaged, s.CloudManaged, s.Excluded, percentText(s.CoveragePercent), s.Listing.Status, unlistedText(s.Listing))
	}

	if t.Unmanaged > 0 {
		c := r.UnmanagedByTier
		b.WriteString("\n## Unmanaged by tier\n\n| Critical | High | Medium | Low |\n|---|---|---|---|\n")
		fmt.Fprintf(&b, "| %d | %d | %d | %d |\n", c.Critical, c.High, c.Medium, c.Low)

		b.WriteString("\n## Unmanaged by type\n\n| Type | Tier | Unmanaged |\n|---|---|---|\n")
		for _, c := range r.UnmanagedByType {
			fmt.Fprintf(&b, "| %s | %s | %d |\n", mdtext.Cell(mdtext.Code(c.Type)), c.Tier, c.Unmanaged)
		}

		b.WriteString("\n## Ranking\n\n")
		switch {
		case len(r.Ranking) < t.Unmanaged:
			fmt.Fprintf(&b, "The %d highest of the %s, by score and kind, each scope in turn, then type and ID.\n\n", len(r.Ranking), plural(t.Unmanaged, "unmanaged resource"))
		case t.Unmanaged == 1:
			b.WriteString("The one unmanaged resource.\n\n")
		default:
			fmt.Fprintf(&b, "All %d unmanaged resources, by score and kind, each scope in turn, then type and ID.\n\n", t.Unmanaged)
		}
		b.WriteString("| # | Tier | Score | Type | Name | ID | Scope | Why |\n|---|---|---|---|---|---|---|---|\n")
		for _, x := range r.Ranking {
			name := ""
			if x.Name != "" {
				name = mdtext.Cell(mdtext.Code(x.Name))
			}
			fmt.Fprintf(&b, "| %d | %s | %d | %s | %s | %s | %s | %s |\n", x.Rank, x.Tier, x.Score, mdtext.Cell(mdtext.Code(x.Type)), name,
				mdtext.Cell(mdtext.Code(x.ID)), mdtext.Cell(mdtext.Code(scopeText(x.Scope))), mdtext.Cell(mdtext.Code(strings.Join(x.Reasons, " "))))
		}
	}

	b.WriteString("\n## How to read this\n\n")
	b.WriteString("- Coverage is what Terraform manages of what Terraform, another tool or nobody manages. What the cloud manages itself, such as a default VPC, and what the selection file leaves out by hand, are not counted.\n")
	b.WriteString("- A resource ranks by its type, in this order: access, keys, networking that decides who can reach what, secrets, data, what runs code, queues and topics, other networking, audit trails and security services, logs and alarms, DNS, the rest. Within one of those it takes each scope in turn, so that a short ranking is not all of one cloud or account. Nothing about the resource's own settings is read.\n")
	b.WriteString("- Only types the listing covers are here. \"Unlisted types\" counts the catalogue's types that the listing of a scope did not cover in full, so a high coverage of a partly listed scope is a guess.\n")
	return b.String()
}

// plural returns n of noun, with an s unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

// partialScopes counts the scopes whose listing wasn't complete.
func (r *Report) partialScopes() int {
	n := 0
	for _, s := range r.Scopes {
		if s.Listing.Status != ListingComplete {
			n++
		}
	}
	return n
}

// scopeText is a scope for a table: a resource without one, as in a selection
// file an earlier release wrote, is in none.
func scopeText(scope string) string {
	if scope == "" {
		return "(no scope)"
	}
	return scope
}
