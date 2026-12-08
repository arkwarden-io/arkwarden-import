// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package nomenclature

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// Policy is the team's naming convention, as the selection file's naming
// key has it, in the shape ArkWarden Refactor reads from its configuration:
//
//	naming:
//	  preset: [azure-caf, google-blueprint]                   # each vendor's abbreviations
//	  pattern: "{abbr}-{workload}-{env}-{region}-{instance}"  # or the team's own
//	  env: [dev, test, prod]
//	  regions: { uksouth: uks, westeurope: weu }
//	  exempt: ["azurerm_resource_group.legacy_*"]
//
// It is only read: the report lists the names off it, and nothing is
// renamed.
type Policy struct {
	// Preset asks that the vendor's abbreviation appear in a name: azure-caf
	// (Microsoft's Cloud Adoption Framework) and google-blueprint (Google's
	// enterprise foundations blueprint), each for its own cloud's types.
	Preset StringList `yaml:"preset,omitempty"`
	// Pattern is the team's own convention: its placeholders are {abbr}, the
	// vendor's abbreviation for the type, {workload}, any word, {env}, one of
	// Env or any word, {region}, the code Regions gives the resource's
	// location, or any code listed, and {instance}, digits. It wins over
	// Preset.
	Pattern string `yaml:"pattern,omitempty"`
	// Env are the environment names {env} accepts; none accepts any word.
	Env StringList `yaml:"env,omitempty"`
	// Regions give the short code {region} must have for a resource's
	// location, by the location in lower case without spaces.
	Regions map[string]string `yaml:"regions,omitempty"`
	// Exempt are resource addresses the convention skips, and so does the
	// validity check: exact, or a prefix ending in *.
	Exempt StringList `yaml:"exempt,omitempty"`

	regions map[string]string
	cache   sync.Map // compiled patterns by what they were built for
}

// StringList is one string or a list of them in YAML.
type StringList []string

// UnmarshalYAML accepts a single string as well as a list.
func (l *StringList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*l = StringList{node.Value}
		return nil
	}
	var list []string
	if err := node.Decode(&list); err != nil {
		return err
	}
	*l = list
	return nil
}

const (
	presetAzure  = "azure-caf"
	presetGoogle = "google-blueprint"
)

var placeholders = []string{"abbr", "workload", "env", "region", "instance"}

var (
	placeholderRe = regexp.MustCompile(`\{([^}]*)\}`)
	wordRe        = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	separators    = regexp.MustCompile(`[-_.]`)
)

