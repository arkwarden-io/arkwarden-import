// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/internal/sentence"
)

// DiscoverInput is the discover tool's input.
type DiscoverInput struct {
	Scope
	Selection string `json:"selection" jsonschema:"the selection file to write, such as selection.yaml"`
	// Config is --config, checked as the other paths are.
	Config string `json:"config,omitempty" jsonschema:"a configuration file, as --config takes it, which sets what the other parameters don't, such as the services and regions"`
	// App is --app, a flag per seed.
	App []string `json:"app,omitempty" flag:"app,each" jsonschema:"scope the selection file to an application: include these seeds and everything they refer to, directly or through each other, as far as the listing says, and leave the rest out with a reason that names the application; a seed is a resource's import ID or ARN, or tag:<key>=<value> (tag:<key> for any value) for every resource with the tag; list the services the application uses; adds no request to the cloud, and fails if a seed names no listed resource"`
	// AppDependents is --app-dependents.
	AppDependents bool `json:"app_dependents,omitempty" flag:"app-dependents" jsonschema:"with app, include the resources that refer to the seeds too, and those that refer to them in turn, such as the listeners of a load balancer"`
}

// SelectionSummary counts a selection file's resources.
type SelectionSummary struct {
	Selection string      `json:"selection"`
	Included  int         `json:"included"`
	Excluded  int         `json:"excluded"`
	Types     []TypeCount `json:"types"`
	// Exclusions are the first excluded resources, up to maxExclusions,
	// with the reasons.
	Exclusions []string `json:"exclusions,omitempty"`
	// MoreExclusions counts the excluded resources Exclusions leaves out:
	// the selection file names every one.
	MoreExclusions int `json:"more_exclusions,omitempty"`
	// Policy says what the file records of its entries' last judgement by
	// OPA policies (arkwarden-import discover --policy or policy), if any.
	Policy *SelectionPolicy `json:"policy,omitempty"`
}

// SelectionPolicy counts what the policies said about the entries of a
// selection file that include a resource, as the file stores it. Nothing
// is judged again to say so.
type SelectionPolicy struct {
	// Selected counts the entries that include a resource, and Breaking
	// those of them with a finding; Failures counts the breaking entries
	// with a deny finding, Warnings those with warn findings alone.
	Selected int `json:"selected"`
	Breaking int `json:"breaking"`
	Failures int `json:"failures"`
	Warnings int `json:"warnings"`
	// Stale says the entries were edited after the judgement, so that the
	// findings may no longer be about them: arkwarden-import policy
	// judges again.
	Stale bool `json:"stale,omitempty"`
}

// maxExclusions is how many excluded resources a summary names: an
// organisation can have tens of thousands, too many for an agent's
// context, and the selection file has them all.
const maxExclusions = 50

// TypeCount counts one type's resources in a selection.
type TypeCount struct {
	Type     string `json:"type"`
	Included int    `json:"included"`
	Excluded int    `json:"excluded"`
}

// discoverConfirmation names the discover tool's request for the user's
// confirmation, which only a run with a profile asks for.
const discoverConfirmation = "confirm_discover"

