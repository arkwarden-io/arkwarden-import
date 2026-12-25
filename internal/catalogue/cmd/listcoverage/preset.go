// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

// presetProviders are the providers with a @catalogued preset of
// --query-types: those arkwarden-import imports.
var presetProviders = []string{"hashicorp/aws", "hashicorp/azurerm", "hashicorp/google"}

// Preset is one provider's @catalogued preset: the release its types were
// read from, the newest one a root can pin, and the types.
type Preset struct {
	Version string   `json:"version"`
	Types   []string `json:"types"`
}

// inParent are types whose content the generated block of a listed type
// writes already, in an argument of its own, by that type: importing both
// would manage it twice.
var inParent = map[string]string{
	"aws_secretsmanager_secret_policy": "aws_secretsmanager_secret",
	"aws_sns_topic_policy":             "aws_sns_topic",
	"aws_sqs_queue_policy":             "aws_sqs_queue",
}

// presetTypes are the list resources of s that --query-types=@catalogued
// names: those no arkwarden-import service lists, whose list block needs no
// argument, and that the catalogue knows as resources of their own. Those
// Terraform can't import, those imported with their parent (the catalogue's
// children) and those a listed type writes itself (see inParent) are left
// out, as are, for azurerm, those Resource Graph reaches, which the
// resource_graph service lists.
func presetTypes(s Schema, known Known, cat *catalogue.Catalogue) []string {
	children := map[string]bool{}
	for _, typ := range cat.Types() {
		if e, ok := cat.View(typ); ok {
			for _, child := range e.Children {
				children[child] = true
			}
		}
	}
	types := []string{}
	for _, typ := range s.ListResources {
		e, ok := cat.View(typ)
		if !ok || e.NotImportable != "" || children[typ] || known.Listed[inParent[typ]] || known.Listed[typ] || known.Reachable[typ] || slices.Contains(s.ListWithRequiredArgs, typ) {
			continue
		}
		types = append(types, typ)
	}
	return types
}

// addPreset adds to presets, by provider name, the preset of source, read
// from the schema s of release.
func addPreset(presets map[string]Preset, source, release string, s Schema, known Known) error {
	name := source[strings.LastIndex(source, "/")+1:]
	cat, err := catalogue.Builtin(name)
	if err != nil {
		return err
	}
	presets[name] = Preset{Version: release, Types: presetTypes(s, known, cat)}
	return nil
}

// writePresets writes presets to file, by provider name.
func writePresets(file string, presets map[string]Preset) error {
	content, err := json.MarshalIndent(presets, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(file, append(content, '\n'), 0o644)
}

// checkPresets fails when the types in file are no longer those of presets.
// A newer release with the same types leaves it current.
func checkPresets(file string, presets map[string]Preset) error {
	content, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var have map[string]Preset
	if err := json.Unmarshal(content, &have); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	for name, want := range presets {
		if !slices.Equal(have[name].Types, want.Types) {
			return fmt.Errorf("%s is out of date for %s %s: run go run ./internal/catalogue/cmd/listcoverage -preset %s", file, name, want.Version, file)
		}
	}
	return nil
}
