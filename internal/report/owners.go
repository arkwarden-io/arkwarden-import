// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
)

// What manages a resource the selection leaves out (see Excluded.Owner and
// OwnerOf).
const (
	// OwnerTerraformState: a state --managed-state read has it.
	OwnerTerraformState = "terraform_state"
	// OwnerTerraformTag: its tags or labels say another Terraform or
	// OpenTofu state manages it.
	OwnerTerraformTag = "terraform_tag"
	// OwnerTerraformRoot: a root of the output has it, which an incremental
	// import leaves out as Terraform manages it there.
	OwnerTerraformRoot = "terraform_root"
	// OwnerCloudFormation: a CloudFormation stack manages it, as the stacks
	// that list it, or its tags, say.
	OwnerCloudFormation = "cloudformation"
	// OwnerOtherTool: its tags say another tool, such as Pulumi, manages it.
	OwnerOtherTool = "other_tool"
	// OwnerCloud: the default selection leaves it out for another reason,
	// mostly as the cloud creates and manages it itself, such as a default
	// VPC.
	OwnerCloud = "cloud"
	// OwnerSelection: the selection file leaves it out, by its entry, a rule
	// or its defaults. That is people's decision, which says nothing of what
	// manages it.
	OwnerSelection = "selection"
	// OwnerTeam: the configuration file's ownership section says it is
	// another team's.
	OwnerTeam = "team"
	// OwnerUnclear: that section doesn't say whose it is, so that someone
	// has to decide.
	OwnerUnclear = "unclear"
)

// The reasons ownership gives (see OwnerTeam and OwnerUnclear).
const (
	// TeamPrefix starts the reason of another team's resource, followed by
	// the team's name.
	TeamPrefix = "owned by another team: "
	// UnclearPrefix starts the reason of a resource whose owner is unclear,
	// followed by why.
	UnclearPrefix = "owner unclear: "
	// UnclearIncluded ends that reason where ownership.unclear includes
	// the resource all the same.
	UnclearIncluded = " (included by ownership.unclear: include)"
)

// The reasons a selection file gives for what it leaves out by people's
// decision (see OwnerSelection).
const (
	ReasonSelectionEntry    = "excluded in the selection file"
	ReasonSelectionRule     = "excluded by a rule in the selection file"
	ReasonSelectionDefaults = "excluded by the selection file's defaults"
	// ReasonSelectionTagsUnread is the reason of a rule on tags that would
	// decide a resource whose tags aren't read, as Terraform's list
	// resources return none: what the rule makes of it can't be told, so it
	// is left out until its entry includes it.
	ReasonSelectionTagsUnread = "excluded by a rule in the selection file on tags, which Terraform's list resources don't return: include its entry to import it"
)

// PolicyExcludedPrefix starts the reason of an entry --policy-exclude left
// out, followed by the rule it broke. It stays, as a person's exclusion
// does (see OwnerSelection): the user asked for it.
const PolicyExcludedPrefix = "policy: "

// ReasonIgnored is why a resource on the ignore list (--ignore), which
// ArkWarden Cloud keeps, is left out: people's decision, as the selection
// file's.
const ReasonIgnored = "ignored in ArkWarden Cloud"

// byTagMarker is in the reason of an exclusion a resource's tags decide,
// such as "managed by Pulumi (per its tag ManagedBy=pulumi; ...)".
const byTagMarker = "per its tag "

// OwnerOf returns what manages a resource the selection leaves out with
// reason, one of the Owner constants; "" for no reason. A selection file
// keeps only the reason, which this reads; what an import leaves out
// itself it records with its owner (see Excluded.Owner).
func OwnerOf(reason string) string {
	switch {
	case reason == "":
		return ""
	case strings.HasPrefix(reason, TeamPrefix):
		return OwnerTeam
	case strings.HasPrefix(reason, UnclearPrefix):
		return OwnerUnclear
	case strings.HasPrefix(reason, TerraformPrefix):
		if ByTag(reason) {
			return OwnerTerraformTag
		}
		return OwnerTerraformState
	case strings.HasPrefix(reason, OtherToolPrefix+"CloudFormation"):
		return OwnerCloudFormation
	case strings.HasPrefix(reason, OtherToolPrefix):
		return OwnerOtherTool
	case reason == ReasonSelectionEntry || reason == ReasonSelectionRule || reason == ReasonSelectionDefaults || reason == ReasonSelectionTagsUnread, strings.HasPrefix(reason, OutsideScopePrefix), strings.HasPrefix(reason, OutsideAppPrefix), strings.HasPrefix(reason, ReasonIgnored), strings.HasPrefix(reason, PolicyExcludedPrefix):
		return OwnerSelection
	}
	return OwnerCloud
}

