// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package selection decides which listed resources an import brings under
// Terraform. arkwarden-import discover writes a selection file with every
// resource it finds, each marked included or not by the default rules;
// people review and edit it, and import --selection imports what it
// includes. Sources hold why the default selection leaves a listed
// resource out, and decide between those reasons, with or without a
// selection file, in one place.
package selection

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
	"github.com/arkwarden-io/arkwarden-import/pkg/secretscan"
)

// Version is the selection file format's version.
const Version = 1

// File is a selection file.
type File struct {
	Version int `yaml:"version"`
	// Policy says which policies judged the entries last, when
	// arkwarden-import discover --policy or arkwarden-import policy did; the
	// findings are on the entries (see Resource.Policy).
	Policy *PolicyRun `yaml:"policy,omitempty"`
	// Defaults decide resources that neither Resources nor Rules decide,
	// such as resources created since discover ran.
	Defaults Defaults `yaml:"defaults"`
	// Rules are evaluated in order; the last that matches decides.
	Rules []Rule `yaml:"rules,omitempty"`
	// Resources decide the resources they list.
	Resources []Resource `yaml:"resources"`
	// Naming is the team's naming convention, which the report judges the
	// names of what was imported by, beside the vendors' own rules. It
	// decides nothing about what is imported, and nothing is renamed.
	Naming *nomenclature.Policy `yaml:"naming,omitempty"`
	// IncludeOwned lets rules include what another Terraform state or tool
	// manages (see owned), as --include-owned does. It isn't saved.
	IncludeOwned bool `yaml:"-"`
	// Refresh says which of the reasons arkwarden-import gave its entries the
	// discover that Merge takes the listing of found again in full, so that
	// Merge may change them (see Merge). It isn't saved.
	Refresh Refresh `yaml:"-"`
	// OwnerKeys are the tag keys, tried in order, that say who owns a
	// resource, for the rules' owner patterns; none: report.DefaultOwnerKeys.
	// It isn't saved.
	OwnerKeys []string `yaml:"-"`

	// byKey indexes Resources by scope, type and ID (see key); anyScope by
	// type and ID only, for lookups that don't know the scope; included
	// holds the types of the entries that include a resource. indexMu
	// guards building them: the accounts of one import decide in parallel.
	// Merge is not safe for concurrent use.
	indexMu  sync.Mutex
	byKey    map[string]*Resource
	anyScope map[string]*Resource
	included map[string]bool
}

// Refresh says which kinds of reason a discover worked out again in full
// for what it listed: a reason of a kind it did is up to date in the
// listing, which has none where the resource no longer has one.
type Refresh struct {
	// State: what the states of --managed-state have (see
	// report.OwnerTerraformState).
	State bool
	// Tags: what the tags and labels say manages a resource (see
	// report.ByTag); not with --include-owned, which doesn't look.
	Tags bool
	// Defaults: the provider's default selection, such as what the cloud
	// manages itself or what CloudFormation stacks list.
	Defaults bool
	// App: the application discover --app names, or none (see
	// report.OutsideAppPrefix): the entries it left out of the application
	// are decided again by this one's, which may be none.
	App bool
	// Ownership: what the configuration file's ownership section says (see
	// report.OwnerTeam and report.OwnerUnclear), or, without the section,
	// nothing.
	Ownership bool
	// Ignore: the run has an ignore list, so that an entry one left out,
	// which the listing no longer says is, is decided again.
	Ignore bool
	// Narrowed: the listing was filtered, so it says too little of whose a
	// team's entry is to decide it again.
	Narrowed bool
}

// covers reports whether r says reason, of an entry, is up to date in the
// listing.
func (r Refresh) covers(reason string) bool {
	switch {
	case outsideApp(reason):
		return r.App
	case report.ByTag(reason):
		return r.Tags
	case report.OwnerOf(reason) == report.OwnerTerraformState:
		return r.State
	case ownershipReason(reason):
		return r.Ownership
	}
	return r.Defaults
}

// Defaults decide resources nothing else decides.
type Defaults struct {
	Include bool `yaml:"include"`
}

// Rule includes or excludes the resources a match selects.
type Rule struct {
	Include *Match `yaml:"include,omitempty"`
	Exclude *Match `yaml:"exclude,omitempty"`
}

