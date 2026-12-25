// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// SchemaVersion is the version of the JSON document.
const SchemaVersion = 1

// DefaultTop is how many of the ranking the estate command keeps, unless asked
// for another number.
const DefaultTop = 20

// How whole the listing of a scope was (see ScopeSummary.Listing).
const (
	// ListingComplete: the saved inventories show no filter, no narrowing by
	// the provider's settings (--resource-group, --resource-explorer), no
	// failure and every service the provider lists by default.
	ListingComplete = "complete"
	// ListingPartial: they show a filter or a narrowing, a failure, or a
	// service that didn't run, so that some resources may not be in the selection file.
	ListingPartial = "partial"
	// ListingUnknown: there is no saved inventory to say, or no provider to
	// read it with. Treat the counts as of what was listed, not of what is
	// there.
	ListingUnknown = "unknown"
)

// ProviderInfo is what a provider can list, which the saved inventories are
// read against: the CLI makes it from the provider and its catalogue, and a
// test makes one by hand, so that this package imports no provider.
type ProviderInfo struct {
	// Services are the services a run lists by default.
	Services []string
	// ServiceOf names, for each type a service lists, the service (see
	// harvest.Profile.ListedTypes). A catalogue type it lacks is not listed
	// by any.
	ServiceOf map[string]string
	// Types are the catalogue's types.
	Types []string
	// ScopeOf returns the scope the selection file keeps a service's
	// resources in, for the scope of the call that listed them (see
	// harvest.ProviderWithServiceScope); nil: the call's.
	ScopeOf func(service, scope string) string
}

// Options shape a ranking.
type Options struct {
	// Scopes, if there are any, limit the summary and the ranking to the
	// scopes they match, * standing for any text.
	Scopes []string
	// Top is how many of the ranking to keep; 0 keeps all.
	Top int
	// Provider returns what the provider named in a saved inventory can list,
	// nil if it can't say.
	Provider func(name string) *ProviderInfo
}

// Counts count listed resources by who manages them.
type Counts struct {
	Listed int `json:"listed"`
	// Managed: a Terraform or OpenTofu state, a root of the output, or the
	// resource's tags say it is.
	Managed int `json:"managed"`
	// OtherIaC: CloudFormation or another tool manages it.
	OtherIaC int `json:"other_iac"`
	// Unmanaged: nothing says anything manages it. These are what the
	// ranking has.
	Unmanaged int `json:"unmanaged"`
	// CloudManaged: the cloud creates and manages it, such as a default VPC.
	CloudManaged int `json:"cloud_managed"`
	// Excluded: people left it out of the selection file.
	Excluded int `json:"excluded"`
	// CoveragePercent is Managed of Managed, OtherIaC and Unmanaged, to one
	// decimal: what the cloud manages itself, and what people left out, are
	// not unmanaged by neglect, so they are not counted. null where there is
	// nothing to count.
	CoveragePercent *float64 `json:"coverage_percent"`
	// OtherTeam: the ownership section gives it to another team. Neither
	// Excluded nor part of the coverage.
	OtherTeam int `json:"other_team,omitempty"`
	// OwnerUnclear: nobody has said whose it is. They are counted in
	// Unmanaged too, and so in the coverage: someone still has to decide.
	OwnerUnclear int `json:"owner_unclear,omitempty"`
}

// TierCounts count the unmanaged resources of each tier.
type TierCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
}

func (c *TierCounts) add(t Tier) {
	switch t {
	case TierCritical:
		c.Critical++
	case TierHigh:
		c.High++
	case TierMedium:
		c.Medium++
	default:
		c.Low++
	}
}

// Listing says how whole the listing of a scope was.
type Listing struct {
	// Status is ListingComplete, ListingPartial or ListingUnknown.
	Status string `json:"status"`
	// UnlistedTypes is how many of the catalogue's types the listing did not
	// list in full: those no lister lists yet, and those of a service that
	// didn't run, failed, or was narrowed by a filter. Absent where the
	// status is unknown.
	UnlistedTypes *int `json:"unlisted_types,omitempty"`
}

