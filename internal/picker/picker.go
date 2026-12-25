// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package picker is an interactive terminal picker for a selection file:
// a tree of the listed resources by scope (provider, account and region)
// and type, to include or exclude one at a time or a group at once, with a
// live summary of what an import would bring under Terraform.
package picker

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// Run lets people edit f, read from path, in the terminal, and saves it to
// path if they ask to. It reports whether it saved.
func Run(path string, f *selection.File, reg *adapters.Registry) (bool, error) {
	final, err := tea.NewProgram(New(path, f, reg)).Run()
	if err != nil {
		return false, err
	}
	m, ok := final.(*Model)
	if !ok {
		return false, fmt.Errorf("picker: unexpected model %T", final)
	}
	return m.saved, m.err
}

// Model is the picker's state.
type Model struct {
	path string
	file *selection.File
	// calls has, by anchor type, the curated module a resource of that type
	// may become a call of.
	calls map[string]string

	expanded  map[string]bool // group keys (see row)
	cursor    int
	offset    int // first row shown
	height    int // rows the tree may take
	search    string
	searching bool
	onlyNew   bool
	// byTeam groups the tree by the ownership section's teams rather than
	// by scope.
	byTeam bool
	// withScopes is whether the file lists more than one scope; the tree
	// then starts with them. The resources never change, only their
	// decisions.
	withScopes bool
	// shownRows caches rows until what it depends on changes (see
	// invalidate).
	shownRows  []row
	rowsCached bool

	changed     bool
	confirmQuit bool
	saved       bool
	err         error
}

// New returns a picker of f, which it saves to path, with the calls of the
// curated modules of reg (the built-in ones for nil) to show.
func New(path string, f *selection.File, reg *adapters.Registry) *Model {
	if reg == nil {
		reg = adapters.Builtin()
	}
	m := &Model{path: path, file: f, calls: map[string]string{}, expanded: map[string]bool{}, height: 20}
	for _, provider := range reg.Providers() {
		for _, a := range reg.For(provider) {
			if _, ok := m.calls[a.Anchor]; !ok {
				m.calls[a.Anchor] = a.Source
			}
		}
	}
	scopes := m.scopes()
	for _, scope := range scopes {
		m.expanded[scopeKey(scope)] = true
	}
	m.withScopes = len(scopes) > 1
	return m
}

// row is a line of the tree: a scope, a type in a scope, or a resource.
type row struct {
	key       string // group key, or "" for a resource
	depth     int
	label     string
	resources []int // indexes into file.Resources, shown ones only
}

func scopeKey(scope string) string     { return "scope\x00" + scope }
func typeKey(scope, typ string) string { return "type\x00" + scope + "\x00" + typ }
func (r row) group() bool              { return r.key != "" }
func scopeLabel(scope string) string {
	if scope == "" {
		return "(no scope recorded)"
	}
	return scope
}

// scopes returns the scopes of the file's resources, sorted.
func (m *Model) scopes() []string {
	seen := map[string]bool{}
	var scopes []string
	for _, r := range m.file.Resources {
		if !seen[r.Scope] {
			seen[r.Scope] = true
			scopes = append(scopes, r.Scope)
		}
	}
	sort.Strings(scopes)
	return scopes
}

// shown reports whether the filters let a resource through.
func (m *Model) shown(r selection.Resource) bool {
	if m.onlyNew && !r.New {
		return false
	}
	if m.search == "" {
		return true
	}
	if lower := strings.ToLower(m.search); !strings.Contains(lower, "=") && !strings.Contains(lower, ownerTerm) && !strings.Contains(lower, teamTerm) {
		return matchesText(r, strings.ToLower(m.search))
	}
	// key=value terms filter by tag and owner:value by owner, all of them;
	// other terms search.
	for _, term := range strings.Fields(strings.ToLower(m.search)) {
		if value, isOwner := strings.CutPrefix(term, ownerTerm); isOwner {
			if !m.matchesOwner(r, value) {
				return false
			}
			continue
		}
		if value, isTeam := strings.CutPrefix(term, teamTerm); isTeam {
			if value == "" && r.Team != "" || !strings.Contains(strings.ToLower(r.Team), value) {
				return false
			}
			continue
		}
		key, value, isTag := strings.Cut(term, "=")
		if !isTag || key == "" {
			if !matchesText(r, term) {
				return false
			}
			continue
		}
		if !matchesTag(r.Tags, key, value) {
			return false
		}
	}
	return true
}