// Match selects resources by type, ID, name, owner and tags, each a list of
// patterns in which * matches any text. A resource matches if every field
// given has a pattern it matches. Tags match by key: { owner: "" } matches
// resources without the tag, which a pattern with a * doesn't. The owner
// is the value of the first of the file's OwnerKeys the resource has a tag
// for (see report.TagOwner); owner: "" matches resources with none.
type Match struct {
	Type  Patterns            `yaml:"type,omitempty"`
	ID    Patterns            `yaml:"id,omitempty"`
	Name  Patterns            `yaml:"name,omitempty"`
	Owner Patterns            `yaml:"owner,omitempty"`
	Tags  map[string]Patterns `yaml:"tags,omitempty"`
}

// Patterns are glob patterns, written as one string or a list.
type Patterns []string

// UnmarshalYAML accepts a single pattern as well as a list.
func (p *Patterns) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*p = Patterns{node.Value}
		return nil
	}
	var list []string
	if err := node.Decode(&list); err != nil {
		return err
	}
	*p = list
	return nil
}

// Resource is a listed resource and whether to import it.
type Resource struct {
	Type string `yaml:"type"`
	ID   string `yaml:"id"`
	Name string `yaml:"name,omitempty"`
	// Scope is where discover listed it: provider, account and region, as
	// the root it is imported into is laid out (aws/123456789012/eu-west-2).
	Scope string `yaml:"scope,omitempty"`
	// Service is the service that listed it, so that a discover that
	// lists other services leaves the entry as it is (see Merge).
	Service string `yaml:"service,omitempty"`
	// Tags are the resource's tags (labels on Google Cloud) when discover
	// could read them, for rules and the picker.
	Tags    map[string]string `yaml:"tags,omitempty"`
	Include bool              `yaml:"include"`
	// Reason says why the default rules exclude the resource.
	Reason string `yaml:"reason,omitempty"`
	// Team is the team of the configuration file's ownership section that
	// owns the resource, and TeamHint the team that what refers to a
	// resource of unclear owner points at.
	Team     string `yaml:"team,omitempty"`
	TeamHint string `yaml:"team_hint,omitempty"`
	// Ours says discover included the entry as one of ownership.ours, so
	// that an include of another team's entry that a person made is told
	// from one it made itself.
	Ours bool `yaml:"ours,omitempty"`
	// Orphan marks a listed part of a resource that wasn't listed (see
	// Claim.Orphan). It isn't saved.
	Orphan bool `yaml:"-"`
	// Policy is what the policies said about the entry the last time they
	// judged it (see File.Policy): advisory, never a reason to exclude.
	Policy []PolicyFinding `yaml:"policy,omitempty"`
	// Note is for people; arkwarden-import keeps it.
	Note string `yaml:"note,omitempty"`
	// New marks a resource discover found after the file was first written.
	// Remove the mark once the entry is reviewed.
	New bool `yaml:"new,omitempty"`
}

// TagsUnread reports whether r's tags aren't read: the query service
// lists through Terraform's list resources, which return none, and the
// provider found none for it (see harvest.TagsUnread).
func (r Resource) TagsUnread() bool {
	return r.Service == harvest.QueryService && len(r.Tags) == 0
}

// Decision is whether to import a resource, and why not.
type Decision struct {
	Include bool
	Reason  string
	// Warning says the decision overrides the selection file: an entry that
	// includes a resource another Terraform state manages (see
	// Sources.Decide).
	Warning string
	// Team and TeamHint are Resource's.
	Team, TeamHint string
}

// Decide returns the decision for the untagged resource of resourceType
// with id and name, whatever scope it is listed in (see decideIn).
func (f *File) Decide(resourceType, id, name string) Decision {
	return f.decideIn("", resourceType, id, name, nil, false)
}

// decideIn returns the decision for the resource of resourceType with id,
// name and tags in scope, which aren't read if tagsUnread is set: its
// entry in Resources if it has one (see hasIn), else the last rule that
// matches it (see byRule), else Defaults.
func (f *File) decideIn(scope, resourceType, id, name string, tags map[string]string, tagsUnread bool) Decision {
	if r, ok := f.lookup(scope, resourceType, id); ok {
		if r.Include {
			return Decision{Include: true, Team: r.Team, TeamHint: r.TeamHint}
		}
		reason := r.Reason
		if reason == "" {
			reason = report.ReasonSelectionEntry
		}
		return Decision{Reason: reason, Team: r.Team, TeamHint: r.TeamHint}
	}
	if d, ok := f.byRule(resourceType, id, name, tags, tagsUnread); ok {
		return d
	}
	if f.Defaults.Include {
		return Decision{Include: true}
	}
	return Decision{Reason: report.ReasonSelectionDefaults}
}

