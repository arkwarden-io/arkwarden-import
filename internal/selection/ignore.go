// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/pkg/secretscan"
)

// IgnoreVersion is the ignore list's format version.
const IgnoreVersion = 1

// The most of an ignore list that is read.
const (
	maxIgnoreBytes   = 32 << 20
	maxIgnoreEntries = 100000
)

// Ignored is a resource not to import: its cloud, as the OCSF inventory
// names it (AWS, Azure or GCP), its account, subscription or project, its
// Terraform type and its ID, and the other ID the inventory had for it.
type Ignored struct {
	Provider string `json:"provider"`
	Account  string `json:"account"`
	Type     string `json:"type"`
	ID       string `json:"id"`
	// Alt is the inventory's second ID, such as the import ID of a
	// resource whose ID is its ARN; "" for none. Either one matches.
	Alt string `json:"alt,omitempty"`
}

// IgnoreList is the resources not to import (--ignore), which ArkWarden
// Cloud keeps.
type IgnoreList struct {
	entries []Ignored
	// HashKey is the key the inventory the list was made from hashed its
	// IDs with (export --hash-ids), so that hashed entries match too; nil
	// for none.
	HashKey []byte
}

// Len is the number of entries.
func (l *IgnoreList) Len() int { return len(l.entries) }

