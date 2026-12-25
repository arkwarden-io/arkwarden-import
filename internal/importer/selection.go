// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/managed"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// DefaultSelectionFile is where discover writes the selection file unless
// --selection says otherwise.
const DefaultSelectionFile = "selection.yaml"

// defaultSelection returns the default selection of what the call listed
// (see selection.NewSources), with what provider finds, if it has
// defaults of its own (see harvest.ProviderWithSelectionDefaults). With
// includeOwned, what the tags say another tool manages isn't left out;
// the provider's profile says which tags its cloud gives what tools
// create (see harvest.Traits.OwnerTags).
func defaultSelection(ctx context.Context, provider harvest.Provider, cat *catalogue.Catalogue, listed listing, includeOwned bool) (*selection.Sources, error) {
	withDefaults, _ := provider.(harvest.ProviderWithSelectionDefaults)
	var all []selection.Listed
	for _, resources := range listed.resources {
		for _, r := range resources {
			all = append(all, selection.Listed{Resource: r, Tags: listed.tagsOf(r)})
		}
	}
	return selection.NewSources(ctx, cat, withDefaults, all, includeOwned, engineTraits(provider.Profile().Traits).OwnerTags)
}

// selectionFile loads the selection file options.Selection once per run;
// nil for --all. With --include-owned, its rules may include what another
// Terraform state or tool manages.
func (r *Run) selectionFile(options Options) (*selection.File, error) {
	if options.Selection == "" {
		return nil, nil
	}
	if r.selection == nil {
		f, err := selection.Load(options.Selection)
		if err != nil {
			return nil, err
		}
		f.IncludeOwned = options.IncludeOwned
		f.OwnerKeys = options.OwnerKeys
		r.selection = f
	}
	return r.selection, nil
}

// selectResources keeps the listed resources to import and records the
// others as excluded, as defaults decide them with the selection file f,
// nil for --all, in scope (see discoveryScope and selection.Sources.Decide).
// It also returns the resources it leaves out, named by the provider's
// nameTag (see resourceName).
func (r *Run) selectResources(listed listing, defaults *selection.Sources, f *selection.File, scope, nameTag string, importID func(harvest.Resource) (string, bool)) (map[string][]harvest.Resource, []engine.External) {
	return r.selectWithDependencies(listed, defaults, f, scope, nameTag, importID, nil)
}

// dependencyCase is how the selection of a call adds the resources the
// selected ones refer to (see Options.WithDependencies): foldCase are the
// ID prefixes whose letters' case doesn't count.
type dependencyCase struct{ foldCase []string }

// leftOutResource is a listed resource the selection leaves out, with the
// decision that did.
type leftOutResource struct {
	service string
	res     harvest.Resource
	id      string
	d       selection.Decision
}

// selectWithDependencies is selectResources which, if deps isn't nil, also
// keeps the resources it would leave out that the selected ones refer to,
// directly or through each other, as far as the listing says (see
// selection.Dependencies and addableDependency): no request goes to the
// cloud for it, and what isn't listed stays a data source or a variable.
func (r *Run) selectWithDependencies(listed listing, defaults *selection.Sources, f *selection.File, scope, nameTag string, importID func(harvest.Resource) (string, bool), deps *dependencyCase) (map[string][]harvest.Resource, []engine.External) {
	var foldCase []string
	if deps != nil {
		foldCase = deps.foldCase
	}
	return r.selectWithOwners(listed, defaults, f, scope, nameTag, importID, deps, foldCase)
}