// ByTag reports whether reason says a resource's tags or labels decided
// what manages it.
func ByTag(reason string) bool {
	return strings.Contains(reason, byTagMarker)
}

// Discovery summarises what discover listed, as discover --format json
// prints it: how many resources the default selection includes, and what
// manages those it excludes, in all, by type, by account and region, and
// by the value of each of the tag keys asked for.
type Discovery struct {
	SchemaVersion int    `json:"schema_version"`
	Selection     string `json:"selection"`
	DiscoveryCount
	Types  []DiscoveryType  `json:"types"`
	Scopes []DiscoveryScope `json:"scopes,omitempty"`
	Tags   []DiscoveryTag   `json:"tags,omitempty"`
	// Owners count by who owns the resources, as their tags say (see
	// TagOwner), "" for those with no owner; omitted when no listed
	// resource has one, as in the report.
	Owners []DiscoveryOwner `json:"owners,omitempty"`
	// Teams count by the team of the ownership section that owns the
	// resources; omitted without the section.
	Teams []DiscoveryTeam `json:"teams,omitempty"`
	// Failures are what couldn't be listed, or listed only in part: the
	// counts miss what they would have found.
	Failures []string `json:"failures,omitempty"`
	// Policy is what the policies said about the selected resources, when
	// discover ran with --policy (see DiscoveryPolicy); omitted otherwise.
	Policy *DiscoveryPolicy `json:"policy,omitempty"`
	// Query is what the query service's listing costs, when discover ran it
	// (see QueryCost); omitted otherwise.
	Query *QueryCost `json:"query,omitempty"`
	// Estate is the ranked view of what nothing manages, which discover
	// --report adds (see importer.EstateView); the same document as
	// arkwarden-import estate --format json prints.
	Estate any `json:"estate,omitempty"`

	tagKeys   []string
	ownerKeys []string
	byType    map[string]*DiscoveryCount
	byScope   map[string]*DiscoveryCount
	byTag     map[[2]string]*DiscoveryCount
	byOwner   map[string]*DiscoveryCount
	byTeam    map[string]*DiscoveryCount
	finished  bool
}

// QueryCost is what listing through Terraform's list resources costs: one
// list call for each type in each scope (an account and region, a
// subscription or a project), more where a list has pages. Where only the
// cloud says which scopes there are, and nothing asked it, ScopesFrom is the
// flag that names them, and Scopes and ListCalls are omitted.
type QueryCost struct {
	Types      int    `json:"types"`
	Scopes     int    `json:"scopes,omitempty"`
	ListCalls  int    `json:"list_calls,omitempty"`
	ScopesFrom string `json:"scopes_from,omitempty"`
}

// DiscoveryCount counts listed resources: those the default selection
// includes, and those it excludes, by what manages them (see OwnerOf).
type DiscoveryCount struct {
	Listed         int `json:"listed"`
	Included       int `json:"included"`
	Excluded       int `json:"excluded"`
	TerraformState int `json:"terraform_state"`
	TerraformTag   int `json:"terraform_tag"`
	CloudFormation int `json:"cloudformation"`
	OtherTool      int `json:"other_tool"`
	Cloud          int `json:"cloud"`
	// OtherTeam counts those left out as another team's, and OwnerUnclear
	// those whose owner is unclear, included or not.
	OtherTeam    int `json:"other_team,omitempty"`
	OwnerUnclear int `json:"owner_unclear,omitempty"`
}

// DiscoveryTeam counts the listed resources of one team.
type DiscoveryTeam struct {
	Team string `json:"team"`
	DiscoveryCount
}

// DiscoveryType counts the listed resources of one type.
type DiscoveryType struct {
	Type string `json:"type"`
	DiscoveryCount
}

// DiscoveryScope counts the listed resources of one account and region,
// subscription or project and region, such as aws/123456789012/eu-west-2.
type DiscoveryScope struct {
	Scope string `json:"scope"`
	DiscoveryCount
}

// DiscoveryTag counts the listed resources with one value of a tag key,
// "" for those without the tag.
type DiscoveryTag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	DiscoveryCount
}

// DiscoveryOwner counts the listed resources of one owner, "" for those
// with none.
type DiscoveryOwner struct {
	Owner string `json:"owner"`
	DiscoveryCount
}

