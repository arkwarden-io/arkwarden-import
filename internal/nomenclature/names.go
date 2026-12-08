// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package nomenclature

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// MaxPatternInput is the longest name a pattern is run on. No cloud has a
// name this long; the regular expressions are RE2, which runs in time
// linear in the name, and this bounds that too.
const MaxPatternInput = 4096

// unboundedLength is a maximum at the 32-bit limit, which an API states as
// the bound of its type, not as a rule about names: it is read as none.
const unboundedLength = 1<<31 - 1

// nameTag is the name attribute of an AWS type named by its Name tag.
const nameTag = "tags.Name"

// nameRules are the validity rules of a name, as rules.json has them.
type nameRules struct {
	MinLength         *int     `json:"min_length"`
	MaxLength         *int     `json:"max_length"`
	Pattern           *string  `json:"pattern"`
	AllowedCharacters string   `json:"allowed_characters"`
	ForbiddenPrefixes []string `json:"forbidden_prefixes"`
	ForbiddenSuffixes []string `json:"forbidden_suffixes"`
	// FoldAffixes says names are case-insensitive, so the affixes are
	// compared whatever the case.
	FoldAffixes *bool `json:"affixes_case_insensitive"`

	once sync.Once
	re   *regexp.Regexp
}

// compiled returns the rules' pattern, nil if they have none.
func (r *nameRules) compiled() *regexp.Regexp {
	r.once.Do(func() {
		if r.Pattern != nil {
			// The data is checked to be RE2 where it is vendored; a pattern
			// that doesn't compile judges nothing, never panics a report.
			r.re, _ = regexp.Compile(*r.Pattern)
		}
	})
	return r.re
}

func (r *nameRules) maxLength() (int, bool) {
	if r.MaxLength == nil || *r.MaxLength >= unboundedLength {
		return 0, false
	}
	return *r.MaxLength, true
}

// stated says whether the rules state anything a name can be checked
// against: some rules only describe it in words.
func (r *nameRules) stated() bool {
	_, hasMax := r.maxLength()
	return r.MinLength != nil || hasMax || r.compiled() != nil || len(r.ForbiddenPrefixes) > 0 || len(r.ForbiddenSuffixes) > 0
}

// condition says when an abbreviation variant holds: the value at path
// equals Equals, or is present.
type condition struct {
	Path    string  `json:"path"`
	Equals  *string `json:"equals"`
	Present *bool   `json:"present"`
}

type variant struct {
	when         condition
	abbreviation string
}

// entry is what is read of a resource type's entry in rules.json for its
// name.
type entry struct {
	nameAttribute string
	vendorType    string
	abbreviation  string
	variants      []variant
	rules         *nameRules
}

func newEntry(r rule) *entry {
	e := &entry{nameAttribute: r.NameAttribute, rules: r.Rules}
	if r.VendorType != nil {
		e.vendorType = *r.VendorType
	}
	if r.Abbreviation != nil {
		e.abbreviation = *r.Abbreviation
	}
	for _, v := range r.Variants {
		e.variants = append(e.variants, variant{when: v.When, abbreviation: v.Abbreviation})
	}
	return e
}

// entryOf returns the entry for resourceType, nil for a type of another
// provider or one the vendored release doesn't have.
func entryOf(resourceType string) *entry {
	name := cloudOf(resourceType)
	if name == "" {
		return nil
	}
	c := clouds[name]
	c.load(name)
	return c.entries[resourceType]
}

// CloudOf returns the cloud whose rules cover resourceType, by its
// provider's prefix: azure, google or aws; "" for a type of another
// provider.
func CloudOf(resourceType string) string {
	return cloudOf(resourceType)
}

// valuesAt returns every value a dotted path reaches in args, descending
// into nested blocks, which a plan shows as lists of objects.
func valuesAt(args any, path []string) []any {
	if list, ok := args.([]any); ok {
		var out []any
		for _, item := range list {
			out = append(out, valuesAt(item, path)...)
		}
		return out
	}
	if len(path) == 0 {
		if args == nil {
			return nil
		}
		return []any{args}
	}
	object, ok := args.(map[string]any)
	if !ok {
		return nil
	}
	return valuesAt(object[path[0]], path[1:])
}