// selectWithOwners is selectWithDependencies with the ownership section's
// claims on what the call listed, whose IDs' case foldCase says doesn't
// count.
func (r *Run) selectWithOwners(listed listing, defaults *selection.Sources, f *selection.File, scope, nameTag string, importID func(harvest.Resource) (string, bool), deps *dependencyCase, foldCase []string) (map[string][]harvest.Resource, []engine.External) {
	claims := r.claimsOf(listed, scope, importID, foldCase)
	theirs := map[string]bool{}
	selected := make(map[string][]harvest.Resource, len(listed.resources))
	var left []leftOutResource
	for service, resources := range listed.resources {
		fileScope := listed.selectionScope(service, scope)
		r.shared.noteListed(service)
		for _, res := range resources {
			id, importable := importID(res)
			if !importable {
				// importsByDir leaves it out and counts it.
				selected[service] = append(selected[service], res)
				continue
			}
			typ := res.Address.Type
			tags := listed.tagsOf(res)
			if f != nil {
				if k, ok := f.EntryKey(fileScope, typ, id); ok {
					r.shared.noteMatched(k)
				}
			}
			claim := claims[typ+" "+id]
			d := defaults.Decide(f, fileScope, id, selection.Listed{Resource: res, Tags: tags, Claim: claim})
			r.report.AddListed(report.Listed{Scope: scope, Service: service, Type: typ, ID: id, Tags: tags, Team: d.Team, TeamHint: d.TeamHint})
			// What another team owns, or nobody is known to, is never
			// added as a dependency.
			if claim != nil && !claim.Include {
				theirs[typ+" "+id] = true
			}
			if d.Warning != "" && r.report.AddWarning(d.Warning) {
				logging.Warnf("%s", d.Warning)
			}
			if d.Include {
				selected[service] = append(selected[service], res)
				continue
			}
			left = append(left, leftOutResource{service, res, id, d})
		}
	}
	// In a stable order: listed is a map, and the order names data sources.
	sort.Slice(left, func(i, j int) bool {
		if left[i].res.Address.Type != left[j].res.Address.Type {
			return left[i].res.Address.Type < left[j].res.Address.Type
		}
		return left[i].id < left[j].id
	})
	pulled := map[int]bool{}
	if deps != nil {
		pulled = r.dependenciesOf(selected, left, scope, importID, deps, theirs)
	}
	var leftOut []engine.External
	for i, l := range left {
		typ := l.res.Address.Type
		if pulled[i] {
			selected[l.service] = append(selected[l.service], l.res)
			continue
		}
		r.discovered[typ]++
		r.report.Exclude(scope, typ, l.id, report.Decided(l.d.Reason))
		leftOut = append(leftOut, engine.External{Type: typ, ID: l.id, Name: resourceName(nameTag, l.res, listed.tagsOf(l.res))})
	}
	return selected, leftOut
}

// addableDependency reports whether a resource the selection left out,
// for the reason of d, may be added because a selected one refers to it:
// what the selection left out by default may, but not what the user
// excluded (an exclude rule, or an entry that says so: see userExcluded),
// what another state or tool, or the cloud, manages, or what the import's
// scope leaves out, which isn't theirs to import.
func addableDependency(d selection.Decision) bool {
	return d.Reason == report.ReasonSelectionDefaults || d.Reason == report.ReasonSelectionTagsUnread
}

// dependenciesOf returns the indexes of the resources of left that the
// selected resources refer to, which may be added (see addableDependency),
// and records how many in the report and the log.
func (r *Run) dependenciesOf(selected map[string][]harvest.Resource, left []leftOutResource, scope string, importID func(harvest.Resource) (string, bool), deps *dependencyCase, theirs map[string]bool) map[int]bool {
	var chosen []selection.Node
	for _, service := range slices.Sorted(maps.Keys(selected)) {
		for _, res := range selected[service] {
			if id, ok := importID(res); ok {
				chosen = append(chosen, selection.NodeOf(res, id))
			}
		}
	}
	var nodes []selection.Node
	var index []int // the index in left of each node
	for i, l := range left {
		if addableDependency(l.d) && !theirs[l.res.Address.Type+" "+l.id] {
			nodes = append(nodes, selection.NodeOf(l.res, l.id))
			index = append(index, i)
		}
	}
	found, more := selection.Dependencies(chosen, nodes, deps.foldCase, selection.MaxDependencies)
	pulled := map[int]bool{}
	var names []string
	for _, j := range found {
		pulled[index[j]] = true
		names = append(names, left[index[j]].res.Address.Type+" "+left[index[j]].id)
	}
	r.reportExcludedDependencies(chosen, left, found, index, scope, deps)
	where := ""
	if scope != "" {
		where = " in " + scope
	}
	if len(found) > 0 {
		shown := names
		if len(shown) > 10 {
			shown = append(slices.Clone(shown[:10]), fmt.Sprintf("and %d more", len(names)-10))
		}
		w := fmt.Sprintf("--with-dependencies added %d resources the selection left out%s that the resources it keeps refer to: %s", len(found), where, strings.Join(shown, ", "))
		if r.report.AddWarning(w) {
			logging.Infof("%s", w)
		}
	}
	if more {
		w := fmt.Sprintf("--with-dependencies stopped at %d resources%s: the others the selection leaves out stay data sources and variables", selection.MaxDependencies, where)
		if r.report.AddWarning(w) {
			logging.Warnf("%s", w)
		}
	}
	return pulled
}