// mayInclude reports whether f may include a resource of resourceType
// whatever the default selection says: an entry of the type includes one,
// or a rule includes resources of the type, or of any type. It looks only
// at types, so it may say a type is included that no resource of it is.
func (f *File) mayInclude(resourceType string) bool {
	f.index()
	if f.included[resourceType] {
		return true
	}
	for _, rule := range f.Rules {
		if rule.Include != nil && rule.Include.Type.match(resourceType) {
			return true
		}
	}
	return false
}

// excludesWhole reports whether f, which may include no resource of
// resourceType (see mayInclude), leaves out every one it doesn't list
// too: a rule excludes them all, by their type alone, or else the
// defaults do. A rule that excludes only some, by ID, name or tags,
// leaves the others to the defaults.
func (f *File) excludesWhole(resourceType string) bool {
	if !f.Defaults.Include {
		return true
	}
	for _, rule := range f.Rules {
		if m := rule.Exclude; m != nil && m.Type.match(resourceType) && m.matchesEvery() {
			return true
		}
	}
	return false
}

// matchesEvery reports whether m matches every resource of a type it
// matches: its ID, name and tag patterns match any value.
func (m *Match) matchesEvery() bool {
	if !m.ID.matchesAny() || !m.Name.matchesAny() {
		return false
	}
	// A * doesn't match a resource without the tag (see matchesTags).
	return len(m.Tags) == 0 && len(m.Owner) == 0
}

// matchesAny reports whether p matches any value: there are no patterns,
// or one is *.
func (p Patterns) matchesAny() bool {
	return len(p) == 0 || slices.Contains(p, "*")
}

// byRule returns the decision of the last rule that matches the resource
// of resourceType with id, name and tags, and whether one does. For a
// resource whose tags aren't read, tagsUnread, as Terraform's list
// resources return none, a rule on tags that matches it otherwise can't
// be told to match: it excludes it with report.ReasonSelectionTagsUnread,
// which says so, rather than decide by tags it doesn't have.
func (f *File) byRule(resourceType, id, name string, tags map[string]string, tagsUnread bool) (Decision, bool) {
	var decision Decision
	matched := false
	for _, rule := range f.Rules {
		for _, m := range []*Match{rule.Include, rule.Exclude} {
			if m == nil || !m.matchesNames(resourceType, id, name) {
				continue
			}
			switch {
			case tagsUnread && (len(m.Tags) > 0 || len(m.Owner) > 0):
				decision = Decision{Reason: report.ReasonSelectionTagsUnread}
			case !m.matchesTags(tags) || !m.matchesOwner(tags, f.OwnerKeys):
				continue
			case m == rule.Include:
				decision = Decision{Include: true}
			default:
				decision = Decision{Reason: report.ReasonSelectionRule}
			}
			matched = true
		}
	}
	return decision, matched
}

// byRuleFor returns the decision of the rules (see byRule) for a resource
// the file doesn't list, which the default selection excludes with reason
// or includes if reason is "", and whether a rule decides it. A rule
// doesn't include what another Terraform state or tool manages (see
// owned): that stays excluded with reason, unless IncludeOwned is set.
// Only its entry includes it then. Nor does a rule include what the
// application discover --app names leaves out (see outsideApp), whether the
// resource is new or listed: the application's scope is the run's own, which
// the file's rules don't override, and a person includes such a resource by
// its entry. tagsUnread is byRule's.
func (f *File) byRuleFor(resourceType, id, name string, tags map[string]string, tagsUnread bool, reason string) (Decision, bool) {
	d, ok := f.byRule(resourceType, id, name, tags, tagsUnread)
	if ok && d.Include && (!f.IncludeOwned && owned(reason) || outsideApp(reason)) {
		return Decision{Reason: reason}, true
	}
	return d, ok
}

// matchesNames reports whether m's type, ID and name patterns match.
func (m *Match) matchesNames(resourceType, id, name string) bool {
	return m.Type.match(resourceType) && m.ID.match(id) && m.Name.match(name)
}

// matchesTags reports whether m's tag patterns match tags. A resource
// without a tag matches only the empty pattern ({ owner: "" }), not a
// pattern with a *.
func (m *Match) matchesTags(tags map[string]string) bool {
	for key, patterns := range m.Tags {
		value, ok := tags[key]
		if !ok {
			if len(patterns) > 0 && !slices.Contains(patterns, "") {
				return false
			}
			continue
		}
		if !patterns.match(value) {
			return false
		}
	}
	return true
}

// matchesOwner reports whether m's owner patterns match who owns a
// resource with tags, by keys (see report.TagOwner). A resource without an
// owner matches only the empty pattern, not a pattern with a *.
func (m *Match) matchesOwner(tags map[string]string, keys []string) bool {
	if len(m.Owner) == 0 {
		return true
	}
	owner := report.TagOwner(tags, keys)
	if owner == "" {
		return slices.Contains(m.Owner, "")
	}
	return m.Owner.match(owner)
}