// ScopeSummary is what discover listed in one scope: provider, account and
// region, or subscription or project.
type ScopeSummary struct {
	Scope string `json:"scope"`
	Counts
	UnmanagedByTier TierCounts `json:"unmanaged_by_tier"`
	Listing         Listing    `json:"listing"`
}

// TypeCount counts the unmanaged resources of one type.
type TypeCount struct {
	Type      string `json:"type"`
	Tier      Tier   `json:"tier"`
	Unmanaged int    `json:"unmanaged"`
}

// Ranked is an unmanaged resource and where it ranks.
type Ranked struct {
	Rank  int    `json:"rank"`
	Scope string `json:"scope,omitempty"`
	Type  string `json:"type"`
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Tier  Tier   `json:"tier"`
	Score int    `json:"score"`
	// Reasons are codes, never text: tier:iam says the type is an access
	// resource.
	Reasons []string `json:"reasons"`
	// Team owns it, and TeamHint is the team that what refers to a resource
	// of unclear owner points at (see selection.Resource).
	Team     string `json:"team,omitempty"`
	TeamHint string `json:"team_hint,omitempty"`
	// undecided is a resource of unclear owner the selection file leaves
	// out, which Selection doesn't take.
	undecided bool
}

// Report is the ranked view of what nothing manages.
type Report struct {
	SchemaVersion int `json:"schema_version"`
	// naming is the read selection file's naming convention, for Selection.
	naming *nomenclature.Policy
	// Totals count every scope the view covers.
	Totals          Counts         `json:"totals"`
	UnmanagedByTier TierCounts     `json:"unmanaged_by_tier"`
	Scopes          []ScopeSummary `json:"scopes"`
	// UnmanagedByType counts what the ranking has by type, the most
	// important tier first.
	UnmanagedByType []TypeCount `json:"unmanaged_by_type"`
	// Ranking is the unmanaged resources, the most important first, as many
	// as Options.Top keeps of them; Totals.Unmanaged is how many there are.
	Ranking []Ranked `json:"ranking"`
}

// ownerOf returns what manages the resource of an entry of the selection
// file, one of the report package's Owner constants, "" if nothing says: its
// reason says (see report.OwnerOf), and an entry that has none but is
// excluded was excluded by people.
func ownerOf(e selection.Resource) string {
	owner := e.Owner()
	if owner == "" && !e.Include {
		return report.OwnerSelection
	}
	return owner
}

// percent returns managed of all, to one decimal, nil for none.
func percent(managed, all int) *float64 {
	if all == 0 {
		return nil
	}
	p := math.Round(float64(managed)*1000/float64(all)) / 10
	return &p
}

// add counts a resource whose owner is owner.
func (c *Counts) add(owner string) {
	c.Listed++
	switch owner {
	case report.OwnerCloud:
		c.CloudManaged++
	case report.OwnerSelection:
		c.Excluded++
	case report.OwnerTeam:
		c.OtherTeam++
	case report.OwnerUnclear:
		c.OwnerUnclear++
		c.Unmanaged++
	default:
		switch status, _ := report.StatusOf(owner); status {
		case report.StatusManaged:
			c.Managed++
		case report.StatusOtherIaC:
			c.OtherIaC++
		default:
			c.Unmanaged++
		}
	}
}

// finish sets the coverage.
func (c *Counts) finish() {
	c.CoveragePercent = percent(c.Managed, c.Managed+c.OtherIaC+c.Unmanaged)
}