// ownerTerm starts a search term that filters by owner, as a selection
// rule's owner does.
const ownerTerm = "owner:"

// teamTerm starts a search term that filters by the ownership section's
// team.
const teamTerm = "team:"

// teamLabel is the group of an entry in the tree by team.
func teamLabel(r selection.Resource) string {
	switch {
	case r.Team != "":
		return "team " + logging.Printable(r.Team)
	case report.OwnerOf(r.Reason) == report.OwnerUnclear:
		return "owner unclear"
	}
	return "no team"
}

// hasTeams reports whether the ownership section said anything of the
// file's entries.
func (m *Model) hasTeams() bool {
	return slices.ContainsFunc(m.file.Resources, func(r selection.Resource) bool {
		return r.Team != "" || report.OwnerOf(r.Reason) == report.OwnerUnclear
	})
}

// owner returns who owns the resource, as its tags say (see
// report.TagOwner), by the file's owner keys, or "" if nobody.
func (m *Model) owner(r selection.Resource) string {
	return report.TagOwner(r.Tags, m.file.OwnerKeys)
}

// matchesOwner reports whether the resource's owner has value, in lower
// case, in it; with value "", whether it has no owner.
func (m *Model) matchesOwner(r selection.Resource, value string) bool {
	owner := m.owner(r)
	if value == "" {
		return owner == ""
	}
	return strings.Contains(strings.ToLower(owner), value)
}

// matchesText reports whether needle, in lower case, is part of the
// resource's type, ID, name, note, reason or tags.
func matchesText(r selection.Resource, needle string) bool {
	for _, s := range []string{r.Type, r.ID, r.Name, r.Note, r.Reason} {
		if strings.Contains(strings.ToLower(s), needle) {
			return true
		}
	}
	for k, v := range r.Tags {
		if strings.Contains(strings.ToLower(k+"="+v), needle) {
			return true
		}
	}
	return false
}

// matchesTag reports whether tags has key with a value that value, in lower
// case, is part of; with value "", whether tags lacks key. Keys match
// whatever their case.
func matchesTag(tags map[string]string, key, value string) bool {
	for k, v := range tags {
		if strings.ToLower(k) == key {
			return value != "" && strings.Contains(strings.ToLower(v), value)
		}
	}
	return value == ""
}

// rows lays out the tree: scopes, if there is more than one, then types,
// then resources, as far as their groups are expanded. A search expands
// every group with a match. The rows are worked out again only after
// the search, the new filter, a group or a resource's new mark changes.
func (m *Model) rows() []row {
	if !m.rowsCached {
		m.shownRows, m.rowsCached = m.layout(), true
	}
	return m.shownRows
}

// invalidate makes rows lay out the tree again.
func (m *Model) invalidate() {
	m.rowsCached = false
}

// layout lays out the tree for rows.
func (m *Model) layout() []row {
	byScope := map[string]map[string][]int{}
	for i, r := range m.file.Resources {
		if !m.shown(r) {
			continue
		}
		group := r.Scope
		if m.byTeam {
			group = teamLabel(r)
		}
		if byScope[group] == nil {
			byScope[group] = map[string][]int{}
		}
		byScope[group][r.Type] = append(byScope[group][r.Type], i)
	}
	scopes := make([]string, 0, len(byScope))
	for s := range byScope {
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	open := func(key string) bool { return m.expanded[key] || m.search != "" }

	var rows []row
	for _, scope := range scopes {
		types := make([]string, 0, len(byScope[scope]))
		var all []int
		for t, indexes := range byScope[scope] {
			types = append(types, t)
			all = append(all, indexes...)
		}
		sort.Strings(types)
		sort.Ints(all)
		depth := 0
		if m.withScopes || m.byTeam {
			rows = append(rows, row{key: scopeKey(scope), label: scopeLabel(scope), resources: all})
			if !open(scopeKey(scope)) {
				continue
			}
			depth = 1
		}
		for _, t := range types {
			indexes := byScope[scope][t]
			sort.Slice(indexes, func(a, b int) bool {
				return m.file.Resources[indexes[a]].ID < m.file.Resources[indexes[b]].ID
			})
			rows = append(rows, row{key: typeKey(scope, t), depth: depth, label: t, resources: indexes})
			if !open(typeKey(scope, t)) {
				continue
			}
			for _, i := range indexes {
				r := m.file.Resources[i]
				// Drawn as the cloud names them, which may hold an escape
				// sequence the terminal would act on.
				label := logging.Printable(r.ID)
				if r.Name != "" && r.Name != r.ID {
					label += "  " + logging.Printable(r.Name)
				}
				rows = append(rows, row{depth: depth + 1, label: label, resources: []int{i}})
			}
		}
	}
	return rows
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// Header, blank lines, summary and help take the rest.
		m.height = max(msg.Height-8, 3)
		m.scroll()
	case tea.KeyPressMsg:
		if m.key(msg.String(), msg.Text) {
			return m, tea.Quit
		}
	}
	return m, nil
}