// Matches reports whether value matches a pattern, in which * matches any
// text; no patterns match all.
func (p Patterns) Matches(value string) bool {
	return p.match(value)
}

// match reports whether value matches a pattern; no patterns match all.
func (p Patterns) match(value string) bool {
	if len(p) == 0 {
		return true
	}
	for _, pattern := range p {
		if !strings.Contains(pattern, "*") {
			if pattern == value {
				return true
			}
			continue
		}
		if glob(pattern).MatchString(value) {
			return true
		}
	}
	return false
}

// globs holds the compiled glob patterns, by pattern: rules are matched
// against every listed resource, and a file has few patterns. It is for
// the process, not a run: what a pattern compiles to never changes, so a
// later run, such as another tool call of a long-lived MCP server, can
// only reuse it, and it grows only with patterns no run has seen.
var globs sync.Map

// glob returns pattern compiled, once per pattern.
func glob(pattern string) *regexp.Regexp {
	if re, ok := globs.Load(pattern); ok {
		return re.(*regexp.Regexp)
	}
	parts := strings.Split(pattern, "*")
	for i, part := range parts {
		parts[i] = regexp.QuoteMeta(part)
	}
	re := regexp.MustCompile("^" + strings.Join(parts, ".*") + "$")
	globs.Store(pattern, re)
	return re
}