// LoadIgnore reads and checks the ignore list at path: the JSON document
// GET /api/v1/import/ignored answers, with all its pages in one.
func LoadIgnore(path string) (*IgnoreList, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxIgnoreBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(content) > maxIgnoreBytes {
		return nil, fmt.Errorf("%s: the ignore list is larger than %d MB", path, maxIgnoreBytes>>20)
	}
	l, err := parseIgnore(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return l, nil
}

func parseIgnore(content []byte) (*IgnoreList, error) {
	var doc struct {
		Version   int        `json:"version"`
		Resources *[]Ignored `json:"resources"`
		Next      *string    `json:"next"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(content)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("not an ignore list: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not an ignore list: there is more after the document")
	}
	switch {
	case doc.Version != IgnoreVersion:
		return nil, fmt.Errorf("version %d isn't supported; this arkwarden-import reads version %d", doc.Version, IgnoreVersion)
	case doc.Resources == nil:
		return nil, errors.New("resources is missing")
	case doc.Next != nil:
		return nil, errors.New("next is set: this is one page of the list, not all of it")
	case len(*doc.Resources) > maxIgnoreEntries:
		return nil, fmt.Errorf("resources has more than %d entries", maxIgnoreEntries)
	}
	for i, r := range *doc.Resources {
		if !slices.Contains([]string{"AWS", "Azure", "GCP"}, r.Provider) {
			return nil, fmt.Errorf("resources[%d].provider: %q isn't one of AWS, Azure and GCP", i, r.Provider)
		}
		if r.Account == "" || r.Type == "" || r.ID == "" {
			return nil, fmt.Errorf("resources[%d]: account, type and id are required", i)
		}
	}
	return &IgnoreList{entries: *doc.Resources}, nil
}

// CloudOfScope names the cloud and account of a scope such as
// aws/123456789012/eu-west-2 as an ignore list does; "" for one without.
func CloudOfScope(scope string) (provider, account string) {
	parts := strings.SplitN(scope, "/", 3)
	if len(parts) != 3 {
		return "", ""
	}
	switch parts[0] {
	case "aws":
		return "AWS", parts[1]
	case "azure", "azurerm":
		return "Azure", parts[1]
	case "google", "gcp":
		return "GCP", parts[1]
	}
	return "", ""
}

// parentName is a resource another is a part of, as the part's own listing
// names it, whether or not it was listed.
type parentName struct{ typ, name string }

// parentNames returns what it may be a part of, by what it says itself
// (see PartOf).
func parentNames(it OwnedItem) []parentName {
	var out []parentName
	if l, ok := parts[it.Type]; ok {
		if l.attr != "" {
			out = append(out, parentName{l.parent, it.Attributes[l.attr]})
		} else {
			for _, id := range it.IDs {
				name, has := strings.CutPrefix(id, l.prefix)
				if !has {
					continue
				}
				if at := strings.Index(name, l.sep); l.sep != "" && at >= 0 {
					if l.last {
						at = strings.LastIndex(name, l.sep)
					}
					name = name[:at]
				}
				out = append(out, parentName{l.parent, name})
			}
		}
	}
	if typ, ok := namedAfter[it.Type]; ok {
		for _, id := range it.IDs {
			out = append(out, parentName{typ, id})
			if sep := strings.IndexAny(id, ":,|"); sep > 0 {
				out = append(out, parentName{typ, id[:sep]})
			}
		}
	}
	// Google Cloud's IAM grants are imported by the resource they are on,
	// then the role and the member.
	if kind, _, ok := strings.Cut(it.Type, "_iam_"); ok && strings.HasPrefix(it.Type, "google_") && !containers[kind] && len(it.IDs) > 0 {
		on, _, _ := strings.Cut(it.IDs[0], " ")
		out = append(out, parentName{kind, on}, parentName{kind, strings.TrimPrefix(on, "b/")})
	}
	return out
}

// ignoredID is one ID of an ignore list's entry, as a listed resource is
// looked up.
type ignoredID struct{ provider, account, typ, id string }

// arnRegion is the region the ARN id names; "" where it is no ARN, or one
// that names none, as a role's or a bucket's.
func arnRegion(id string) string {
	p := strings.SplitN(id, ":", 6)
	if len(p) != 6 || p[0] != "arn" || p[3] == "global" {
		return ""
	}
	return p[3]
}

// Of reports which of items, all a listing holds, the list leaves out: what
// it names, by cloud, account, type and either of its IDs against the import
// ID (or the ID the lister found, or the ARN), and the parts of those (see
// parentsOf). Where an entry's ID is an ARN that names a region, its other ID
// matches in that region alone: another region has its own resource of the
// name. foldCase are the starts of the IDs whose letters' case doesn't
// count; an account's never does.
func (l *IgnoreList) Of(items []OwnedItem, foldCase []string) []bool {
	// The regions each ID is listed for; "" for any.
	listed := make(map[ignoredID][]string, len(l.entries))
	for _, e := range l.entries {
		for _, id := range []string{e.ID, e.Alt} {
			if id == "" {
				continue
			}
			region := ""
			if id != e.ID {
				region = arnRegion(e.ID)
			}
			k := ignoredID{e.Provider, strings.ToLower(e.Account), e.Type, foldKey(id, foldCase)}
			listed[k] = append(listed[k], region)
		}
	}
	names := func(scope, typ, id string) bool {
		provider, account := CloudOfScope(scope)
		account = strings.ToLower(account)
		if provider == "" || id == "" {
			return false
		}
		regions := listed[ignoredID{provider, account, typ, foldKey(id, foldCase)}]
		if l.HashKey != nil {
			regions = append(slices.Clip(regions), listed[ignoredID{provider, account, typ, secretscan.HashID(l.HashKey, id)}]...)
		}
		in := scope[strings.LastIndex(scope, "/")+1:]
		return slices.ContainsFunc(regions, func(r string) bool { return r == "" || r == in || in == "global" })
	}
	out := make([]bool, len(items))
	for i, it := range items {
		for _, id := range append(slices.Clone(it.IDs), it.Attributes["arn"]) {
			out[i] = out[i] || names(it.Scope, it.Type, id)
		}
		for _, p := range parentNames(it) {
			out[i] = out[i] || names(it.Scope, p.typ, p.name)
		}
	}
	parents := parentsOf(items, foldCase)
	for i := range items {
		for p, seen := parents[i], 0; !out[i] && p >= 0 && seen < len(items); p, seen = parents[p], seen+1 {
			out[i] = out[p]
		}
	}
	return out
}

// includedBefore is how the reason of an ignored entry goes on where the
// entry was included by a person, so that restoring it includes it again,
// with the reason it had, which follows ": ".
const includedBefore = "; included before"

// IsIgnored reports whether reason says an ignore list left the resource
// out: the reason ignoreEntry writes, and no other, so that what a person
// writes instead is theirs.
func IsIgnored(reason string) bool {
	return reason == report.ReasonIgnored || strings.HasPrefix(reason, report.ReasonIgnored+includedBefore)
}

// keptByPerson reports whether the ignored entry r stays left out once it is
// restored, as a person wrote a note on it: one that had a note before it was
// ignored says it was included before.
func keptByPerson(r Resource) bool {
	_, included := restoredInclude(r.Reason)
	return r.Note != "" && !included
}

// restoredInclude returns the reason an ignored entry had when a person had
// it included, and whether one did.
func restoredInclude(reason string) (string, bool) {
	before, ok := strings.CutPrefix(reason, report.ReasonIgnored+includedBefore)
	return strings.TrimPrefix(before, ": "), ok
}

// ignoreEntry writes on entry m that the ignore list leaves it out. What a
// person or a rule already leaves out stays as it is, as does the note.
func (f *File) ignoreEntry(m *Resource) {
	if IsIgnored(m.Reason) {
		if !m.Include {
			return
		}
		// A person included it while it is still ignored.
		m.Reason = ""
	}
	reason := report.ReasonIgnored
	switch {
	case !m.Include:
		if m.Note != "" || m.Reason == "" || owned(m.Reason) || f.peoplesReason(m.Reason) {
			return
		}
	case m.Note != "" || m.Reason != "" || m.Team != "" && !m.Ours:
		reason += includedBefore
		if m.Reason != "" {
			reason += ": " + m.Reason
		}
	}
	m.Include, m.Reason, m.New = false, reason, true
}

// Ignore has Decide leave out ignored, what the ignore list of the run
// names of the call's listing, over all else but what another state or
// tool manages. restores says the run has an ignore list, so that an entry
// an earlier one left out is decided again. kept are resources a root or
// its state has, which no ignore list takes out.
func (s *Sources) Ignore(ignored, kept []harvest.Resource, restores bool) {
	s.ignored, s.kept, s.restores = map[string]bool{}, map[string]bool{}, restores
	for _, r := range ignored {
		s.ignored[listedKey(r)] = true
	}
	for _, r := range kept {
		s.kept[listedKey(r)] = true
		delete(s.ignored, listedKey(r))
	}
}

// entryIgnored returns f's entry for the resource where an ignore list left
// it out, nil otherwise.
func (f *File) entryIgnored(scope, typ, id string) *Resource {
	if f == nil {
		return nil
	}
	if r, ok := f.lookup(scope, typ, id); ok && !r.Include && IsIgnored(r.Reason) {
		return r
	}
	return nil
}

// EntryIgnored reports whether f's entry for the resource says an ignore
// list left it out.
func (f *File) EntryIgnored(scope, typ, id string) bool {
	return f.entryIgnored(scope, typ, id) != nil
}