// Build ranks what in lists. The same input gives the same report.
func Build(in *Input, opts Options) *Report {
	scopes := selection.Patterns(opts.Scopes)
	r := &Report{SchemaVersion: SchemaVersion, naming: in.Naming, Scopes: []ScopeSummary{}, UnmanagedByType: []TypeCount{}, Ranking: []Ranked{}}
	byScope := map[string]*ScopeSummary{}
	byType := map[string]int{}
	var unmanaged []candidate
	for _, e := range in.Entries {
		if !scopes.Matches(e.Scope) {
			continue
		}
		s := byScope[e.Scope]
		if s == nil {
			s = &ScopeSummary{Scope: e.Scope}
			byScope[e.Scope] = s
		}
		owner := ownerOf(e)
		s.add(owner)
		r.Totals.add(owner)
		if owner != "" && owner != report.OwnerUnclear {
			continue
		}
		rating := Rate(e.Type)
		s.UnmanagedByTier.add(rating.Tier)
		r.UnmanagedByTier.add(rating.Tier)
		byType[e.Type]++
		unmanaged = append(unmanaged, candidate{kind: rating.Kind, Ranked: Ranked{
			Scope: e.Scope, Type: e.Type, ID: e.ID, Name: e.Name, Tier: rating.Tier,
			Score: Score(Signals{Tier: rating.Tier}), Reasons: []string{rating.Reason()},
			Team: e.Team, TeamHint: e.TeamHint, undecided: owner == report.OwnerUnclear && !e.Include,
		}})
	}
	r.Totals.finish()
	listings := listingsOf(in.Listings, opts.Provider)
	for _, s := range byScope {
		s.finish()
		s.Listing = listings.of(s.Scope)
		r.Scopes = append(r.Scopes, *s)
	}
	sort.Slice(r.Scopes, func(i, j int) bool { return r.Scopes[i].Scope < r.Scopes[j].Scope })
	for typ, n := range byType {
		r.UnmanagedByType = append(r.UnmanagedByType, TypeCount{Type: typ, Tier: Rate(typ).Tier, Unmanaged: n})
	}
	slices.SortFunc(r.UnmanagedByType, func(a, b TypeCount) int {
		return cmp.Or(
			cmp.Compare(tierOrder(a.Tier), tierOrder(b.Tier)),
			cmp.Compare(b.Unmanaged, a.Unmanaged),
			strings.Compare(a.Type, b.Type),
		)
	})
	ranking := rank(unmanaged)
	if top := opts.Top; top > 0 && len(ranking) > top {
		ranking = ranking[:top]
	}
	if ranking != nil {
		r.Ranking = ranking
	}
	return r
}

// candidate is an unmanaged resource, with the kind of its type, to rank.
type candidate struct {
	Ranked
	kind  Kind
	round int
}

// kindOrder is the position of a kind in Kinds.
func kindOrder(k Kind) int {
	if i := slices.Index(Kinds, k); i >= 0 {
		return i
	}
	return len(Kinds)
}

// rank puts the most important first: by score, then by kind (see Kinds),
// then across the scopes in turn, so that the first of the ranking is not
// all of one cloud or account, then by type, ID and scope. Across the scopes
// in turn: within a score and a kind, the first resource of each scope (by
// type and ID) comes before the second of any, and so on. The scope comes last
// as it is unique for a listed resource, so the same resources always give the
// same ranking. It numbers the ranks from 1.
func rank(unmanaged []candidate) []Ranked {
	byScope := func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(b.Score, a.Score),
			cmp.Compare(kindOrder(a.kind), kindOrder(b.kind)),
			strings.Compare(a.Scope, b.Scope),
			strings.Compare(a.Type, b.Type),
			strings.Compare(a.ID, b.ID),
		)
	}
	slices.SortFunc(unmanaged, byScope)
	for i := range unmanaged {
		if i > 0 && unmanaged[i].Score == unmanaged[i-1].Score && unmanaged[i].kind == unmanaged[i-1].kind && unmanaged[i].Scope == unmanaged[i-1].Scope {
			unmanaged[i].round = unmanaged[i-1].round + 1
		}
	}
	slices.SortFunc(unmanaged, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(b.Score, a.Score),
			cmp.Compare(kindOrder(a.kind), kindOrder(b.kind)),
			cmp.Compare(a.round, b.round),
			strings.Compare(a.Type, b.Type),
			strings.Compare(a.ID, b.ID),
			strings.Compare(a.Scope, b.Scope),
		)
	})
	var ranking []Ranked
	for i, c := range unmanaged {
		c.Rank = i + 1
		ranking = append(ranking, c.Ranked)
	}
	return ranking
}

// tierOrder is the position of a tier in Tiers.
func tierOrder(t Tier) int {
	if i := slices.Index(Tiers, t); i >= 0 {
		return i
	}
	return len(Tiers)
}