// key handles a key press, by name (such as "down", "space" or "q") and
// the text it types, and reports whether to quit.
func (m *Model) key(name, text string) bool {
	if name == "ctrl+c" {
		return true
	}
	if m.searching {
		m.searchKey(name, text)
		return false
	}
	quitting := m.confirmQuit
	m.confirmQuit = false
	if m.browseKey(name, m.rows(), quitting) {
		return true
	}
	m.scroll()
	return false
}

// searchKey handles a key press while the search is being typed: enter
// keeps it, escape drops it, backspace deletes a character and any other
// key types its text.
func (m *Model) searchKey(name, text string) {
	switch name {
	case "enter":
		m.searching = false
	case "esc":
		m.searching, m.search = false, ""
	case "backspace":
		// One character, which may take more than a byte.
		_, size := utf8.DecodeLastRuneInString(m.search)
		m.search = m.search[:len(m.search)-size]
	default:
		if text != "" {
			m.search += text
		}
	}
	m.cursor = 0
	m.invalidate()
	m.scroll()
}

// browseKey handles a key press on the rows, which quitting says a first
// press of q has already asked to quit on, and reports whether to quit.
func (m *Model) browseKey(name string, rows []row, quitting bool) bool {
	switch name {
	case "up", "k":
		m.cursor--
	case "down", "j":
		m.cursor++
	case "pgup":
		m.cursor -= m.height
	case "pgdown":
		m.cursor += m.height
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(rows) - 1
	case "right", "l":
		m.setExpanded(rows, true)
	case "left", "h":
		m.setExpanded(rows, false)
	case "enter":
		m.enter(rows)
	case "space":
		m.toggle(rows)
	case "a", "n":
		m.includeAll(rows, name == "a")
	case "/":
		m.searching = true
	case "esc":
		m.search = ""
		m.invalidate()
	case "u":
		m.onlyNew = !m.onlyNew
		m.cursor = 0
		m.invalidate()
	case "t":
		if !m.hasTeams() {
			return false
		}
		m.byTeam = !m.byTeam
		if m.byTeam {
			for _, r := range m.file.Resources {
				m.expanded[scopeKey(teamLabel(r))] = true
			}
		}
		m.cursor = 0
		m.invalidate()
	case "s":
		if err := m.file.Save(m.path); err != nil {
			m.err = err
			return true
		}
		m.saved = true
		return true
	case "q":
		if !m.changed || quitting {
			return true
		}
		m.confirmQuit = true
	}
	return false
}

// enter expands or collapses the group at the cursor, or toggles the
// resource there.
func (m *Model) enter(rows []row) {
	if m.cursor < len(rows) && rows[m.cursor].group() {
		m.expanded[rows[m.cursor].key] = !m.expanded[rows[m.cursor].key]
		m.invalidate()
	} else {
		m.toggle(rows)
	}
}

// includeAll includes the resources of every top-level row, or excludes
// them.
func (m *Model) includeAll(rows []row, include bool) {
	var all []int
	for _, r := range rows {
		if r.depth == 0 {
			all = append(all, r.resources...)
		}
	}
	m.include(all, include)
}