// Load reads and checks a selection file.
func Load(path string) (*File, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	f := &File{}
	if err := decoder.Decode(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := checkBooleans(content); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != Version {
		return nil, fmt.Errorf("%s: version %d isn't supported; this arkwarden-import reads version %d", path, f.Version, Version)
	}
	for i, rule := range f.Rules {
		if (rule.Include == nil) == (rule.Exclude == nil) {
			return nil, fmt.Errorf("%s: rule %d must have one of include and exclude", path, i+1)
		}
	}
	if f.Naming != nil {
		if err := f.Naming.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return f, nil
}

// checkBooleans refuses a decision, in defaults or an entry, that isn't a
// YAML boolean. The decoder reads the YAML 1.1 words yes, no and on, quoted
// or not, as booleans, but "true" quoted is refused, and the published
// schema says boolean: a file that sets include to "yes" is one the schema
// rejects, and one a reader of YAML 1.2 reads as text.
func checkBooleans(content []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil || len(doc.Content) == 0 {
		return nil //nolint:nilerr // Load has decoded it already
	}
	check := func(entry *yaml.Node, keys ...string) error {
		for i := 0; i+1 < len(entry.Content); i += 2 {
			key, value := entry.Content[i], entry.Content[i+1]
			if value.Kind == yaml.ScalarNode && value.Tag != "!!bool" && slices.Contains(keys, key.Value) {
				return fmt.Errorf("line %d: %s: %q isn't a boolean: write true or false", value.Line, key.Value, value.Value)
			}
		}
		return nil
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		switch {
		case key.Value == "defaults" && value.Kind == yaml.MappingNode:
			if err := check(value, "include"); err != nil {
				return err
			}
		case key.Value == "resources" && value.Kind == yaml.SequenceNode:
			for _, entry := range value.Content {
				if entry.Kind != yaml.MappingNode {
					continue
				}
				if err := check(entry, "include", "new"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// header explains a selection file to the people who edit it.
const header = `# arkwarden-import selection file: which listed resources to import.
# yaml-language-server: $schema=https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/schemas/selection-v1.schema.json
#
# arkwarden-import discover wrote one entry per resource it found. Set include
# to false to leave a resource out, or true to bring in one the default
# rules excluded (the reason says why they did). Then run:
#
#   arkwarden-import <provider> --selection <this file> ...
#
# Resources without an entry, such as new ones, follow the rules (the last
# matching one decides) and then the defaults. Rules match type, id, name
# and tags with * as a wildcard, for example:
#
#   rules:
#     - exclude: { type: aws_cloudwatch_log_group, id: "/aws/lambda/*" }
#     - exclude: { tags: { env: dev } }
#
# A rule doesn't include what another Terraform state or tool manages, such
# as what a CloudFormation stack does: only its entry, or --include-owned,
# includes it.
#
# Running discover again updates this file: entries keep their decisions and
# notes, but those discover made follow what manages each resource now (an
# entry with a note, or one you included or excluded, stays as you left it),
# resources no longer found where it listed are dropped (entries of
# accounts, regions and services it didn't list stay), and new ones are
# added with new: true, decided by the rules and defaults. Review them, then
# remove the mark.
#
# Comments you add to this file are not kept when it is written again: use an
# entry's note: field, which is.
#
`

// Save writes the file with its resources in a stable order.
func (f *File) Save(path string) error {
	// Sort a copy: callers hold pointers into f.Resources, and f's indexes
	// point into it, so it keeps its order.
	sorted := slices.Clone(f.Resources)
	for i := range sorted {
		sorted[i].Tags = MaskTags(sorted[i].Tags)
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return a.Scope < b.Scope
	})
	var out bytes.Buffer
	out.WriteString(header)
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	file := &File{Version: f.Version, Defaults: f.Defaults, Rules: f.Rules, Resources: sorted, Naming: f.Naming, Policy: f.Policy}
	if err := encoder.Encode(file); err != nil {
		return err
	}
	if err := encoder.Close(); err != nil {
		return err
	}
	return fsutil.WriteFile(path, out.Bytes(), 0o644)
}

// RedactedTag is what stands in the file for the value of a tag that looks
// like a secret (see MaskTags).
const RedactedTag = "<redacted>"

// MaskTags returns tags as they are written to the selection file: a tag
// whose value looks like a secret (see secretscan.LooksSecret) keeps its
// key and has RedactedTag for its value, and one whose key is itself a
// credential is left out, as the key would give it away. It returns tags
// itself if none changes: the tags in memory, which rules match, are never
// altered.
func MaskTags(tags map[string]string) map[string]string {
	var masked map[string]string
	for k, v := range tags {
		if v == RedactedTag {
			continue
		}
		drop := secretdetect.CredentialFormat(k) != ""
		if !drop && !secretscan.LooksSecret(k, v) {
			continue
		}
		if masked == nil {
			masked = maps.Clone(tags)
		}
		if drop {
			delete(masked, k)
		} else {
			masked[k] = RedactedTag
		}
	}
	if masked == nil {
		return tags
	}
	if len(masked) == 0 {
		return nil
	}
	return masked
}

// ErrNoSelection explains that an import must say what to import.
var ErrNoSelection = errors.New("say what to import: --selection with a file from arkwarden-import discover, or --all for everything the default rules select")

// Has reports whether the file lists the resource of resourceType with id
// in any scope.
func (f *File) Has(resourceType, id string) bool {
	_, ok := f.lookup("", resourceType, id)
	return ok
}

// hasIn reports whether the file lists the resource of resourceType with
// id in scope: an entry in that scope, or one listed without a scope.
func (f *File) hasIn(scope, resourceType, id string) bool {
	_, ok := f.lookup(scope, resourceType, id)
	return ok
}

// EntryKey returns the key of the entry that decides the resource of
// resourceType with id in scope (see lookup), as Unmatched takes it.
func (f *File) EntryKey(scope, resourceType, id string) (string, bool) {
	r, ok := f.lookup(scope, resourceType, id)
	if !ok {
		return "", false
	}
	return key(r.Scope, r.Type, r.ID), true
}

// Unmatched returns the entries of services that matched reports no
// resource of the import for, by EntryKey: what an entry names isn't there
// any more, or is listed in a scope the entry doesn't name (see
// ProviderWithServiceScope), so that its decision applies to nothing. An
// entry of a service the import didn't list is left out, as are those that
// don't name one.
func (f *File) Unmatched(matched func(key string) bool, services map[string]bool) []Resource {
	var out []Resource
	for _, r := range f.Resources {
		if r.Service == "" || !services[r.Service] || matched(key(r.Scope, r.Type, r.ID)) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// key identifies an entry: the same type and ID can be listed in several
// scopes, such as one IAM role name in two accounts.
func key(scope, resourceType, id string) string {
	return scope + "\n" + resourceType + " " + id
}

// lookup returns the entry for the resource of resourceType with id in
// scope: the one listed in that scope, else one listed without a scope
// (files written before discover recorded scopes have none). With no scope
// given, an entry in any scope counts, a scope-less one first.
func (f *File) lookup(scope, resourceType, id string) (*Resource, bool) {
	f.index()
	if r, ok := f.byKey[key(scope, resourceType, id)]; ok {
		return r, true
	}
	if scope != "" {
		r, ok := f.byKey[key("", resourceType, id)]
		return r, ok
	}
	r, ok := f.anyScope[resourceType+" "+id]
	return r, ok
}

func (f *File) index() {
	f.indexMu.Lock()
	defer f.indexMu.Unlock()
	if f.byKey != nil {
		return
	}
	f.byKey = make(map[string]*Resource, len(f.Resources))
	f.anyScope = make(map[string]*Resource, len(f.Resources))
	f.included = map[string]bool{}
	for i := range f.Resources {
		r := &f.Resources[i]
		// One an ignore list left out may be restored, so its type is
		// listed (see Unwanted).
		if r.Include || IsIgnored(r.Reason) {
			f.included[r.Type] = true
		}
		f.byKey[key(r.Scope, r.Type, r.ID)] = r
		if _, ok := f.anyScope[r.Type+" "+r.ID]; !ok || r.Scope == "" {
			f.anyScope[r.Type+" "+r.ID] = r
		}
	}
}

// NewFile returns the selection file a first discover writes: what it
// listed, each resource once, and what the defaults don't exclude
// included. Nothing in a first file is New.
func NewFile(listed []Resource) *File {
	f := &File{Version: Version, Defaults: Defaults{Include: true}}
	f.Merge(listed, nil)
	for i := range f.Resources {
		f.Resources[i].New = false
	}
	return f
}

// Merge updates f with the resources discover listed now. Entries f has
// keep their decisions and notes, but for the decisions arkwarden-import made,
// which follow what manages the resource now (see refresh), marked New for
// review where that changes. Listed resources it lacks are added with New
// set: decided by f's rules if one matches (see byRuleFor), else excluded
// with listed's reason if listed excludes them (the provider's defaults),
// else by f's defaults. An entry no longer listed is dropped only if covered reports
// that this run listed everything that would list it, such as its service
// in its scope; any other stays with its decision, as an entry of another
// region, account or service does, or of a listing that failed in part.
// A nil covered covers every entry. An entry changed in what the policies
// see (see judgedDifferently) loses its policy findings, and any entry
// added, dropped or so changed drops the file's policy header. It returns
// how many were added and dropped.
func (f *File) Merge(listed []Resource, covered func(Resource) bool) (added, dropped int) {
	f.index()
	seen := map[string]bool{}
	changed := false
	kept := map[string]bool{}
	var merged []Resource
	for _, l := range listed {
		k := key(l.Scope, l.Type, l.ID)
		if seen[k] {
			continue
		}
		seen[k] = true
		if r, ok := f.lookup(l.Scope, l.Type, l.ID); ok {
			kept[key(r.Scope, r.Type, r.ID)] = true
			m := *r
			// Where it is listed, and its tags, are discover's to say.
			m.Scope, m.Tags = l.Scope, l.Tags
			if l.Service != "" {
				m.Service = l.Service
			}
			f.refresh(&m, l)
			if judgedDifferently(*r, m) {
				// What the policies said was about the entry as it was.
				m.Policy = nil
				changed = true
			}
			merged = append(merged, m)
			continue
		}
		// Nothing includes what is ignored.
		if !IsIgnored(l.Reason) {
			if d, ok := f.byRuleFor(l.Type, l.ID, l.Name, l.Tags, l.TagsUnread(), l.Reason); ok {
				l.Include, l.Reason = d.Include, d.Reason
			} else if l.Include {
				// An included resource keeps its reason, such as why its
				// owner is unclear.
				if d := f.decideIn(l.Scope, l.Type, l.ID, l.Name, l.Tags, l.TagsUnread()); !d.Include {
					l.Include, l.Reason = false, d.Reason
				}
			}
		}
		l.New = true
		changed = true
		merged = append(merged, l)
		added++
	}
	for _, r := range f.Resources {
		if kept[key(r.Scope, r.Type, r.ID)] {
			continue
		}
		if covered != nil && !covered(r) {
			merged = append(merged, r)
			continue
		}
		dropped++
		changed = true
	}
	f.Resources = merged
	if changed {
		// The header vouches for every entry having been judged as it
		// is: not any longer.
		f.Policy = nil
	}
	f.byKey, f.anyScope, f.included = nil, nil, nil
	return added, dropped
}

// judgedDifferently reports whether what the policies see of an entry
// differs between before and after: its tags (as the policies see them,
// see MaskTags), scope, service, include or reason. Findings on an entry
// that does are no longer about it.
func judgedDifferently(before, after Resource) bool {
	return before.Scope != after.Scope ||
		before.Service != after.Service ||
		before.Include != after.Include ||
		before.Reason != after.Reason ||
		!maps.Equal(MaskTags(before.Tags), MaskTags(after.Tags))
}

// refresh brings the decision of entry m up to date with l, the same
// resource as discover lists it now, where the decision is arkwarden-import's
// rather than people's. People decide an entry with a note, one they
// include although the default selection excluded it (it keeps the
// reason), one they exclude (without a reason), and, by the file's rules
// and defaults, those with a reason of the selection file's own (see
// report.OwnerSelection). Those stay as they are. Otherwise:
//
//   - an entry included without a reason is excluded once Terraform,
//     CloudFormation or another tool manages the resource (see owned), or,
//     where Refresh says the run worked out the application, once it is
//     outside it (see outsideApp);
//   - an entry excluded with arkwarden-import's reason takes the reason l has
//     now, where Refresh says the run worked that kind out again, or, if l
//     has none, is decided again by the rules and defaults, as a new entry
//     would be. The reason of an entry left out of the application is such
//     a reason, unlike the selection file's own.
//
// A change of what manages the resource, or of whether it is included,
// marks the entry New for review.
func (f *File) refresh(m *Resource, l Resource) {
	if IsIgnored(l.Reason) {
		f.ignoreEntry(m)
		return
	}
	// A team's entry is left as it is where the listing can't tell whose it
	// is: what it is part of wasn't listed, or the listing was filtered.
	keep := m.Team != "" && (l.Orphan || f.Refresh.Narrowed)
	if keep && ownershipReason(m.Reason) && !owned(l.Reason) {
		return
	}
	if f.Refresh.Ownership && !keep {
		// An include of a team's entry that ownership didn't make, and that
		// says no reason, is a person's.
		person := m.Include && m.Reason == "" && m.Team != "" && !m.Ours
		// Whose it is comes from the listing, as its tags do.
		m.Team, m.TeamHint = l.Team, l.TeamHint
		if !person {
			m.Ours = l.Ours
			if m.Note == "" && decidedByOwnership(*m, l) {
				f.decideAgain(m, l)
				return
			}
		}
	}
	if f.Refresh.Ignore && IsIgnored(m.Reason) && f.restoreEntry(m, l) {
		return
	}
	f.refreshDecision(m, l)
}

// restoreEntry decides entry m, taken off the ignore list and listed now as
// l, and reports whether that settles it.
func (f *File) restoreEntry(m *Resource, l Resource) bool {
	before, included := restoredInclude(m.Reason)
	switch {
	case m.Include:
		m.Reason = ""
	case keptByPerson(*m):
		m.Reason = report.ReasonSelectionEntry
		return true
	case included:
		m.Include, m.Reason, m.New = true, before, true
	default:
		f.decideAgain(m, l)
		return true
	}
	return false
}

// refreshDecision gives entry m the include and reason of l, which is what
// lists it now, where the run worked them out again (see refresh).
func (f *File) refreshDecision(m *Resource, l Resource) {
	switch {
	case m.Note != "":
	case m.Include:
		if m.Reason == "" && (owned(l.Reason) || f.Refresh.App && outsideApp(l.Reason)) {
			m.Include, m.Reason, m.New = false, l.Reason, true
		}
	case m.Reason == "" || m.Reason == l.Reason || f.peoplesReason(m.Reason):
	case !f.Refresh.covers(m.Reason):
	case strings.HasSuffix(m.Reason, report.UnclearIncluded):
		// Excluded though ownership included it: a person's.
	case ownershipReason(l.Reason):
		// The file's rules and defaults have their say first.
		f.decideAgain(m, l)
	case l.Reason != "":
		if report.OwnerOf(l.Reason) != report.OwnerOf(m.Reason) {
			m.New = true
		}
		m.Include, m.Reason = l.Include, l.Reason
	default:
		d, ok := f.byRuleFor(l.Type, l.ID, l.Name, l.Tags, l.TagsUnread(), "")
		if !ok {
			d = Decision{Include: f.Defaults.Include}
			if !d.Include {
				d.Reason = report.ReasonSelectionDefaults
			}
		}
		m.Include, m.Reason, m.New = d.Include, d.Reason, true
	}
}

// ownershipReason reports whether reason is one ownership gives.
func ownershipReason(reason string) bool {
	owner := report.OwnerOf(reason)
	return owner == report.OwnerTeam || owner == report.OwnerUnclear
}

// decidedByOwnership reports whether ownership decides entry m, listed now
// as l, rather than people: it has ownership's reason and include as
// ownership gave them, or is included by default and ownership now has
// something to say of it. An entry with ownership's reason and the other
// include is one a person changed.
func decidedByOwnership(m, l Resource) bool {
	if ownershipReason(m.Reason) {
		return m.Include == strings.HasSuffix(m.Reason, report.UnclearIncluded)
	}
	return m.Include && m.Reason == "" && ownershipReason(l.Reason)
}

// decideAgain decides m, which ownership decided, as a new entry would be.
func (f *File) decideAgain(m *Resource, l Resource) {
	d, ok := f.byRuleFor(l.Type, l.ID, l.Name, l.Tags, l.TagsUnread(), l.Reason)
	switch {
	case ok:
	case l.Reason != "":
		d = Decision{Include: l.Include, Reason: l.Reason}
		if l.Include && !f.Defaults.Include {
			d = Decision{Reason: report.ReasonSelectionDefaults}
		}
	case f.Defaults.Include:
		d = Decision{Include: true}
	default:
		d = Decision{Reason: report.ReasonSelectionDefaults}
	}
	if d.Include != m.Include || d.Reason != m.Reason {
		m.Include, m.Reason, m.New = d.Include, d.Reason, true
	}
}

// peoplesReason reports whether reason, of an excluded entry, is people's
// decision, which stays: the selection file's own (see
// report.OwnerSelection), but for an entry left out of the application
// where this run worked the application out again.
func (f *File) peoplesReason(reason string) bool {
	if outsideApp(reason) {
		return !f.Refresh.App
	}
	return report.OwnerOf(reason) == report.OwnerSelection
}

// outsideApp reports whether reason says a resource is outside the
// application discover --app names (see report.OutsideAppPrefix).
func outsideApp(reason string) bool {
	return strings.HasPrefix(reason, report.OutsideAppPrefix)
}

// isManaged reports whether reason says Terraform already manages the
// resource (see report.TerraformPrefix).
func isManaged(reason string) bool {
	return strings.HasPrefix(reason, report.TerraformPrefix)
}

// owned reports whether reason, why the default selection excludes a
// resource, says another Terraform state or tool manages it: the state
// --managed-state reads, its tags, or the CloudFormation stack that lists
// it (see report.TerraformPrefix and report.OtherToolPrefix). What the cloud
// creates and manages itself, such as a default VPC, isn't owned.
func owned(reason string) bool {
	return isManaged(reason) || strings.HasPrefix(reason, report.OtherToolPrefix)
}

// Summary counts what a selection file includes and excludes, each entry
// as an import of the file decides it.
type Summary struct {
	Included int
	Excluded int
	// Types are the counts by type, sorted by type.
	Types []TypeCount
	// Exclusions are the entries excluded, in the file's order, with the
	// reasons.
	Exclusions []Exclusion
}

// TypeCount counts the entries of one type.
type TypeCount struct {
	Type     string
	Included int
	Excluded int
}

// Exclusion is an entry the file excludes, and why.
type Exclusion struct {
	Type   string
	ID     string
	Reason string
}

// Summary counts what f includes and excludes.
func (f *File) Summary() Summary {
	var s Summary
	byType := map[string]*TypeCount{}
	for _, r := range f.Resources {
		c, ok := byType[r.Type]
		if !ok {
			c = &TypeCount{Type: r.Type}
			byType[r.Type] = c
		}
		d := f.decideIn(r.Scope, r.Type, r.ID, r.Name, r.Tags, r.TagsUnread())
		if d.Include {
			c.Included++
			s.Included++
			continue
		}
		c.Excluded++
		s.Excluded++
		s.Exclusions = append(s.Exclusions, Exclusion{Type: r.Type, ID: r.ID, Reason: d.Reason})
	}
	for _, c := range byType {
		s.Types = append(s.Types, *c)
	}
	sort.Slice(s.Types, func(i, j int) bool { return s.Types[i].Type < s.Types[j].Type })
	return s
}

// PolicyRun is the header of a file whose entries were judged by OPA
// policies (see Resource.Policy): which policies and which engine, so
// that findings an edited policy or another engine would not give again
// are noticed.
type PolicyRun struct {
	// Digest covers the policy files and the engine: it changes when
	// either does.
	Digest string `yaml:"digest"`
	// Inputs is a digest of what the policies saw of the entries (see
	// policycheck.InputsDigest): it changes when an entry is edited by
	// hand after the judgement, so that findings that are no longer
	// about the entries can be told.
	Inputs string `yaml:"inputs"`
	// Engine names the conftest and OPA releases that judged, for people.
	Engine string `yaml:"engine"`
}

// PolicyFinding is one thing a policy said about an entry: the rule that
// made it, its level (deny or warn, the Rego rule's kind), the policy's
// message, and the stage that judged (inventory: the entry alone, before
// any provider read).
type PolicyFinding struct {
	Rule    string `yaml:"rule"`
	Level   string `yaml:"level"`
	Message string `yaml:"message"`
	Stage   string `yaml:"stage"`
}