// add counts a resource the default selection excludes with reason, or
// includes if reason is "".
func (c *DiscoveryCount) add(reason string) {
	c.Listed++
	if reason == "" || strings.HasSuffix(reason, UnclearIncluded) {
		c.Included++
		if reason != "" {
			c.OwnerUnclear++
		}
		return
	}
	c.Excluded++
	switch OwnerOf(reason) {
	case OwnerTerraformState:
		c.TerraformState++
	case OwnerTerraformTag:
		c.TerraformTag++
	case OwnerCloudFormation:
		c.CloudFormation++
	case OwnerOtherTool:
		c.OtherTool++
	case OwnerCloud:
		c.Cloud++
	case OwnerTeam:
		c.OtherTeam++
	case OwnerUnclear:
		c.OwnerUnclear++
	}
}

// AddTeam counts a listed resource, added with Add, as team's.
func (d *Discovery) AddTeam(team, reason string) {
	if d.byTeam[team] == nil {
		d.byTeam[team] = &DiscoveryCount{}
	}
	d.byTeam[team].add(reason)
}

// NewDiscovery returns an empty summary of the selection file at path,
// which counts by the value of each of tagKeys, and by who owns each
// resource as the tags named by ownerKeys say (see TagOwner).
func NewDiscovery(path string, tagKeys, ownerKeys []string) *Discovery {
	var keys []string
	for _, key := range tagKeys {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return &Discovery{
		SchemaVersion: SchemaVersion,
		Selection:     path,
		tagKeys:       keys,
		ownerKeys:     ownerKeys,
		byType:        map[string]*DiscoveryCount{},
		byScope:       map[string]*DiscoveryCount{},
		byTag:         map[[2]string]*DiscoveryCount{},
		byOwner:       map[string]*DiscoveryCount{},
		byTeam:        map[string]*DiscoveryCount{},
	}
}

// Add counts a listed resource of typ in scope, with its tags, that the
// default selection excludes with reason, or includes if reason is "".
func (d *Discovery) Add(scope, typ, reason string, tags map[string]string) {
	at := func(m map[string]*DiscoveryCount, k string) *DiscoveryCount {
		if m[k] == nil {
			m[k] = &DiscoveryCount{}
		}
		return m[k]
	}
	d.add(reason)
	at(d.byType, typ).add(reason)
	if scope != "" {
		at(d.byScope, scope).add(reason)
	}
	for _, key := range d.tagKeys {
		k := [2]string{key, tags[key]}
		if d.byTag[k] == nil {
			d.byTag[k] = &DiscoveryCount{}
		}
		d.byTag[k].add(reason)
	}
	at(d.byOwner, TagOwner(tags, d.ownerKeys)).add(reason)
}

// Finish sorts the counts into Types, Scopes, Tags and Owners.
func (d *Discovery) Finish() {
	d.Types = make([]DiscoveryType, 0, len(d.byType))
	for typ, c := range d.byType {
		d.Types = append(d.Types, DiscoveryType{Type: typ, DiscoveryCount: *c})
	}
	sort.Slice(d.Types, func(i, j int) bool { return d.Types[i].Type < d.Types[j].Type })
	d.Scopes = nil
	for scope, c := range d.byScope {
		d.Scopes = append(d.Scopes, DiscoveryScope{Scope: scope, DiscoveryCount: *c})
	}
	sort.Slice(d.Scopes, func(i, j int) bool { return d.Scopes[i].Scope < d.Scopes[j].Scope })
	d.Tags = nil
	for k, c := range d.byTag {
		d.Tags = append(d.Tags, DiscoveryTag{Key: k[0], Value: k[1], DiscoveryCount: *c})
	}
	order := map[string]int{}
	for i, key := range d.tagKeys {
		order[key] = i
	}
	sort.Slice(d.Tags, func(i, j int) bool {
		a, b := d.Tags[i], d.Tags[j]
		if a.Key != b.Key {
			return order[a.Key] < order[b.Key]
		}
		return a.Value < b.Value
	})
	d.Owners = nil
	for owner, c := range d.byOwner {
		d.Owners = append(d.Owners, DiscoveryOwner{Owner: owner, DiscoveryCount: *c})
	}
	sort.Slice(d.Owners, func(i, j int) bool { return d.Owners[i].Owner < d.Owners[j].Owner })
	// Without an owner tag in the listing there is nothing to count by.
	if len(d.Owners) == 1 && d.Owners[0].Owner == "" {
		d.Owners = nil
	}
	d.Teams = nil
	for team, c := range d.byTeam {
		d.Teams = append(d.Teams, DiscoveryTeam{Team: team, DiscoveryCount: *c})
	}
	sort.Slice(d.Teams, func(i, j int) bool { return d.Teams[i].Team < d.Teams[j].Team })
	sort.Strings(d.Failures)
	d.finished = true
}

// WriteJSON writes the summary as one JSON document, finished first.
func (d *Discovery) WriteJSON(w io.Writer) error {
	if !d.finished {
		d.Finish()
	}
	content, err := redactedJSON(d)
	if err != nil {
		return err
	}
	_, err = w.Write(content)
	return err
}

// What a resource's owner says of whether it is managed, as export puts
// it (see StatusOf).
const (
	// StatusManaged: Terraform or OpenTofu manages it.
	StatusManaged = "managed"
	// StatusOtherIaC: another infrastructure-as-code tool manages it, such
	// as CloudFormation.
	StatusOtherIaC = "other_iac"
	// StatusUnmanaged: nothing manages it, or the cloud does itself, or
	// the import took it over.
	StatusUnmanaged = "unmanaged"
)

// How the owner of a resource was found (see StatusOf).
const (
	// BasisState: a Terraform state, or a root of the output, has it.
	BasisState = "state"
	// BasisTag: its tags or labels say who manages it.
	BasisTag = "tag"
	// BasisNone: nothing says; there is no owner.
	BasisNone = "none"
)

// StatusOf returns whether a resource whose owner is owner, one of the
// Owner constants or "" for a resource the import took over or left out
// for another reason, is managed, and what says so. Terraform's state and
// the roots of the output make it managed (basis state), Terraform's tags
// too (basis tag); CloudFormation and other tools make it other_iac, with
// basis tag; the cloud's own resources, those the selection left out, and
// those imported are unmanaged with no basis.
func StatusOf(owner string) (status, basis string) {
	switch owner {
	case OwnerTerraformState, OwnerTerraformRoot:
		return StatusManaged, BasisState
	case OwnerTerraformTag:
		return StatusManaged, BasisTag
	case OwnerCloudFormation, OwnerOtherTool:
		return StatusOtherIaC, BasisTag
	}
	return StatusUnmanaged, BasisNone
}

// DiscoveryPolicy is the outcome of judging the selection file's entries
// with OPA policies (see policycheck): advice only, it decides nothing
// about what is imported.
type DiscoveryPolicy struct {
	// Digest and Engine are the file's policy header: the policy files and
	// engine the findings are of.
	Digest string `json:"digest"`
	Engine string `json:"engine"`
	// Error says why the policies could not judge the entries, after the
	// listing was written: the findings are advice, so discover still
	// succeeds. It is empty when they judged.
	Error string `json:"error,omitempty"`
	// Selected counts the entries that include a resource, and Breaking
	// those of them with a finding. Failures counts the breaking entries
	// with a deny finding, Warnings those with warn findings alone.
	Selected int `json:"selected"`
	Breaking int `json:"breaking"`
	Failures int `json:"failures"`
	Warnings int `json:"warnings"`
	// Unjudged counts the entries that include a resource whose tags
	// weren't read, which a rule on tags skips.
	Unjudged int `json:"unjudged,omitempty"`
	// Excluded counts the entries --policy-exclude left out. The counts
	// and findings above are of the selection as it was judged, with them
	// in it.
	Excluded int `json:"excluded,omitempty"`
	// Findings are the findings on the selected entries, by resource (its
	// scope, type and ID), rule and message.
	Findings []DiscoveryPolicyFinding `json:"findings"`
}

// DiscoveryPolicyFinding is one finding about a selected resource.
type DiscoveryPolicyFinding struct {
	Resource string `json:"resource"`
	Rule     string `json:"rule"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	Stage    string `json:"stage"`
}

// Line is the summary of d in one line, such as "policy: 12 of 340
// selected resources break policy (4 failure, 8 warning)".
func (d DiscoveryPolicy) Line() string {
	line := d.findingsLine()
	if d.Excluded > 0 {
		line += fmt.Sprintf("; --policy-exclude left out %d, with the rule in each entry's reason", d.Excluded)
	}
	if d.Unjudged > 0 {
		line += fmt.Sprintf("; %d without tags read, which rules on tags don't judge", d.Unjudged)
	}
	return line
}

func (d DiscoveryPolicy) findingsLine() string {
	if d.Error != "" {
		return "policy: could not judge the selection file's entries: " + d.Error
	}
	switch {
	case d.Selected == 0:
		return "policy: no resource is selected, so none was judged"
	case d.Breaking == 0:
		return fmt.Sprintf("policy: none of %d selected resources breaks policy", d.Selected)
	}
	return fmt.Sprintf("policy: %d of %d selected resources break policy (%d failure, %d warning)", d.Breaking, d.Selected, d.Failures, d.Warnings)
}

// WriteJSON writes d as JSON, as the summary of discover has it under
// policy.
func (d DiscoveryPolicy) WriteJSON(w io.Writer) error {
	content, err := redactedJSON(d)
	if err != nil {
		return err
	}
	_, err = w.Write(content)
	return err
}