func (c condition) holds(args map[string]any) bool {
	for _, v := range valuesAt(args, strings.Split(c.Path, ".")) {
		if c.Equals != nil {
			if s, ok := v.(string); ok && s == *c.Equals {
				return true
			}
		} else if s, ok := v.(string); !ok || s != "" {
			return true
		}
	}
	return false
}

// abbreviationFor returns the abbreviation of a resource with these
// arguments, "" if the vendor gives none: the first variant that holds,
// else the entry's own.
func (e *entry) abbreviationFor(args map[string]any) string {
	for _, v := range e.variants {
		if v.when.holds(args) {
			return v.abbreviation
		}
	}
	return e.abbreviation
}

// Named is what a plan shows of an imported resource that its name is
// judged by: the cloud name (the value of the argument the type's entry
// says holds it, or the Name tag), the vendor's abbreviation for it, and
// where it is. It holds no other value of the resource.
type Named struct {
	Name         string `json:"name"`
	Abbreviation string `json:"abbreviation,omitempty"`
	Location     string `json:"location,omitempty"`
}

// NamedFrom reads the name of a resource of resourceType from after, its
// attribute values in a plan. It reports false for a type the rules don't
// cover, or a name the plan doesn't show as a string (unknown, absent,
// empty), or too long for anything to judge.
func NamedFrom(resourceType string, after map[string]any) (Named, bool) {
	e := entryOf(resourceType)
	if e == nil || e.nameAttribute == "" {
		return Named{}, false
	}
	var name string
	if e.nameAttribute == nameTag {
		tags, _ := after["tags"].(map[string]any)
		name, _ = tags["Name"].(string)
	} else {
		name, _ = after[e.nameAttribute].(string)
	}
	if name == "" || utf8.RuneCountInString(name) > MaxPatternInput {
		return Named{}, false
	}
	n := Named{Name: name, Abbreviation: e.abbreviationFor(after)}
	if location, ok := after["location"].(string); ok {
		n.Location = location
	} else if region, ok := after["region"].(string); ok {
		n.Location = region
	}
	return n, true
}

// Invalid judges name, the cloud name of a resource of resourceType,
// against the length, character and reserved prefix and suffix rules the
// vendor publishes for the type. It reports judged false for a type with
// no rule that can be checked (an AWS type named by its Name tag, a rule
// stated in words only, a type the release doesn't cover): unknown is
// never valid or invalid. Otherwise it returns why the cloud would refuse
// the name, none if it wouldn't. The length is checked first, and a name
// over the maximum, or over MaxPatternInput, is never run through the
// pattern.
func Invalid(resourceType, name string) (judged bool, reasons []string) {
	e := entryOf(resourceType)
	if e == nil || e.rules == nil || !e.rules.stated() {
		return false, nil
	}
	rules := e.rules
	length := utf8.RuneCountInString(name)
	maxLen, hasMax := rules.maxLength()
	if rules.MinLength != nil && length < *rules.MinLength {
		reasons = append(reasons, fmt.Sprintf("has %d characters; the minimum is %d", length, *rules.MinLength))
	}
	tooLong := hasMax && length > maxLen
	if tooLong {
		reasons = append(reasons, fmt.Sprintf("has %d characters; the maximum is %d", length, maxLen))
	}
	if re := rules.compiled(); re != nil && !tooLong {
		switch {
		case length > MaxPatternInput:
			if len(reasons) == 0 {
				// Its characters were not checked: not a pass.
				return false, nil
			}
		case !re.MatchString(name):
			reasons = append(reasons, "breaks the character rule: "+short(rules.AllowedCharacters, 160))
		}
	}
	fold := func(s string) string { return s }
	if rules.FoldAffixes != nil && *rules.FoldAffixes {
		fold = strings.ToLower
	}
	folded := fold(name)
	for _, prefix := range rules.ForbiddenPrefixes {
		if strings.HasPrefix(folded, fold(prefix)) {
			reasons = append(reasons, fmt.Sprintf("starts with %q, a prefix the vendor reserves", prefix))
		}
	}
	for _, suffix := range rules.ForbiddenSuffixes {
		if strings.HasSuffix(folded, fold(suffix)) {
			reasons = append(reasons, fmt.Sprintf("ends with %q, a suffix the vendor reserves", suffix))
		}
	}
	return true, reasons
}

// short returns s cut to at most n characters.
func short(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}