// Validate checks the policy the way the team wrote it and prepares it:
// every preset is known, the pattern has placeholders and only known ones,
// and the env names and region codes are words of letters and digits.
func (p *Policy) Validate() error {
	for _, preset := range p.Preset {
		if l := strings.ToLower(strings.TrimSpace(preset)); l != presetAzure && l != presetGoogle {
			return fmt.Errorf("naming.preset: unknown preset %q (expected %s or %s)", preset, presetAzure, presetGoogle)
		}
	}
	if p.Pattern != "" {
		for _, m := range placeholderRe.FindAllStringSubmatch(p.Pattern, -1) {
			if !contains(placeholders, m[1]) {
				return fmt.Errorf("naming.pattern: unknown placeholder {%s} (expected {abbr}, {workload}, {env}, {region} or {instance})", m[1])
			}
		}
		if !placeholderRe.MatchString(p.Pattern) {
			return fmt.Errorf("naming.pattern: %q has no placeholder", p.Pattern)
		}
	}
	for _, env := range p.Env {
		if !wordRe.MatchString(env) {
			return fmt.Errorf("naming.env: %q must be letters and digits only", env)
		}
	}
	p.regions = make(map[string]string, len(p.Regions))
	for location, code := range p.Regions {
		if !wordRe.MatchString(code) {
			return fmt.Errorf("naming.regions.%s: %q must be letters and digits only", location, code)
		}
		p.regions[locationKey(location)] = code
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func locationKey(location string) string {
	return strings.Join(strings.Fields(strings.ToLower(location)), "")
}

// HasConvention says the policy states what names should look like: a
// preset or a pattern. Without one, nothing is off it.
func (p *Policy) HasConvention() bool {
	return p != nil && (len(p.Preset) > 0 || p.Pattern != "")
}

// Presets returns the presets the policy names, lower case, once each.
func (p *Policy) Presets() []string {
	var out []string
	if p == nil {
		return out
	}
	for _, preset := range p.Preset {
		l := strings.ToLower(strings.TrimSpace(preset))
		if !contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// instanceKeys are the [key] suffixes of an address that names an instance.
var instanceKeys = regexp.MustCompile(`\[[^\]]*\]`)

// Exempts says an exempt entry covers the resource at address, in any of
// the forms Refactor tries: the address, the address without its instance
// keys, and its type and label alone, whatever module it is in.
func (p *Policy) Exempts(address string) bool {
	if p == nil || len(p.Exempt) == 0 {
		return false
	}
	bare := instanceKeys.ReplaceAllString(address, "")
	forms := []string{address, bare}
	if parts := strings.Split(bare, "."); len(parts) >= 2 {
		forms = append(forms, strings.Join(parts[len(parts)-2:], "."))
	}
	for _, entry := range p.Exempt {
		for _, form := range forms {
			if strings.HasSuffix(entry, "*") {
				if strings.HasPrefix(form, strings.TrimSuffix(entry, "*")) {
					return true
				}
			} else if form == entry {
				return true
			}
		}
	}
	return false
}

// maxConventionName is the longest name the convention is judged on: a
// team's convention doesn't describe longer ones.
const maxConventionName = 128

// word is a free-text slot, bounded so adjacent slots cannot match in time
// that grows with more than the name.
const word = "[a-z0-9]{1,64}"

// OffConvention judges the name of an imported resource of resourceType
// against the team's convention. It reports judged false where the policy
// has none, the type isn't one the rules cover, the name is too long, or
// the type has nothing to judge it by: a pattern with {abbr} needs the
// vendor's abbreviation, which AWS types and some others don't have, and a
// preset applies to its own cloud's types with an abbreviation, not to one
// named by its Name tag. Else problem says what the name should look like,
// "" when it holds.
func (p *Policy) OffConvention(resourceType string, n Named) (judged bool, problem string) {
	if !p.HasConvention() {
		return false, ""
	}
	e := entryOf(resourceType)
	if e == nil || len([]rune(n.Name)) > maxConventionName {
		return false, ""
	}
	byTag := e.nameAttribute == nameTag
	abbr := strings.ToLower(n.Abbreviation)
	if p.Pattern != "" {
		// A Name tag has no vendor rule, and AWS gives no abbreviation for {abbr} to fill.
		if strings.Contains(p.Pattern, "{abbr}") && abbr == "" {
			return false, ""
		}
		return true, p.patternProblem(n, abbr)
	}
	preset := presetOf(resourceType)
	if byTag || preset == "" || !contains(p.Presets(), preset) || abbr == "" {
		return false, ""
	}
	lower := strings.ToLower(n.Name)
	for _, w := range separators.Split(lower, -1) {
		if w == abbr {
			return true, ""
		}
	}
	if !separators.MatchString(n.Name) && strings.HasPrefix(lower, abbr) {
		return true, ""
	}
	return true, fmt.Sprintf("doesn't contain %q, the abbreviation %s gives it", abbr, vendorOf(resourceType))
}

func presetOf(resourceType string) string {
	switch cloudOf(resourceType) {
	case "azure":
		return presetAzure
	case "google":
		return presetGoogle
	}
	return ""
}

func vendorOf(resourceType string) string {
	switch cloudOf(resourceType) {
	case "azure":
		return "Microsoft's Cloud Adoption Framework"
	case "google":
		return "Google's enterprise foundations blueprint"
	}
	return "the vendor"
}

// patternProblem judges the name against the pattern: "" when it holds.
func (p *Policy) patternProblem(n Named, abbr string) string {
	code, hasCode := p.regions[locationKey(n.Location)]
	if n.Location == "" {
		hasCode = false
	}
	if p.matches(n.Name, abbr, code, hasCode, false) || (!separators.MatchString(n.Name) && p.matches(n.Name, abbr, code, hasCode, true)) {
		return ""
	}
	shown := p.Pattern
	if abbr != "" {
		shown = strings.Replace(shown, "{abbr}", abbr, 1)
	}
	if hasCode {
		shown = strings.Replace(shown, "{region}", code, 1)
	}
	if len(p.Env) > 0 {
		shown += "; {env} is one of " + strings.Join(p.Env, ", ")
	}
	return "doesn't follow the convention " + shown
}

// matches reports whether name fits the pattern, with the separators of the
// pattern's own text dropped if dropSeparators.
func (p *Policy) matches(name, abbr, code string, hasCode, dropSeparators bool) bool {
	if !hasCode {
		code = ""
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%v", abbr, code, p.Pattern, dropSeparators)
	if re, ok := p.cache.Load(key); ok {
		return re.(*regexp.Regexp).MatchString(name)
	}
	slots := map[string]string{
		"abbr":     regexp.QuoteMeta(abbr),
		"workload": word,
		"env":      word,
		"region":   word,
		"instance": "[0-9]{1,8}",
	}
	if len(p.Env) > 0 {
		slots["env"] = alternatives(p.Env)
	}
	if hasCode {
		slots["region"] = regexp.QuoteMeta(code)
	} else if len(p.regions) > 0 {
		codes := slices.Sorted(maps.Values(p.regions))
		slots["region"] = alternatives(slices.Compact(codes))
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	rest := p.Pattern
	for rest != "" {
		loc := placeholderRe.FindStringSubmatchIndex(rest)
		if loc == nil {
			b.WriteString(literal(rest, dropSeparators))
			break
		}
		b.WriteString(literal(rest[:loc[0]], dropSeparators))
		b.WriteString(slots[rest[loc[2]:loc[3]]])
		rest = rest[loc[1]:]
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	p.cache.Store(key, re)
	return re.MatchString(name)
}

func literal(text string, dropSeparators bool) string {
	if dropSeparators {
		text = separators.ReplaceAllString(text, "")
	}
	return regexp.QuoteMeta(text)
}

func alternatives(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = regexp.QuoteMeta(w)
	}
	return "(?:" + strings.Join(quoted, "|") + ")"
}
