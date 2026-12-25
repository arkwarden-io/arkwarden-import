// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Command listcoverage counts, for the newest release of each provider in
// providers, and for the release arkwarden-import pins it to when
// internal/importer/provider_caps.json caps it, the resource types its
// schema has and the list resources: the types `terraform query` can
// discover. It names the list resources no arkwarden-import lister lists,
// and splits those by whether they take required arguments, whether the
// catalogue knows them and, for azurerm, whether Resource Graph reaches
// them, so the gap between what Terraform can find on its own and what
// arkwarden-import finds shows over time. Run from the repository root,
// with terraform on the PATH:
//
//	go run ./internal/catalogue/cmd/listcoverage                          # the report, in Markdown
//	go run ./internal/catalogue/cmd/listcoverage -json list-coverage.json # and the counts as JSON
//
// It also generates the types of --query-types=@catalogued (see
// presetTypes), from the newest release a root can pin, and checks that the
// file that holds them is current:
//
//	go run ./internal/catalogue/cmd/listcoverage -preset internal/importer/catalogued_query_types.json
//	go run ./internal/catalogue/cmd/listcoverage -check-preset internal/importer/catalogued_query_types.json
//
// The types arkwarden-import lists are those docs/reference/services.md names:
// the page is generated from the listers and the catalogue, and a golden
// test keeps it current, so it is the one list of them.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/azure"
)

// providers are the providers whose newest releases are counted. awscc has
// no listers of its own: it is there to compare with aws.
var providers = []string{"hashicorp/aws", "hashicorp/awscc", "hashicorp/azurerm", "hashicorp/google"}

// firstListRelease is the earliest release of each provider with a list
// resource, from the "New List Resource" lines of the providers'
// changelogs (as of December 2026; approximate). Computing it would take a
// terraform init and a schema read per release, so the table is kept here,
// where a provider's first list resource is not going to change: add awscc
// once its changelog is read.
var firstListRelease = map[string]string{
	"hashicorp/aws":     "6.14.0",
	"hashicorp/azurerm": "4.45.0",
	"hashicorp/google":  "7.35.0",
}

// registry is the address Terraform gives a provider of the public
// registry, in the schema's keys and the version's provider selections.
const registry = "registry.terraform.io/"

func main() {
	services := flag.String("services", filepath.Join("docs", "reference", "services.md"), "the services reference, which names the types arkwarden-import lists")
	capsFile := flag.String("caps", filepath.Join("internal", "importer", "provider_caps.json"), "the provider caps, which name the releases arkwarden-import pins providers under")
	jsonFile := flag.String("json", "", "also write the counts to this file, as JSON")
	preset := flag.String("preset", "", "write the types of --query-types=@catalogued to this file")
	check := flag.String("check-preset", "", "fail if the types of --query-types=@catalogued in this file are out of date")
	flag.Parse()
	if err := run(*services, *capsFile, *jsonFile, *preset, *check); err != nil {
		log.Fatal(err)
	}
}