func (t *tools) discover(ctx context.Context, req *mcp.CallToolRequest, in DiscoverInput) (*mcp.CallToolResult, *SelectionSummary, error) {
	args, err := t.providers.commandArgs("discover", in.Scope, in)
	if err != nil {
		return nil, nil, err
	}
	if in.Selection == "" {
		return nil, nil, errors.New("selection is required")
	}
	if in.Selection, err = t.withinForWrite("selection", in.Selection); err != nil {
		return nil, nil, err
	}
	// Discover merges into the file if it is there.
	if err := t.checkExisting("selection", in.Selection); err != nil {
		return nil, nil, err
	}
	config, err := t.loadConfig(&in.Config, configUse{tool: "discover", provider: in.Provider, providers: t.providers})
	if err != nil {
		return nil, nil, err
	}
	defer config.remove()
	scope, err := config.scope(in.Scope)
	if err != nil {
		return nil, nil, err
	}
	if err := checkQueryEngine(scope, config.engine("")); err != nil {
		return nil, nil, err
	}
	args = append(args, config.flag()...)
	// discover saves what it lists under the output directory: the default
	// one, but under the root rather than where the server runs.
	out, err := t.withinForWrite("out", report.DefaultOut)
	if err != nil {
		return nil, nil, err
	}
	if err := t.linksStayUnder("out", out); err != nil {
		return nil, nil, err
	}
	// Never the picker: the client talks to this process over stdio.
	args = append(args, "--pick=false", "--out="+out, "--selection="+in.Selection)
	// discover reads the cloud with the credentials this server has, and
	// returns what it lists to the agent. A profile, which the agent or the
	// configuration file names, reads it with another identity of the
	// user's, and accounts, an organization, folders or a management group,
	// or other subscriptions or projects than the credentials' own, read
	// more of the cloud with the same identity: the user confirms that, as
	// for an import. The credentials' own default scope isn't confirmed.
	if why := widerScope(scope); why != "" {
		profile, err := t.providers.profile(in.Provider)
		if err != nil {
			return nil, nil, err
		}
		reads, err := scopeText(scope, profile)
		if err != nil {
			return nil, nil, err
		}
		with := ""
		if scope.Profile != "" {
			with = fmt.Sprintf(", with the credentials of the profile %q", scope.Profile)
		}
		if asked := t.confirm(req, userConfirmation{
			name:      discoverConfirmation,
			state:     confirmationState(args, config.sum()),
			message:   fmt.Sprintf("List %s into %q%s? It reads %s. What it lists, its names and tags, is shown to the agent. arkwarden-import reads the cloud and writes the selection file; it never changes your cloud or your state.", reads, in.Selection, with, why) + config.message(),
			command:   args,
			cannotAsk: "The user has to confirm listing with another profile or a wider scope",
			declined:  "The user didn't confirm listing with that profile or scope, so nothing was listed.",
		}); asked != nil {
			return asked, nil, nil
		}
	}
	_, stderr, code, err := t.runReporting(ctx, req, config.run(args))
	if err != nil {
		return nil, nil, err
	}
	if stopped(code) {
		// It may have stopped before it wrote the selection file: one that
		// is there may be an earlier run's.
		return outputErrorResult(fmt.Sprintf("discover was stopped (exit code %d), so the selection file is not read:\n%s", code, tail(stderr))), nil, nil
	}
	if code == report.ExitCouldNotRun {
		// Nothing was written: a selection file that is there is an old one.
		return outputErrorResult(fmt.Sprintf("discover couldn't run (exit code %d):\n%s", code, tail(stderr))), nil, nil
	}
	summary, err := summarize(in.Selection)
	if err != nil {
		return nil, nil, fmt.Errorf("discover exited with %d: %w\n%s\n%s", code, err, dataNotice, tail(stderr))
	}
	text := fmt.Sprintf("%s lists %d resources: %d included, %d excluded.", in.Selection, summary.Included+summary.Excluded, summary.Included, summary.Excluded)
	if summary.MoreExclusions > 0 {
		text += fmt.Sprintf(" The summary names the first %d exclusions and leaves out %d more: %s has them all.", maxExclusions, summary.MoreExclusions, in.Selection)
	}
	if code != 0 {
		text += fmt.Sprintf(" Some services couldn't be listed (exit code %d):\n%s", code, tail(stderr))
	}
	return textResult(text), summary, nil
}

// summarize counts what a selection file includes.
func summarize(path string) (*SelectionSummary, error) {
	f, err := selection.Load(path)
	if err != nil {
		return nil, err
	}
	s := f.Summary()
	summary := &SelectionSummary{Selection: path, Included: s.Included, Excluded: s.Excluded}
	for _, c := range s.Types {
		summary.Types = append(summary.Types, TypeCount(c))
	}
	if f.Policy != nil {
		judged := policycheck.Summarize(f)
		summary.Policy = &SelectionPolicy{Selected: judged.Selected, Breaking: judged.Breaking, Failures: judged.Failures, Warnings: judged.Warnings}
		if inputs, err := policycheck.InputsDigest(f); err != nil || inputs != f.Policy.Inputs {
			summary.Policy.Stale = true
		}
	}
	for _, e := range s.Exclusions {
		if len(summary.Exclusions) == maxExclusions {
			summary.MoreExclusions++
			continue
		}
		summary.Exclusions = append(summary.Exclusions, fmt.Sprintf("%s %s: %s", e.Type, e.ID, e.Reason))
	}
	return summary, nil
}

// widerScope says why scope reads more than the credentials this server has
// would read by default, in words that follow "It reads", or returns "" if
// it doesn't: another profile, accounts, an organization, folders or a
// management group, or more subscriptions or projects than one, or one
// other than the environment's own, where it names one.
func widerScope(s Scope) string {
	var why []string
	if s.Profile != "" {
		why = append(why, "the profile "+s.Profile+"'s identity")
	}
	if len(s.Accounts) > 0 {
		why = append(why, "accounts other than the credentials' own ("+strings.Join(s.Accounts, ", ")+")")
	}
	if s.Organization != "" {
		why = append(why, "every active project of the organization "+s.Organization)
	}
	if len(s.Folders) > 0 {
		why = append(why, "every active project of the folders "+strings.Join(s.Folders, ", "))
	}
	if s.ManagementGroup != "" {
		why = append(why, "every enabled subscription under the management group "+s.ManagementGroup)
	}
	if otherThanDefault(s.Subscriptions, "ARM_SUBSCRIPTION_ID") {
		why = append(why, "the subscriptions "+strings.Join(s.Subscriptions, ", "))
	}
	if otherThanDefault(s.Projects, "GOOGLE_CLOUD_PROJECT", "GOOGLE_PROJECT", "CLOUDSDK_CORE_PROJECT") {
		why = append(why, "the projects "+strings.Join(s.Projects, ", "))
	}
	return sentence.List(why, "and")
}

// otherThanDefault reports whether ids name more than one, or one that is
// not the value of any of the environment variables, which hold the
// credentials' own. A single one with no default set to compare with is
// what the credentials need to run at all, so it isn't wider.
func otherThanDefault(ids []string, env ...string) bool {
	switch len(ids) {
	case 0:
		return false
	case 1:
		for _, name := range env {
			if v := os.Getenv(name); v != "" {
				return v != ids[0]
			}
		}
		return false
	}
	return true
}