// setExpanded expands or collapses the group at the cursor; collapsing a
// resource collapses its group.
func (m *Model) setExpanded(rows []row, open bool) {
	if m.cursor >= len(rows) {
		return
	}
	r := rows[m.cursor]
	if r.group() {
		m.expanded[r.key] = open
		m.invalidate()
		return
	}
	if open {
		return
	}
	for i := m.cursor - 1; i >= 0; i-- {
		if rows[i].group() && rows[i].depth < r.depth {
			m.expanded[rows[i].key] = false
			m.invalidate()
			m.cursor = i
			return
		}
	}
}

// toggle includes the resources of the row at the cursor, or excludes them
// if they are all included already.
func (m *Model) toggle(rows []row) {
	if m.cursor >= len(rows) {
		return
	}
	indexes := rows[m.cursor].resources
	m.include(indexes, m.state(indexes) != stateAll)
}

// include sets whether to import the resources at indexes. Deciding
// reviews them: they lose their new mark.
func (m *Model) include(indexes []int, include bool) {
	for _, i := range indexes {
		r := &m.file.Resources[i]
		if r.Include != include || r.New {
			m.changed = true
		}
		// Excluding what a person had included of another team's is theirs:
		// with the team's reason the next discover would decide it again.
		// The same goes for one an ignore list left out, which restoring it
		// would otherwise include.
		if !include && (report.OwnerOf(r.Reason) == report.OwnerTeam || selection.IsIgnored(r.Reason)) {
			r.Reason = report.ReasonSelectionEntry
		}
		r.Include, r.New = include, false
	}
	// Losing the new mark can hide a resource from the new filter.
	m.invalidate()
}

// scroll keeps the cursor on a row, and in view.
func (m *Model) scroll() {
	n := len(m.rows())
	m.cursor = min(max(m.cursor, 0), max(n-1, 0))
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.height {
		m.offset = m.cursor - m.height + 1
	}
	m.offset = min(m.offset, max(n-m.height, 0))
}

type state int

const (
	stateNone state = iota
	stateSome
	stateAll
)

func (m *Model) state(indexes []int) state {
	included := 0
	for _, i := range indexes {
		if m.file.Resources[i].Include {
			included++
		}
	}
	switch {
	case included == 0:
		return stateNone
	case included == len(indexes):
		return stateAll
	}
	return stateSome
}