func run(servicesFile, capsFile, jsonFile, presetFile, checkFile string) error {
	page, err := os.ReadFile(servicesFile)
	if err != nil {
		return err
	}
	caps, err := readCaps(capsFile)
	if err != nil {
		return err
	}
	listed := listedTypes(page)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	schemas, versions, err := providerSchemas(ctx, providers, nil)
	if err != nil {
		return err
	}
	// The providers a cap holds back are read again at the newest release
	// under it, as a root of the importer's pins them.
	var capped []string
	constraints := map[string]string{}
	for _, source := range providers {
		if below, ok := caps[source]; ok {
			capped = append(capped, source)
			constraints[source] = "< " + below
		}
	}
	var pinSchemas map[string]Schema
	var pinVersions map[string]string
	if len(capped) > 0 {
		if pinSchemas, pinVersions, err = providerSchemas(ctx, capped, constraints); err != nil {
			return err
		}
	}
	var report []Coverage
	presets := map[string]Preset{}
	for _, source := range providers {
		s, ok := schemas[registry+source]
		if !ok {
			return fmt.Errorf("terraform's schema has no %s", source)
		}
		known, err := knownTypes(source, listed)
		if err != nil {
			return err
		}
		report = append(report, compare(source, versions[registry+source], s, known))
		// The schema and release a root pins: the newest under the cap.
		pinned, release := s, versions[registry+source]
		if constraint, ok := constraints[source]; ok {
			s, ok := pinSchemas[registry+source]
			if !ok {
				return fmt.Errorf("terraform's schema has no %s %s", source, constraint)
			}
			c := compare(source, pinVersions[registry+source], s, known)
			c.Pin = constraint
			report = append(report, c)
			pinned, release = pinSchemas[registry+source], pinVersions[registry+source]
		}
		if slices.Contains(presetProviders, source) {
			if err := addPreset(presets, source, release, pinned, known); err != nil {
				return err
			}
		}
	}
	if jsonFile != "" {
		content, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(jsonFile, append(content, '\n'), 0o644); err != nil {
			return err
		}
	}
	if presetFile != "" {
		if err := writePresets(presetFile, presets); err != nil {
			return err
		}
	}
	if err := writeMarkdown(os.Stdout, report); err != nil {
		return err
	}
	if checkFile != "" {
		return checkPresets(checkFile, presets)
	}
	return nil
}

// readCaps reads the provider caps: for each provider, by its namespace
// and type, the release it is held below.
func readCaps(file string) (map[string]string, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		Below string `json:"below"`
	}
	if err := json.Unmarshal(content, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	caps := make(map[string]string, len(raw))
	for source, entry := range raw {
		if entry.Below == "" {
			return nil, fmt.Errorf("%s: %s has no release it is held below", file, source)
		}
		caps[source] = entry.Below
	}
	return caps, nil
}

// Known is what the report sorts a provider's unlisted list resources by.
type Known struct {
	// Listed are the types arkwarden-import lists.
	Listed map[string]bool
	// Catalogued are the types the built-in catalogue has an entry for.
	Catalogued map[string]bool
	// Reachable are the types Resource Graph reaches, for azurerm; nil
	// for a provider without one.
	Reachable map[string]bool
}

// knownTypes gathers what is known of source's types besides the schema.
func knownTypes(source string, listed map[string]bool) (Known, error) {
	name := source[strings.LastIndex(source, "/")+1:]
	cat, err := catalogue.Builtin(name)
	if err != nil {
		return Known{}, err
	}
	known := Known{Listed: listed, Catalogued: map[string]bool{}}
	for _, typ := range cat.Types() {
		known.Catalogued[typ] = true
	}
	if source == "hashicorp/azurerm" {
		types, err := azure.ReachableTypes(cat)
		if err != nil {
			return Known{}, err
		}
		known.Reachable = map[string]bool{}
		for _, typ := range types {
			known.Reachable[typ] = true
		}
	}
	return known, nil
}