// addDiscovered adds the listed resources Terraform can import to the
// selection file discover writes, in scope (see discoveryScope), included
// unless the defaults exclude them.
func (r *Run) addDiscovered(listed listing, defaults *selection.Sources, scope string, importID func(harvest.Resource) (string, bool)) {
	r.addDiscoveredIn(listed, defaults, scope, importID, nil)
}

// appScope is the application discover --app scopes the selection file to:
// its seeds, whether it takes what refers to them too, and the ID prefixes
// whose case doesn't count.
type appScope struct {
	seeds      []selection.Seed
	dependents bool
	foldCase   []string
}

// appScopeOf returns the application options names, nil for none. The
// seeds were checked before anything was listed (see checkApp).
func appScopeOf(options Options, foldCase []string) *appScope {
	seeds, _ := selection.ParseSeeds(options.App)
	if len(seeds) == 0 {
		return nil
	}
	return &appScope{seeds: seeds, dependents: options.AppDependents, foldCase: foldCase}
}

// reason is why discover leaves out a resource outside the application.
func (a *appScope) reason() string {
	var seeds []string
	for _, s := range a.seeds {
		seeds = append(seeds, s.Raw)
	}
	named := strings.Join(seeds, ", ")
	if len(seeds) > 3 {
		named = fmt.Sprintf("%s and %d more", strings.Join(seeds[:3], ", "), len(seeds)-3)
	}
	if a.dependents {
		return report.OutsideAppPrefix + "not " + named + ", what they need or what refers to them (--app, --app-dependents)"
	}
	return report.OutsideAppPrefix + "not " + named + " or what they need (--app)"
}

// appListing is what discover lists for --app, across every call of the run
// (see Run.scopeToApp): an application's resources are in more than one
// call's scope, such as an AWS role, which is global, and the instance in
// a region that refers to it, so which are outside the application is
// worked out once, over all of them, after the last call listed.
type appListing struct {
	scope *appScope
	// nodes are the listed resources, and at the index in discoverState.listed
	// of each.
	nodes []selection.AppNode
	at    []int
	// unread are the types of resources listed by their identity, whose
	// tags aren't read (see harvest.ListedByIdentity).
	unread map[string]bool
}

// add adds what a call listed to l, where its resources start at offset
// in discoverState.listed.
func (l *appListing) add(child *appListing, offset int) {
	if child.scope == nil {
		return
	}
	l.join(child.scope)
	l.nodes = append(l.nodes, child.nodes...)
	for _, i := range child.at {
		l.at = append(l.at, i+offset)
	}
	if l.unread == nil {
		l.unread = map[string]bool{}
	}
	maps.Copy(l.unread, child.unread)
}

// join keeps app as the application of l, with the case folding of both.
func (l *appListing) join(app *appScope) {
	if l.scope == nil {
		l.scope = &appScope{seeds: app.seeds, dependents: app.dependents}
	}
	for _, p := range app.foldCase {
		if !slices.Contains(l.scope.foldCase, p) {
			l.scope.foldCase = append(l.scope.foldCase, p)
		}
	}
}