var (
	titleStyle  = lipgloss.NewStyle().Bold(true)
	cursorStyle = lipgloss.NewStyle().Reverse(true)
	faintStyle  = lipgloss.NewStyle().Faint(true)
	newStyle    = lipgloss.NewStyle().Bold(true)
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render draws the picker: title, tree, summary and keys.
func (m *Model) render() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("arkwarden-import pick: "+m.path) + "\n")
	switch {
	case m.searching:
		b.WriteString("search: " + m.search + "▏\n")
	case m.search != "" || m.onlyNew:
		var filters []string
		if m.search != "" {
			filters = append(filters, fmt.Sprintf("matching %q", m.search))
		}
		if m.onlyNew {
			filters = append(filters, "new only")
		}
		b.WriteString(faintStyle.Render("showing "+strings.Join(filters, ", ")+" (esc clears the search, u the new filter)") + "\n")
	default:
		b.WriteString("\n")
	}
	rows := m.rows()
	if len(rows) == 0 {
		b.WriteString(faintStyle.Render("  nothing matches") + "\n")
	}
	for i := m.offset; i < len(rows) && i < m.offset+m.height; i++ {
		line := m.renderRow(rows[i])
		if i == m.cursor {
			line = cursorStyle.Render(line)
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("\n" + m.summary() + "\n")
	switch {
	case m.confirmQuit:
		b.WriteString(newStyle.Render("Unsaved changes: s saves them, q again discards them.") + "\n")
	case m.searching:
		b.WriteString(faintStyle.Render("type to search, key=value for a tag (key= for untagged), owner:name for an owner (owner: for none) · enter done · esc clear") + "\n")
	default:
		help := "↑↓ move · → ← open, close · space include/exclude · a/n all/none shown · / search · u new only · s save · q quit"
		if m.hasTeams() {
			help = strings.Replace(help, "u new only", "u new only · t by team", 1)
		}
		b.WriteString(faintStyle.Render(help) + "\n")
	}
	return b.String()
}

func (m *Model) renderRow(r row) string {
	box := map[state]string{stateNone: "[ ]", stateSome: "[-]", stateAll: "[x]"}[m.state(r.resources)]
	indent := strings.Repeat("  ", r.depth)
	if r.group() {
		arrow := "▸"
		if m.expanded[r.key] || m.search != "" {
			arrow = "▾"
		}
		return fmt.Sprintf("%s%s %s %s %s", indent, arrow, box, r.label, faintStyle.Render(fmt.Sprintf("(%d/%d)", m.included(r.resources), len(r.resources))))
	}
	res := m.file.Resources[r.resources[0]]
	line := fmt.Sprintf("%s  %s %s", indent, box, r.label)
	if res.New {
		line += " " + newStyle.Render("new")
	}
	if owner := m.owner(res); owner != "" {
		line += " " + faintStyle.Render("· owner "+logging.Printable(owner))
	}
	deny, warn := policyBadges(res.Policy)
	if deny != "" {
		line += " " + newStyle.Render(deny)
	}
	if warn != "" {
		line += " " + warn
	}
	if res.Team != "" {
		line += " " + faintStyle.Render("· team "+logging.Printable(res.Team))
	}
	if res.TeamHint != "" {
		line += " " + faintStyle.Render("· probably "+logging.Printable(res.TeamHint))
	}
	if res.Reason != "" {
		line += " " + faintStyle.Render("· "+logging.Printable(res.Reason))
	}
	return line
}

// policyBadges says in plain text what the policies found about an entry,
// by the rules that found it: "deny owner-tag, region" and "warn
// wanted-tag", each empty when the entry has no finding of that level.
// Findings are advice: a badge never changes whether the entry is
// included.
func policyBadges(findings []selection.PolicyFinding) (deny, warn string) {
	var denied, warned []string
	for _, f := range findings {
		rule := logging.Printable(f.Rule)
		switch f.Level {
		case "deny":
			if !slices.Contains(denied, rule) {
				denied = append(denied, rule)
			}
		case "warn":
			if !slices.Contains(warned, rule) {
				warned = append(warned, rule)
			}
		}
	}
	if len(denied) > 0 {
		deny = "deny " + strings.Join(denied, ", ")
	}
	if len(warned) > 0 {
		warn = "warn " + strings.Join(warned, ", ")
	}
	return deny, warn
}

func (m *Model) included(indexes []int) int {
	n := 0
	for _, i := range indexes {
		if m.file.Resources[i].Include {
			n++
		}
	}
	return n
}

// summary says what an import of the selection would bring under
// Terraform: how many resources, into how many roots, how many of them may
// become curated module calls, and what is left to review.
func (m *Model) summary() string {
	included, newCount := 0, 0
	denied, warned := 0, 0
	scopes := map[string]bool{}
	calls := map[string]int{}
	for _, r := range m.file.Resources {
		if r.New {
			newCount++
		}
		if !r.Include {
			continue
		}
		included++
		scopes[r.Scope] = true
		if deny, warn := policyBadges(r.Policy); deny != "" {
			denied++
		} else if warn != "" {
			warned++
		}
		if source, ok := m.calls[r.Type]; ok {
			calls[source]++
		}
	}
	parts := []string{fmt.Sprintf("%d of %d resources selected", included, len(m.file.Resources))}
	if !scopes[""] && len(scopes) > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", len(scopes), plural(len(scopes), "root", "roots")))
	}
	sources := make([]string, 0, len(calls))
	for s := range calls {
		sources = append(sources, s)
	}
	sort.Strings(sources)
	for _, s := range sources {
		parts = append(parts, fmt.Sprintf("up to %d %s of %s", calls[s], plural(calls[s], "call", "calls"), s))
	}
	if newCount > 0 {
		parts = append(parts, fmt.Sprintf("%d new to review", newCount))
	}
	if denied > 0 {
		parts = append(parts, fmt.Sprintf("%d break policy", denied))
	}
	if warned > 0 {
		parts = append(parts, fmt.Sprintf("%d with policy warnings", warned))
	}
	if m.changed {
		parts = append(parts, "unsaved changes")
	}
	return strings.Join(parts, " · ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
