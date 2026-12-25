// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// regionProfiles are testProfiles with the provider whose roots are laid
// out by region, AWS, which says what its merged root reads of the
// region.
func regionProfiles() []harvest.Profile {
	profiles := append([]harvest.Profile(nil), testProfiles...)
	profiles[0].Merge = harvest.Merge{RegionArgument: "region"}
	return profiles
}

const stackRegionsEnvironments = `version: 1
environments:
  dev:
    aws: { accounts: ["111111111111"] }
  staging:
    aws: { accounts: ["333333333333"] }
  prod:
    aws: { accounts: ["222222222222"] }
`

func TestLoadStackRegions(t *testing.T) {
	t.Parallel()
	f, err := Load(write(t, stackRegionsEnvironments+`stack_regions:
  aws:
    eu-west-2:
      dev: eu-west-1
      staging: eu-west-3
`), regionProfiles())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ command, env, region, want string }{
		// The environments that name a region of the stack's.
		{"aws", "dev", "eu-west-1", "eu-west-2"},
		{"aws", "staging", "eu-west-3", "eu-west-2"},
		// Those in the stack's region themselves, and the other regions.
		{"aws", "prod", "eu-west-2", "eu-west-2"},
		// dev has named eu-west-1 for the stack of eu-west-2, so its own
		// root there is in no stack.
		{"aws", "dev", "eu-west-2", ""},
		{"aws", "prod", "eu-west-1", "eu-west-1"},
		{"aws", "staging", "eu-west-1", "eu-west-1"},
		{"aws", "dev", "global", "global"},
		// Another provider command has none.
		{"azure", "dev", "eu-west-1", "eu-west-1"},
	} {
		if got, _ := f.StackRegions.StackRegion(tc.command, tc.env, tc.region); got != tc.want {
			t.Errorf("StackRegion(%s, %s, %s) = %s, want %s", tc.command, tc.env, tc.region, got, tc.want)
		}
	}
}

// Without the setting every region is its own stack's.
func TestStackRegionOfNoMapping(t *testing.T) {
	t.Parallel()
	var none StackRegions
	if got, _ := none.StackRegion("aws", "dev", "eu-west-1"); got != "eu-west-1" {
		t.Errorf("got %s", got)
	}
}

// Two stacks may swap two regions between environments.
func TestStackRegionsSwap(t *testing.T) {
	t.Parallel()
	f, err := Load(write(t, stackRegionsEnvironments+`stack_regions:
  aws:
    eu-west-2: { dev: eu-west-1 }
    eu-west-1: { dev: eu-west-2 }
`), regionProfiles())
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := f.StackRegions.StackRegion("aws", "dev", "eu-west-1"); got != "eu-west-2" {
		t.Errorf("eu-west-1 = %s", got)
	}
	if got, _ := f.StackRegions.StackRegion("aws", "dev", "eu-west-2"); got != "eu-west-1" {
		t.Errorf("eu-west-2 = %s", got)
	}
}

func TestLoadRejectsStackRegionMistakes(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ file, want string }{
		"an unknown environment": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    eu-west-2: { qa: eu-west-1 }\n",
			`unknown environment "qa": the file's are dev, prod, staging`,
		},
		"a region in two stacks": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    eu-west-2: { dev: eu-west-1 }\n    eu-west-3: { dev: eu-west-1 }\n",
			"dev's eu-west-1 is in two stacks, eu-west-2 and eu-west-3",
		},
		"the stack's own region": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    eu-west-2: { dev: eu-west-2 }\n",
			"eu-west-2 is already in the stack of eu-west-2",
		},
		"a stack that isn't a region": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    global: { dev: eu-west-1 }\n",
			`"global" isn't a region`,
		},
		"an environment's region that isn't": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    eu-west-2: { dev: Ireland }\n",
			`"Ireland" isn't a region`,
		},
		"a provider whose roots aren't by region": {
			stackRegionsEnvironments + "stack_regions:\n  azure:\n    westeurope-1: { dev: northeurope-1 }\n",
			"the roots of azure aren't laid out by region, so there is none to map: use it for aws",
		},
		"an unknown provider": {
			stackRegionsEnvironments + "stack_regions:\n  azurerm:\n    eu-west-2: { dev: eu-west-1 }\n",
			`unknown provider "azurerm"`,
		},
		"no environments": {
			"version: 1\nstack_regions:\n  aws:\n    eu-west-2: { dev: eu-west-1 }\n",
			"add environments: to it",
		},
		"a list of regions": {
			stackRegionsEnvironments + "stack_regions:\n  aws:\n    eu-west-2: { dev: [eu-west-1, eu-west-3] }\n",
			"cannot unmarshal",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(write(t, tc.file), regionProfiles())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
}