// providerSchemas initialises a root of its own that requires each of
// sources at its version constraint, at none if constraints has none for it,
// so that Terraform picks the newest release that meets it, and returns the
// schemas Terraform reads from them, by provider address, and the versions
// it picked.
func providerSchemas(ctx context.Context, sources []string, constraints map[string]string) (map[string]Schema, map[string]string, error) {
	dir, err := os.MkdirTemp("", "listcoverage-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(requiredProviders(sources, constraints)), 0o644); err != nil {
		return nil, nil, err
	}
	if _, err := terraform(ctx, dir, "init", "-input=false", "-no-color"); err != nil {
		return nil, nil, err
	}
	out, err := terraform(ctx, dir, "version", "-json")
	if err != nil {
		return nil, nil, err
	}
	var v struct {
		ProviderSelections map[string]string `json:"provider_selections"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, nil, fmt.Errorf("terraform version: %w", err)
	}
	out, err = terraform(ctx, dir, "providers", "schema", "-json")
	if err != nil {
		return nil, nil, err
	}
	schemas, err := parseSchemas(bytes.NewReader(out))
	if err != nil {
		return nil, nil, err
	}
	return schemas, v.ProviderSelections, nil
}

// requiredProviders returns the configuration of the root providerSchemas
// initialises.
func requiredProviders(sources []string, constraints map[string]string) string {
	var root strings.Builder
	root.WriteString("terraform {\n  required_providers {\n")
	for _, source := range sources {
		name := source[strings.LastIndex(source, "/")+1:]
		if constraint := constraints[source]; constraint != "" {
			fmt.Fprintf(&root, "    %s = { source = %q, version = %q }\n", name, source, constraint)
			continue
		}
		fmt.Fprintf(&root, "    %s = { source = %q }\n", name, source)
	}
	root.WriteString("  }\n}\n")
	return root.String()
}

// terraform runs terraform in dir and returns what it writes to standard
// output; when it fails, the error carries what it wrote to standard error.
func terraform(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "terraform", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("terraform %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Schema is what a provider's schema says of its types: the names of its
// resource types and of its list resources, sorted, and of those list
// resources the ones that can't run without an argument or a block.
type Schema struct {
	Resources            []string
	ListResources        []string
	ListWithRequiredArgs []string
}

// listSchema is the part of a list resource's schema that says what it
// requires: the arguments the list block must set, and its nested blocks
// that must appear.
type listSchema struct {
	Block struct {
		Attributes map[string]struct {
			Required bool `json:"required"`
		} `json:"attributes"`
		BlockTypes map[string]struct {
			MinItems int `json:"min_items"`
		} `json:"block_types"`
	} `json:"block"`
}

// requiresArgs says whether a list block of the list resource has to set
// an argument or a block.
func (l listSchema) requiresArgs() bool {
	for _, a := range l.Block.Attributes {
		if a.Required {
			return true
		}
	}
	for _, b := range l.Block.BlockTypes {
		if b.MinItems > 0 {
			return true
		}
	}
	return false
}

// parseSchemas reads the output of `terraform providers schema -json`.
// Only the names of the types are kept, and what the list resources
// require: the schemas themselves, tens of megabytes for aws, are left
// undecoded.
func parseSchemas(r io.Reader) (map[string]Schema, error) {
	var doc struct {
		ProviderSchemas map[string]struct {
			ResourceSchemas     map[string]json.RawMessage `json:"resource_schemas"`
			ListResourceSchemas map[string]listSchema      `json:"list_resource_schemas"`
		} `json:"provider_schemas"`
	}
	if err := json.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("the providers' schema: %w", err)
	}
	schemas := map[string]Schema{}
	for address, p := range doc.ProviderSchemas {
		s := Schema{
			Resources:     slices.Sorted(maps.Keys(p.ResourceSchemas)),
			ListResources: slices.Sorted(maps.Keys(p.ListResourceSchemas)),
		}
		for _, typ := range s.ListResources {
			if p.ListResourceSchemas[typ].requiresArgs() {
				s.ListWithRequiredArgs = append(s.ListWithRequiredArgs, typ)
			}
		}
		schemas[address] = s
	}
	return schemas, nil
}

// listedTypes returns the Terraform types the services reference names:
// each type in backquotes in the last cell of a row of its tables, where
// the first names the service.
func listedTypes(page []byte) map[string]bool {
	listed := map[string]bool{}
	scanner := bufio.NewScanner(bytes.NewReader(page))
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) < 2 {
			continue
		}
		parts := strings.Split(cells[len(cells)-1], "`")
		// The odd parts are those between backquotes.
		for i := 1; i < len(parts); i += 2 {
			listed[parts[i]] = true
		}
	}
	return listed
}

