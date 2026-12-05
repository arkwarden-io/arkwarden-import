// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"regexp"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// resourceFindings counts what the verification gate's scanners and
// policies found about one resource, by severity and by rule ID. It has
// no message, no location and no value: a scanner's message can quote the
// resource's configuration.
type resourceFindings struct {
	Total      int            `json:"total"`
	BySeverity map[string]int `json:"by_severity"`
	ByRule     map[string]int `json:"by_rule"`
}

// What a severity and a rule ID look like in the inventory (see
// schemas/inventory-v1.schema.json). A scanner or a policy that names one
// otherwise has it counted as "other", so that a free-form string never
// becomes a key.
const (
	findingSeverityPattern = `^[a-z0-9_-]{1,32}$`
	findingRulePattern     = `^[A-Za-z0-9._:/-]{1,128}$`
	findingUnknown         = "unknown"
	findingOther           = "other"
)

var (
	findingSeverityRE = regexp.MustCompile(findingSeverityPattern)
	findingRuleRE     = regexp.MustCompile(findingRulePattern)
)

// findingsByResource counts the report's findings that name a resource, by
// the resource they are about. A finding that names only a root or a
// module call isn't about a resource and isn't counted.
func findingsByResource(findings []report.Finding) map[entryKey]*resourceFindings {
	counted := map[entryKey]*resourceFindings{}
	for _, f := range findings {
		if f.Type == "" || f.ID == "" {
			continue
		}
		k := entryKey{f.Scope, f.Type, f.ID}
		c := counted[k]
		if c == nil {
			c = &resourceFindings{BySeverity: map[string]int{}, ByRule: map[string]int{}}
			counted[k] = c
		}
		severity := strings.ToLower(f.Severity)
		switch {
		case severity == "":
			severity = findingUnknown
		case !findingSeverityRE.MatchString(severity):
			severity = findingOther
		}
		rule := f.Rule
		switch {
		case rule == "":
			rule = findingUnknown
		case !findingRuleRE.MatchString(rule):
			rule = findingOther
		}
		c.Total++
		c.BySeverity[severity]++
		c.ByRule[rule]++
	}
	return counted
}

// ofEntry returns the counts of the resource e, or nil if no finding is about it.
// A finding the import couldn't place in a scope matches the resource in
// any.
func ofEntry(counted map[entryKey]*resourceFindings, e *entry) *resourceFindings {
	if c, ok := counted[entryKey{e.scope, e.typ, e.id}]; ok {
		return c
	}
	return counted[entryKey{"", e.typ, e.id}]
}
