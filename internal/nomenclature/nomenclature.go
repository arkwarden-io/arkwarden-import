// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package nomenclature reads the vendors' naming conventions that
// @arkwarden/nomenclature publishes (Apache-2.0, see NOTICE): for each
// Terraform resource type, the abbreviation its cloud's own guidance puts
// in a name, such as kv for azurerm_key_vault in the Cloud Adoption
// Framework, and the length, character and reserved-affix rules the cloud
// holds the name to (see Invalid), which the report judges the names of
// what it imported by, with a team's own pattern (see Policy). The rules.json files under data are copied from one release
// of that package by scripts/sync-nomenclature.sh, embedded in the binary
// and read the first time a type of their cloud is looked up; nothing is
// fetched at runtime.
package nomenclature

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed data
var data embed.FS

// rule is the part of a resource's entry in rules.json that is read here.
type rule struct {
	// NameAttribute is the argument that holds the cloud name, or tags.Name
	// for an AWS type named by its Name tag.
	NameAttribute string  `json:"name_attribute"`
	VendorType    *string `json:"vendor_type"`
	Abbreviation  *string `json:"abbreviation"`
	// Rules are the name's validity rules; null where the vendor publishes
	// none.
	Rules *nameRules `json:"rules"`
	// Variants are the abbreviations that depend on the resource's
	// arguments, such as oai for a cognitive account of kind OpenAI.
	Variants []struct {
		When         condition `json:"when"`
		Abbreviation string    `json:"abbreviation"`
	} `json:"abbreviation_variants"`
}

type cloud struct {
	once sync.Once
	// abbreviations by resource type.
	abbreviations map[string][]string
	// entries by resource type, for the names.
	entries map[string]*entry
}

var clouds = map[string]*cloud{"azure": {}, "google": {}, "aws": {}}

// cloudOf returns the cloud whose rules cover resourceType, by its
// provider's prefix; "" for a type of another provider.
func cloudOf(resourceType string) string {
	switch {
	case strings.HasPrefix(resourceType, "azurerm_"):
		return "azure"
	case strings.HasPrefix(resourceType, "google_"):
		return "google"
	case strings.HasPrefix(resourceType, "aws_"):
		return "aws"
	}
	return ""
}

func (c *cloud) load(name string) {
	c.once.Do(func() {
		c.abbreviations = map[string][]string{}
		c.entries = map[string]*entry{}
		content, err := data.ReadFile("data/" + name + "/rules.json")
		if err != nil {
			panic(err) // the file is embedded: a build without it is broken
		}
		var rules struct {
			Resources map[string]rule `json:"resources"`
		}
		if err := json.Unmarshal(content, &rules); err != nil {
			panic("nomenclature: " + name + "/rules.json: " + err.Error())
		}
		for resourceType, r := range rules.Resources {
			c.entries[resourceType] = newEntry(r)
			var words []string
			if r.Abbreviation != nil {
				words = append(words, *r.Abbreviation)
			}
			for _, v := range r.Variants {
				words = append(words, v.Abbreviation)
			}
			if len(words) > 0 {
				c.abbreviations[resourceType] = words
			}
		}
	})
}

// Abbreviations returns the abbreviations the vendor's guidance gives
// resourceType, lower case: its own, then those it has for particular
// arguments (the variants), which are all that can be told without the
// resource's arguments. It returns nil for a type the guidance gives none,
// such as every AWS one, or that it doesn't cover.
func Abbreviations(resourceType string) []string {
	name := cloudOf(resourceType)
	if name == "" {
		return nil
	}
	c := clouds[name]
	c.load(name)
	return c.abbreviations[resourceType]
}

// WithoutAbbreviation returns words, the words of a label or name, without
// the first that is an abbreviation of resourceType (see Abbreviations),
// as a whole word: kv, app and prod of kv-app-prod for azurerm_key_vault
// give app and prod, and akv doesn't hold kv. It returns words as they are
// if none is, or if dropping it would leave nothing.
func WithoutAbbreviation(resourceType string, words []string) []string {
	abbreviations := Abbreviations(resourceType)
	if len(abbreviations) == 0 || len(words) < 2 {
		return words
	}
	for i, word := range words {
		for _, abbreviation := range abbreviations {
			if strings.EqualFold(word, abbreviation) {
				return append(append([]string{}, words[:i]...), words[i+1:]...)
			}
		}
	}
	return words
}