// addDiscoveredIn is addDiscovered, which keeps the listed resources for
// scopeToApp where app, nil for none, scopes the selection file to an
// application.
func (r *Run) addDiscoveredIn(listed listing, defaults *selection.Sources, scope string, importID func(harvest.Resource) (string, bool), app *appScope) {
	for service, resources := range listed.resources {
		for _, res := range resources {
			id, importable := importID(res)
			if !importable {
				continue
			}
			reason := defaults.Reason(res)
			r.listed = append(r.listed, selection.Resource{
				Type:    res.Address.Type,
				ID:      id,
				Name:    res.RawName,
				Scope:   listed.selectionScope(service, scope),
				Service: service,
				Tags:    listed.tagsOf(res),
				Include: reason == "",
				Reason:  reason,
			})
			if app != nil {
				r.app.join(app)
				r.app.nodes = append(r.app.nodes, selection.AppNode{Node: selection.NodeOf(res, id), Tags: listed.tagsOf(res), Account: appAccount(scope)})
				r.app.at = append(r.app.at, len(r.listed)-1)
				if harvest.ListedByIdentity(res) {
					if r.app.unread == nil {
						r.app.unread = map[string]bool{}
					}
					r.app.unread[res.Address.Type] = true
				}
			}
		}
	}
}

// scopeToApp leaves out of the selection file what is outside the
// application --app names, over what every call of the run listed, unless the
// default selection leaves it out for a reason of its own, which says more.
// Which resources are outside is worked out from the listing alone,
// whatever the default selection leaves out: what an application's resource
// refers to is its own too. It is called once the run listed everything,
// and again does no harm.
func (r *Run) scopeToApp() {
	app := r.app.scope
	if app == nil {
		return
	}
	in, found := selection.AppScope(r.app.nodes, app.seeds, app.foldCase, app.dependents)
	for i, ok := range found {
		if ok {
			r.appFound[app.seeds[i].Raw] = true
		}
	}
	reason := app.reason()
	for i, j := range r.app.at {
		if !in[i] && (r.listed[j].Include || r.listed[j].Reason == "") {
			r.listed[j].Include, r.listed[j].Reason = false, reason
		}
	}
	if warning := r.unreadTagsWarning(); warning != "" {
		logging.Warnf("%s", warning)
	}
}

// unreadTagsWarning is the warning that the tag seeds of --app can't match the
// resources listed by their identity, which have no tags to read: what
// refers to such a resource is still the application's, but the resource
// itself is only if an ID seed or what it refers to brings it in.
func (r *Run) unreadTagsWarning() string {
	var types []string
	for typ := range r.app.unread {
		types = append(types, typ)
	}
	if len(types) == 0 {
		return ""
	}
	var tags []string
	for _, s := range r.app.scope.seeds {
		if strings.HasPrefix(s.Raw, selection.TagSeedPrefix) {
			tags = append(tags, s.Raw)
		}
	}
	if len(tags) == 0 {
		return ""
	}
	slices.Sort(types)
	return fmt.Sprintf("--app %s can't match the resources of these types, which Terraform's list resources return without tags: %s; name them by ID or ARN, or through what refers to them", strings.Join(tags, ", "), strings.Join(types, ", "))
}