// Coverage is what the report says of one provider release: the newest,
// or, when Pin isn't empty, the newest under the cap arkwarden-import pins
// the provider to.
type Coverage struct {
	Provider string `json:"provider"`
	// Pin is the version constraint of the pinned release, such as
	// "< 6.74.0"; empty for the newest.
	Pin           string `json:"pin,omitempty"`
	Version       string `json:"version"`
	Resources     int    `json:"resources"`
	ListResources int    `json:"list_resources"`
	// FirstListRelease is the earliest release of the provider with a list
	// resource, from firstListRelease; empty if not known.
	FirstListRelease string `json:"first_list_release,omitempty"`
	// Unlisted are the list resources no arkwarden-import lister lists,
	// sorted.
	Unlisted []string `json:"unlisted"`
	// Of the Unlisted: those that need arguments set, those the built-in
	// catalogue has an entry for, and, for azurerm, those Resource Graph
	// reaches (nil for the other providers).
	UnlistedWithRequiredArgs int  `json:"unlisted_with_required_args"`
	UnlistedInCatalogue      int  `json:"unlisted_in_catalogue"`
	UnlistedInResourceGraph  *int `json:"unlisted_in_resource_graph,omitempty"`
}

// Percent is the share of the provider's resource types that are list
// resources.
func (c Coverage) Percent() float64 {
	if c.Resources == 0 {
		return 0
	}
	return 100 * float64(c.ListResources) / float64(c.Resources)
}

// release names the row's release for the report.
func (c Coverage) release() string {
	if c.Pin == "" {
		return "newest"
	}
	return "pin `" + c.Pin + "`"
}

// compare counts a provider's types and finds the list resources not
// listed, and sorts those by what known says of them.
func compare(provider, version string, s Schema, known Known) Coverage {
	c := Coverage{Provider: provider, Version: version, Resources: len(s.Resources), ListResources: len(s.ListResources), FirstListRelease: firstListRelease[provider], Unlisted: []string{}}
	if known.Reachable != nil {
		c.UnlistedInResourceGraph = new(int)
	}
	for _, typ := range s.ListResources {
		if known.Listed[typ] {
			continue
		}
		c.Unlisted = append(c.Unlisted, typ)
		if slices.Contains(s.ListWithRequiredArgs, typ) {
			c.UnlistedWithRequiredArgs++
		}
		if known.Catalogued[typ] {
			c.UnlistedInCatalogue++
		}
		if known.Reachable[typ] {
			*c.UnlistedInResourceGraph++
		}
	}
	return c
}

// writeMarkdown writes the report: a table of the counts, then, for each
// provider release with list resources arkwarden-import doesn't list, those
// types, collapsed.
func writeMarkdown(w io.Writer, report []Coverage) error {
	var b strings.Builder
	b.WriteString("## Terraform list resources\n\n")
	b.WriteString("The resource types `terraform query` can discover in the newest release of each provider and in the release arkwarden-import pins it to (the newest under its cap, where it has one), and those of them no arkwarden-import lister lists. Of the latter, the table counts those that need arguments set, those the built-in catalogue knows and, for azurerm, those Resource Graph reaches (n/a for providers without it).\n\n")
	b.WriteString("| Provider | Release | Version | Resources | List resources | % | First release with list resources | Not listed by arkwarden-import | of which need arguments | of which in the catalogue | of which in Resource Graph |\n|---|---|---|---:|---:|---:|---|---:|---:|---:|---:|\n")
	for _, c := range report {
		first := c.FirstListRelease
		if first == "" {
			first = "-"
		}
		graph := "n/a"
		if c.UnlistedInResourceGraph != nil {
			graph = fmt.Sprint(*c.UnlistedInResourceGraph)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s | %d | %d | %.1f | %s | %d | %d | %d | %s |\n", c.Provider, c.release(), c.Version, c.Resources, c.ListResources, c.Percent(), first, len(c.Unlisted), c.UnlistedWithRequiredArgs, c.UnlistedInCatalogue, graph)
	}
	for _, c := range report {
		if len(c.Unlisted) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n<details><summary><code>%s</code> %s (%s): %d list resources not listed by arkwarden-import</summary>\n\n", c.Provider, c.Version, strings.ReplaceAll(c.release(), "`", ""), len(c.Unlisted))
		for _, typ := range c.Unlisted {
			fmt.Fprintf(&b, "- `%s`\n", typ)
		}
		b.WriteString("\n</details>\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
