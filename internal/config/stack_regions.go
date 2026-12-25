// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/sentence"
)

// StackRegions say which environments' regions are one stack when the
// environments' roots merge (see Environments): by provider command, such
// as aws, then by the stack's region, the environments whose region joins
// it, each with that region:
//
//	stack_regions:
//	  aws:
//	    eu-west-2:
//	      dev: eu-west-1
//
// puts the roots of dev's eu-west-1 in the stack of eu-west-2, with those
// of the environments that are in eu-west-2 themselves. The stack's
// region names the merged root's directory. Without a mapping, a stack is
// the roots of one provider, region and service. A stack takes one root of
// each environment, so an environment the mapping names for a stack has
// its root of that region in it, and not its root of the stack's own
// region.
type StackRegions map[string]map[string]map[string]string

// regionName is the shape of the regions that name a stack's roots, such
// as AWS's eu-west-2 or us-gov-east-1, which excludes global, the
// pseudo-region of the roots of global services.
var regionName = regexp.MustCompile(`^[a-z]+(-[a-z]+)+-[0-9]+$`)

// StackRegion returns the region of the stack that the roots of env in
// region belong to, for the provider command: the region the file says
// env's region joins, else region. It returns "" where they belong to none,
// as the file names another of env's regions, named, for the stack of
// region: the roots keep roots of their own.
func (s StackRegions) StackRegion(command, env, region string) (stack, named string) {
	for stack, joining := range s[command] {
		if joining[env] == region {
			return stack, ""
		}
	}
	if named = s[command][region][env]; named != "" {
		return "", named
	}
	return region, ""
}

// check returns why s doesn't map the regions of envs, the file's
// environments, onto stacks: a provider command whose roots aren't laid
// out by region, a mapping without environments, an environment the file
// doesn't have, a name that isn't a region, a region that is the stack's
// own, or one of an environment that two stacks take. profiles are those
// of the provider commands the binary is built with.
func (s StackRegions) check(envs Environments, profiles []harvest.Profile) error {
	if len(s) == 0 {
		return nil
	}
	if len(envs) == 0 {
		return fmt.Errorf("it maps the regions of the environments the file names: add environments: to it")
	}
	names := slices.Sorted(maps.Keys(envs))
	for _, command := range slices.Sorted(maps.Keys(s)) {
		i := slices.IndexFunc(profiles, func(p harvest.Profile) bool { return p.Command == command })
		if i < 0 {
			return unknownProvider(command, profiles)
		}
		if profiles[i].Merge.RegionArgument == "" {
			return fmt.Errorf("%s: the roots of %s aren't laid out by region, so there is none to map: use it for %s", command, command, sentence.List(regionCommands(profiles), "or"))
		}
		taken := map[string]string{} // "env region" to the stack that has it
		for _, stack := range slices.Sorted(maps.Keys(s[command])) {
			if !regionName.MatchString(stack) {
				return fmt.Errorf("%s: %q isn't a region, such as eu-west-2: name the stack by the region of the environments that don't need mapping", command, stack)
			}
			for _, env := range slices.Sorted(maps.Keys(s[command][stack])) {
				region := s[command][stack][env]
				switch {
				case !slices.Contains(names, env):
					return fmt.Errorf("%s: %s: unknown environment %q: the file's are %s", command, stack, env, strings.Join(names, ", "))
				case !regionName.MatchString(region):
					return fmt.Errorf("%s: %s: %s: %q isn't a region, such as eu-west-2", command, stack, env, region)
				case region == stack:
					return fmt.Errorf("%s: %s: %s: %s is already in the stack of %s: leave it out", command, stack, env, region, stack)
				}
				key := env + " " + region
				if other, dup := taken[key]; dup {
					return fmt.Errorf("%s: %s's %s is in two stacks, %s and %s", command, env, region, other, stack)
				}
				taken[key] = stack
			}
		}
	}
	return nil
}

// regionCommands returns the provider commands of profiles whose roots
// are laid out by region.
func regionCommands(profiles []harvest.Profile) []string {
	var commands []string
	for _, p := range profiles {
		if p.Merge.RegionArgument != "" {
			commands = append(commands, p.Command)
		}
	}
	slices.Sort(commands)
	return commands
}