// unknownSeeds fails a discover whose --app seeds named no listed
// resource, which would write a selection file that includes nothing of
// them.
func (r *Run) unknownSeeds() error {
	seeds, _ := selection.ParseSeeds(r.options.App)
	var unknown []string
	for _, s := range seeds {
		if !r.appFound[s.Raw] {
			unknown = append(unknown, s.Raw)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	why := "check the ID or ARN, the tag, and that --services, --regions and the other scope flags list it"
	if len(r.failures) > 0 {
		why = "some services failed to list, which may be why; " + why
	}
	return fmt.Errorf("--app: no listed resource is %s (%s); no selection file was written", strings.Join(unknown, ", "), why)
}

// selectionPath is the selection file discover writes.
func (r *Run) selectionPath() string {
	if r.options.Selection == "" {
		return DefaultSelectionFile
	}
	return r.options.Selection
}

// noteListed records that a call listed service.
func (s *shared) noteListed(service string) {
	if s == nil {
		return
	}
	s.matchedMu.Lock()
	defer s.matchedMu.Unlock()
	if s.listedServices == nil {
		s.listedServices = map[string]bool{}
	}
	s.listedServices[service] = true
}

// noteMatched records that a call found a listed resource for the entry of
// the selection file with key (see selection.File.EntryKey).
func (s *shared) noteMatched(key string) {
	if s == nil {
		return
	}
	s.matchedMu.Lock()
	defer s.matchedMu.Unlock()
	if s.matchedEntries == nil {
		s.matchedEntries = map[string]bool{}
	}
	s.matchedEntries[key] = true
}

// warnUnmatchedEntries warns of the entries of the selection file the
// import found nothing for, in the services it listed: they decide
// nothing, so the resources they were meant for, if they are listed under
// another scope than the file names, are decided by the file's rules and
// defaults instead. A run that filtered or failed to list in part says
// nothing: what isn't there may be only what it left out.
func (r *Run) warnUnmatchedEntries() {
	if r.options.Selection == "" || r.options.discovers() || len(r.failures) > 0 || len(r.options.filterArgs()) > 0 {
		return
	}
	f, err := r.selectionFile(r.options)
	if err != nil || f == nil {
		return
	}
	s := r.shared
	if s == nil {
		return
	}
	s.matchedMu.Lock()
	matched, services := s.matchedEntries, s.listedServices
	s.matchedMu.Unlock()
	gone := f.Unmatched(func(k string) bool { return matched[k] }, services)
	if len(gone) == 0 {
		return
	}
	var names []string
	for _, e := range gone {
		name := e.Type + " " + e.ID
		if e.Scope != "" {
			name += " in " + e.Scope
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 10 {
		names = append(names[:10], fmt.Sprintf("and %d more", len(gone)-10))
	}
	w := fmt.Sprintf("%d entries of the selection file match no resource this import listed, so they decide nothing: they are gone, or were listed in another account or region than this import covers (%s)", len(gone), strings.Join(names, ", "))
	if r.report.AddWarning(w) {
		logging.Warnf("%s", w)
	}
}

// coverKey is how Run.covered keys a service listed in scope.
func coverKey(scope, service string) string {
	return scope + "\n" + service
}

// cover records that discover listed the services of the call c in its
// scope, and whether it listed them with filters (see covers).
func (r *Run) cover(c *callContext) {
	for _, service := range c.services {
		scope := c.scope
		if c.scopeOf != nil && scope != "" {
			scope = c.scopeOf(service, scope)
		}
		r.covered[coverKey(scope, service)] = true
	}
	r.filtered = r.filtered || len(c.options.filterArgs()) > 0
}

// covers returns a func that reports whether discover listed everything
// that would list an entry of the selection file, so that one it no longer
// found is gone: its service in its scope, listed without filters, or for
// an entry written before entries named their service, its type in its
// scope. With partial set, as after a failed listing, it covers none: what
// didn't list may be only what failed.
func (r *Run) covers(partial bool) func(selection.Resource) bool {
	if partial || r.filtered {
		return func(selection.Resource) bool { return false }
	}
	types := map[string]bool{}
	for _, l := range r.listed {
		types[coverKey(l.Scope, l.Type)] = true
	}
	return func(e selection.Resource) bool {
		if e.Service != "" {
			return r.covered[coverKey(e.Scope, e.Service)]
		}
		return types[coverKey(e.Scope, e.Type)]
	}
}

// writeSelection writes what discover listed; it keeps the entries of the
// file in what it didn't list (see covers), with partial set, as after a
// failed listing, all of them.
func (r *Run) writeSelection(partial bool) error {
	path := r.selectionPath()
	f, err := selection.Load(path)
	if f != nil {
		f.IncludeOwned = r.options.IncludeOwned
		f.OwnerKeys = r.options.OwnerKeys
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f = selection.NewFile(r.listed)
	case err != nil:
		return err
	default:
		// Running discover again: keep the decisions people made, and bring
		// those discover made up to date, where it worked them out again in
		// full: not after a listing that failed in part, such as on tags.
		if !partial {
			f.Refresh = selection.Refresh{State: len(r.options.ManagedState) > 0, Tags: !r.options.IncludeOwned, Defaults: true, App: true, Ownership: true, Narrowed: r.filtered, Ignore: r.ignore != nil}
		}
		added, dropped := f.Merge(r.listed, r.covers(partial))
		switch {
		case partial:
			logging.Infof("updated %s: %d new resources marked new: true for review; the listing failed in part, so the entries it didn't find stay", path, added)
		case r.filtered:
			logging.Infof("updated %s: %d new resources marked new: true for review; listed with filters, so the entries it didn't find stay", path, added)
		default:
			logging.Infof("updated %s: %d new resources marked new: true for review, %d no longer found and dropped; entries of what it didn't list stay", path, added, dropped)
		}
	}
	if err := f.Save(path); err != nil {
		return err
	}
	d := r.summary()
	c := d.DiscoveryCount
	logging.Infof("listed %d resources into %s: %d not managed, %d excluded by default (%d in a Terraform state, %d by Terraform tags, %d by CloudFormation, %d by other tools, %d by the cloud or other defaults); review it, then import with --selection %s",
		c.Listed, path, c.Included, c.Excluded, c.TerraformState, c.TerraformTag, c.CloudFormation, c.OtherTool, c.Cloud, path)
	if len(r.options.App) > 0 {
		logging.Infof("--app: %d of the %d resources listed are in the application and not excluded by default; the others say in their reasons what they are outside of", c.Included, c.Listed)
	}
	if r.options.Format != FormatJSON {
		// JSON has them, by type, scope and owner too.
		for _, line := range tagLines(d) {
			logging.Info(line)
		}
		if line := ownerLine(d); line != "" {
			logging.Info(line)
		}
	}
	for _, line := range r.teamLines(d, path) {
		logging.Info(line)
	}
	r.judgeListed()
	return nil
}

// summary summarises what discover listed, each resource once, as the
// default selection decided it (see report.Discovery).
func (r *Run) summary() *report.Discovery {
	d := report.NewDiscovery(r.selectionPath(), r.options.ReportTags, r.options.OwnerKeys)
	seen := map[string]bool{}
	for _, l := range r.listed {
		k := l.Scope + "\n" + l.Type + " " + l.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		d.Add(l.Scope, l.Type, l.Reason, l.Tags)
		if l.Team != "" {
			d.AddTeam(l.Team, l.Reason)
		}
	}
	for _, err := range r.failures {
		d.Failures = append(d.Failures, err.Error())
	}
	d.Policy = r.policy
	d.Finish()
	return d
}

// tagLines are the log lines of what discover listed by the value of each
// tag key of --report-tags: how much of it no Terraform state, other tool
// or the cloud manages.
func tagLines(d *report.Discovery) []string {
	var lines, parts []string
	key := ""
	flush := func() {
		if key != "" {
			lines = append(lines, "by "+key+": "+strings.Join(parts, ", "))
		}
	}
	for _, t := range d.Tags {
		if t.Key != key {
			flush()
			key, parts = t.Key, nil
		}
		value := t.Value
		if value == "" {
			value = "(not tagged)"
		}
		parts = append(parts, fmt.Sprintf("%s %d of %d not managed", value, t.Included, t.Listed))
	}
	flush()
	return lines
}

// ownerLine is the log line of what discover listed by who owns it, as the
// tags of --owner-keys say, or "" when no listed resource has an owner.
func ownerLine(d *report.Discovery) string {
	parts := make([]string, 0, len(d.Owners))
	for _, o := range d.Owners {
		name := o.Owner
		if name == "" {
			name = "(no owner)"
		}
		parts = append(parts, fmt.Sprintf("%s %d of %d not managed", name, o.Included, o.Listed))
	}
	if len(parts) == 0 {
		return ""
	}
	return "by owner: " + strings.Join(parts, ", ")
}

// backendState is the --managed-state source that stands for the state of
// the configured backend.
const backendState = "backend"

// backendStateSource returns the --managed-state source that stands for
// the state of backend, the configuration file's: every state under its
// key prefix, escaped, as a prefix may hold characters a URL doesn't
// take as they are. Blob Storage is in the cloud ARM_ENVIRONMENT, read
// with getenv, names, as it is to the azurerm backend, whose
// configuration names none (see managed.AzureBlobSuffix).
func backendStateSource(backend *config.Backend, getenv func(string) string) (string, error) {
	switch {
	case backend != nil && backend.S3 != nil:
		s3 := backend.S3
		u := url.URL{Scheme: "s3", Host: s3.Bucket, Path: "/" + s3.KeyPrefix, RawQuery: url.Values{"region": {s3.Region}}.Encode()}
		return u.String(), nil
	case backend != nil && backend.GCS != nil:
		u := url.URL{Scheme: "gs", Host: backend.GCS.Bucket, Path: "/" + backend.GCS.Prefix}
		return u.String(), nil
	case backend != nil && backend.AzureRM != nil:
		az := backend.AzureRM
		suffix, err := managed.AzureBlobSuffix(getenv("ARM_ENVIRONMENT"))
		if err != nil {
			return "", fmt.Errorf("--managed-state=backend: %w", err)
		}
		u := url.URL{Scheme: "https", Host: az.StorageAccountName + "." + suffix, Path: "/" + az.ContainerName + "/" + az.KeyPrefix}
		return u.String(), nil
	}
	return "", errors.New("--managed-state=backend needs an S3, GCS or azurerm backend in the configuration file")
}

// excludeManaged records in defaults the listed resources Terraform
// already manages, according to the state in --managed-state (see
// managed.Load), so that an import leaves them out unless a selection file
// says otherwise. Each source is read with the settings of the provider's
// scope, such as AWS's --profile for state in S3 (see
// harvest.ManagedStateScope).
func excludeManaged(ctx context.Context, run *Run, options Options, listed map[string][]harvest.Resource, defaults *selection.Sources, importID func(harvest.Resource) (string, bool), stated map[string]string) error {
	if len(options.ManagedState) == 0 {
		return nil
	}
	resolved := make([]string, 0, len(options.ManagedState))
	for _, s := range options.ManagedState {
		if s != backendState {
			resolved = append(resolved, options.managedStateSource(s))
			continue
		}
		source, err := backendStateSource(run.backend, os.Getenv)
		if err != nil {
			return err
		}
		resolved = append(resolved, options.managedStateSource(source))
	}
	// Every account and region of the command reads the same state.
	state, err := run.shared.managedState(ctx, resolved, options.ManagedStores)
	if err != nil {
		return err
	}
	// A root generated again keeps what it has: left out of it, its
	// resource blocks would go, and a plan on its state would destroy
	// what they manage. What the root's own state has is the root's too,
	// at the address the state has it (see shared.previousAddressesOf).
	var held map[engine.External]string
	var own map[string]string
	if (options.Roots == RootsRegenerate || options.Resume) && options.Out != "" {
		var dirs []string
		if held, dirs, err = run.outputIndex(options.Out).generatedResources(); err != nil {
			return err
		}
		own = ownStates(options.Out, dirs, run.backend)
	}
	// What the state of an environment of a root environments share has
	// is that root's: its stack merges again from the environments' roots
	// generated with it (see adoptedCheckpoint). With --incremental alone,
	// only where no merge checkpoint keeps those roots: the import adds to
	// the kept ones otherwise, which have it.
	var mergedOwn map[string]mergedState
	if options.readsEarlierRoots() && options.Out != "" {
		if mergedOwn, err = mergedOwnStates(run.outputIndex(options.Out), options.Roots != RootsRegenerate && !options.Resume); err != nil {
			return err
		}
	}
	for _, resources := range listed {
		for _, res := range resources {
			id, _ := importID(res)
			found, ok := state.Find(res.Address.Type, id, res.Observed.ID)
			if !ok {
				continue
			}
			if dir, ok := own[stateLocation(found.Where)]; ok {
				if stated != nil {
					stated[res.Address.Type+" "+id] = "the state " + found.Where
				}
				// An address of another type would move it to a resource
				// of another type, which a moved block can't.
				if id != "" && found.Address != "" && found.Type == res.Address.Type {
					run.shared.recordStated(dir, engine.Managed{Type: res.Address.Type, ID: id, Address: found.Address})
				}
				continue
			}
			if _, ok := mergedOwn[stateLocation(found.Where)]; ok {
				if stated != nil {
					stated[res.Address.Type+" "+id] = "the state " + found.Where
				}
				continue
			}
			if dir, ok := held[engine.ResourceKey(res.Address.Type, id)]; ok {
				logging.Warnf("%s %s is in the state %s, and in %s, which an earlier import generated: it stays in that root, which would destroy it if generated again without it", res.Address.Type, id, found.Where, relativePath(options.Out, dir))
				continue
			}
			defaults.Managed(res, found.Where)
		}
	}
	return nil
}

// ownStates returns the root of dirs whose own state each state location
// (see stateLocation) is: its local terraform.tfstate, and the state
// backend, the configured backend, if any, keeps for a root with a
// backend.tf. The states of other workspaces aren't the root's; those of
// the environments of a root environments share are that root's (see
// mergedOwnStates).
func ownStates(out string, dirs []string, backend *config.Backend) map[string]string {
	own := map[string]string{}
	for _, dir := range dirs {
		own[stateLocation(filepath.Join(dir, localStateFile))] = dir
		if backend == nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, BackendFileName)); err == nil {
			if location := backend.StateURL(relativePath(out, dir)); location != "" {
				own[location] = dir
			}
		}
	}
	return own
}

// localStateFile is the state of a root applied without a backend.
const localStateFile = "terraform.tfstate"

// stateLocation returns where, a state managed.Load read, as ownStates
// names roots' states: a URL as it is, and a file by its absolute path.
func stateLocation(where string) string {
	if strings.Contains(where, "://") {
		return where
	}
	if abs, err := filepath.Abs(where); err == nil {
		return abs
	}
	return filepath.Clean(where)
}

// discoveryScope names where provider lists, as the roots are laid out:
// the provider's directory (see providerDir), account and region
// (aws/123456789012/eu-west-2), or "" if the provider has no scope. A
// provider that has one but can't say it fails the call: with "" the
// selection would match the entries of any other account or region.
func discoveryScope(ctx context.Context, provider harvest.Provider) (string, error) {
	withScope, ok := provider.(harvest.ProviderWithScope)
	if !ok {
		return "", nil
	}
	account, region, err := withScope.Scope(ctx)
	if err != nil {
		return "", fmt.Errorf("%s: which account and region the resources are in: %w", provider.Name(), err)
	}
	return providerDir(provider) + "/" + account + "/" + region, nil
}

// appAccount returns the provider and account, subscription or project of a
// scope as discoveryScope names it (aws/123456789012/eu-west-2), which is
// what --app follows a reference within; a scope that names no account is
// its own.
func appAccount(scope string) string {
	if parts := strings.SplitN(scope, "/", 3); len(parts) == 3 {
		return parts[0] + "/" + parts[1]
	}
	return scope
}

// userExcluded reports whether d is the user's own exclusion, by a rule of
// the selection file or by an entry that says so: --with-dependencies
// doesn't override it (see addableDependency).
func userExcluded(d selection.Decision) bool {
	return d.Reason == report.ReasonSelectionEntry || d.Reason == report.ReasonSelectionRule
}

// reportExcludedDependencies warns of the resources the selected ones, and
// those --with-dependencies added (found, as indexes of the nodes, which
// index maps to left), refer to and the user excluded, which therefore
// stay out, for a data source or a variable.
func (r *Run) reportExcludedDependencies(chosen []selection.Node, left []leftOutResource, found, index []int, scope string, deps *dependencyCase) {
	for _, j := range found {
		l := left[index[j]]
		chosen = append(chosen, selection.NodeOf(l.res, l.id))
	}
	var nodes []selection.Node
	var at []int // the index in left of each node
	for i, l := range left {
		if userExcluded(l.d) {
			nodes = append(nodes, selection.NodeOf(l.res, l.id))
			at = append(at, i)
		}
	}
	skipped, _ := selection.Dependencies(chosen, nodes, deps.foldCase, selection.MaxDependencies)
	if len(skipped) == 0 {
		return
	}
	var names []string
	for _, j := range skipped {
		names = append(names, left[at[j]].res.Address.Type+" "+left[at[j]].id)
	}
	where := ""
	if scope != "" {
		where = " in " + scope
	}
	if len(names) > 10 {
		names = append(slices.Clone(names[:10]), fmt.Sprintf("and %d more", len(names)-10))
	}
	w := fmt.Sprintf("--with-dependencies kept out %d resources%s that the resources it keeps refer to, because the selection file excludes them: %s", len(skipped), where, strings.Join(names, ", "))
	if r.report.AddWarning(w) {
		logging.Infof("%s", w)
	}
}
