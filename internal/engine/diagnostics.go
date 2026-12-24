// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// byResource assigns each diagnostic to the resource it is about, using, in
// order: the address Terraform reports, the block its range points into in
// generated.tf or imports.tf, and the one resource address its message
// names. It returns the diagnostics it can't assign to exactly one resource
// separately: they concern the whole directory, such as the provider
// configuration.
func byResource(diags []tfjson.Diagnostic, generated, imports *hclfile.File) (map[string][]tfjson.Diagnostic, []tfjson.Diagnostic) {
	addresses := imports.ImportAddresses()
	// Each built once, if a diagnostic points into its file: a repair
	// round may have an error for every resource.
	resourceAt, importAt := sync.OnceValue(generated.ResourceIndex), sync.OnceValue(imports.ImportIndex)
	assigned := map[string][]tfjson.Diagnostic{}
	var unassigned []tfjson.Diagnostic
	for _, d := range diags {
		addr := ""
		switch {
		case d.Address != "":
			addr = hclfile.TrimInstanceKey(d.Address)
		case d.Range != nil && filepath.Base(d.Range.Filename) == rootfile.GeneratedFileName:
			addr = resourceAt().At(d.Range.Start.Line)
		// The root's imports.tf: a module's has the same name.
		case d.Range != nil && filepath.Base(d.Range.Filename) == rootfile.ImportsFileName && filepath.Dir(filepath.Clean(d.Range.Filename)) == ".":
			addr = importAt().At(d.Range.Start.Line)
		default:
			addr = onlyMentioned(d.Summary+" "+d.Detail, addresses)
		}
		if addr == "" || !addresses[addr] {
			unassigned = append(unassigned, d)
			continue
		}
		assigned[addr] = append(assigned[addr], d)
	}
	return assigned, unassigned
}

var addressLike = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_-]*\.[A-Za-z_][A-Za-z0-9_-]*`)

// onlyMentioned returns the single address in addresses that text names, or
// "" if it names none or several.
func onlyMentioned(text string, addresses map[string]bool) string {
	found := ""
	for _, m := range addressLike.FindAllString(text, -1) {
		if !addresses[m] || m == found {
			continue
		}
		if found != "" {
			return ""
		}
		found = m
	}
	return found
}

// onlyIdentified returns the address of the single import whose ID text has
// in brackets, or "" if it has none's or several's. A provider's error on
// reading a resource it imports, such as "reading SSM Parameter (/app/key):
// ... AccessDeniedException", comes without the resource's address.
func onlyIdentified(text string, imports *hclfile.File) string {
	found := ""
	for _, imp := range imports.Imports() {
		if imp.ID == "" || !strings.Contains(text, "("+imp.ID+")") {
			continue
		}
		if found != "" {
			return ""
		}
		found = imp.To
	}
	return found
}

const (
	// noConfiguration is what a plan without -generate-config-out says of
	// an import Terraform generated nothing for, whatever the reason was.
	noConfiguration = "Configuration for import target does not exist"
	// generatedNothing is unconfigured's own summary for the same.
	generatedNothing = "Terraform generated no configuration"
	// maxCause is the length, in runes, of the generate-time error that
	// goes with a resource left out.
	maxCause = 400
)

// noteGenerateErrors keeps the errors g.diags, those of the plan that
// generated generated.tf, have by resource. When the provider fails to
// read a resource Terraform writes no configuration for it, and the
// plans that follow only say it has none (see withCause).
func (g *generation) noteGenerateErrors() {
	g.generateErrors = nil
	if len(g.diags) == 0 {
		return
	}
	// Best effort: a cause it cannot attribute is only a less helpful reason,
	// never a reason to fail the import.
	generated, err := hclfile.Load(g.generated)
	if err != nil {
		return
	}
	imports, err := hclfile.Load(filepath.Join(g.dir, rootfile.ImportsFileName))
	if err != nil {
		return
	}
	assigned, unassigned := byResource(g.diags, generated, imports)
	for _, d := range unassigned {
		if addr := onlyIdentified(d.Summary+" "+d.Detail, imports); addr != "" {
			assigned[addr] = append(assigned[addr], d)
		}
	}
	for addr, ds := range assigned {
		for _, d := range ds {
			if d.Severity != tfjson.DiagnosticSeverityError || isMissingObject(d) || d.Summary == noConfiguration {
				continue
			}
			if g.generateErrors == nil {
				g.generateErrors = map[string][]tfjson.Diagnostic{}
			}
			g.generateErrors[addr] = append(g.generateErrors[addr], d)
		}
	}
}

// withCause replaces the errors of a resource that has only the error that
// it has no configuration with the first error the plan that generated the
// file had for it, if it had one: that is why it has none. Any other error
// says more than that already, and stays.
func (g *generation) withCause(errs map[string][]tfjson.Diagnostic) {
	for addr, ds := range errs {
		cause := g.generateErrors[addr]
		if len(cause) == 0 || !slices.ContainsFunc(ds, func(d tfjson.Diagnostic) bool { return d.Summary == noConfiguration || d.Summary == generatedNothing }) {
			continue
		}
		if slices.ContainsFunc(ds, func(d tfjson.Diagnostic) bool { return d.Summary != noConfiguration && d.Summary != generatedNothing }) {
			continue
		}
		errs[addr] = []tfjson.Diagnostic{shorten(cause[0], maxCause)}
	}
}

// shorten returns d with its detail cut so that its message is at most
// limit runes.
func shorten(d tfjson.Diagnostic, limit int) tfjson.Diagnostic {
	detail := []rune(strings.Join(strings.Fields(d.Detail), " "))
	room := limit - len([]rune(d.Summary)) - len(": ")
	if len(detail) > max(room, 0) {
		d.Detail = strings.TrimSpace(string(detail[:max(room-3, 0)])) + "..."
	}
	return d
}
