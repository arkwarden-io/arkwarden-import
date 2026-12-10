// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// verifyExitHelp says what the verify tool's exit codes mean, for its
// description.
const verifyExitHelp = "Exit code 0 means every check passed, 1 that one failed, and 2 that a root couldn't be checked."

// VerifyInput is the verify tool's input: the parameters of drift's that
// verify's command has as flags. It has no parameter that names a binary
// to run, a policy directory, whose Rego could call out, or a file outside
// the root, which the command line takes and the tools never do. Its
// fields are those of DriftInput, for the checks of the roots, their
// confirmation and the settings it names to be the same (see asDrift).
type VerifyInput struct {
	Out    string `json:"out" jsonschema:"the output directory of an import, whose roots were edited"`
	Engine string `json:"engine,omitempty" flag:"engine" jsonschema:"terraform (the default) or tofu"`
	// Config is --config, checked as the other paths are.
	Config string `json:"config,omitempty" jsonschema:"a configuration file, as --config takes it, that sets engine or engine-timeout under settings, which apply where not given here; a file that sets anything else, such as the import's scope, backend or environments, is refused"`
	// Roots are --root patterns.
	Roots []string `json:"roots,omitempty" flag:"root,each" jsonschema:"check only the roots whose path in the output directory, or a directory it is in, matches one of these patterns, such as aws/*/eu-west-2 (default: every root)"`
	// Parallel is --parallel, 0 for its default.
	Parallel int `json:"parallel,omitempty" flag:"parallel" jsonschema:"how many roots to check at once (default 1); each runs its own Terraform"`
	// Environments are --environment names.
	Environments []string `json:"environments,omitempty" flag:"environment" jsonschema:"for a root environments share, the environments to plan it as, each with its var files, with the credentials the server runs with, or all for every one under its vars/, if they reach every one (default: every environment)"`
	// Catalogue is --catalogue.
	Catalogue string `json:"catalogue,omitempty" jsonschema:"the directory of catalogue files the import used, which add to or override the built-in catalogue: the arguments it says are kept only in state aren't changes"`
	// EngineTimeout is --engine-timeout, "" for its default.
	EngineTimeout string `json:"engine_timeout,omitempty" flag:"engine-timeout" jsonschema:"the longest time one Terraform or OpenTofu command, such as the plan of one root, may run, as a duration such as 30m or 2h (default 1h; 0 for no limit)"`
	// EngineParallelism is --engine-parallelism, 0 for its default.
	EngineParallelism int `json:"engine_parallelism,omitempty" flag:"engine-parallelism" jsonschema:"how many resources Terraform or OpenTofu handles at once in each plan, as its -parallelism (default 0: Terraform's own default of 10)"`
	// ForceUnlock is --force-unlock.
	ForceUnlock bool `json:"force_unlock,omitempty" flag:"force-unlock" jsonschema:"check even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock"`
}

// asDrift returns in as the input of drift, which has the same fields:
// the conversion fails to compile when the two differ.
func (in VerifyInput) asDrift() DriftInput { return DriftInput(in) }

// VerifyResult is what the verify tool found: whether the roots are still
// clean, and for each root which checks failed and, for a plan, what it
// would change.
type VerifyResult struct {
	ExitCode int `json:"exit_code"`
	// Clean says the edit is proven: every root was checked, every check
	// of the gate passed, and the plan of each ran and showed nothing but
	// the imports (and the arguments the catalogue keeps in state alone).
	// When it isn't, undo the edit; never apply.
	Clean bool `json:"clean"`
	// Totals count the roots (and, for a root environments share, the
	// environments), by how they fared.
	Totals VerifyTotals `json:"totals"`
	// Roots are the roots that didn't pass first, then those that did,
	// up to maxVerifyRoots; MoreRoots counts those left out, all of which
	// passed.
	Roots     []VerifyRoot `json:"roots"`
	MoreRoots int          `json:"more_roots,omitempty"`
	// Report is verify.json, which has every root's checks.
	Report string `json:"report"`
}

// VerifyTotals count the roots verify checked.
type VerifyTotals struct {
	Roots int `json:"roots"`
	// Passed are the roots whose every check passed, Failed those with a
	// check that didn't, and NotChecked those that couldn't be checked.
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	NotChecked int `json:"not_checked"`
}

// VerifyRoot is one root's result, for an environment of it when it is
// a root environments share.
type VerifyRoot struct {
	Path        string `json:"path"`
	Environment string `json:"environment,omitempty"`
	// Passed says every check passed and the root could be checked.
	Passed bool `json:"passed"`
	// PlanClean says the plan check ran and passed: the plan imports the
	// resources and changes nothing else.
	PlanClean bool `json:"plan_clean"`
	// Error is why the root couldn't be checked, if it couldn't: its first
	// line, cut to maxLine bytes; verify.json has the whole error.
	Error  string        `json:"error,omitempty"`
	Checks []VerifyCheck `json:"checks"`
	// Changes are the first changes the plan has besides the imports, as
	// many as maxVerifyChanges, with what the plan does to each; the
	// edit that made them is the one to undo. MoreChanges counts those
	// left out, which the plan check's details and verify.json have.
	Changes     []report.VerifyChange `json:"changes,omitempty"`
	MoreChanges int                   `json:"more_changes,omitempty"`
}

// VerifyCheck is the outcome of one check of the verification gate.
type VerifyCheck struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Skipped bool   `json:"skipped,omitempty"`
	// Details say why a check failed or was skipped: the first
	// maxVerifyDetails of them, each cut to maxLine bytes; none for a
	// check that passed.
	Details []string `json:"details,omitempty"`
}

// The bounds of a verify result: an estate's roots are many, and an
// edit that breaks a root can change every resource in it, too much for
// an agent's context, and verify.json has all of it.
const (
	maxVerifyRoots   = 200
	maxVerifyChanges = 50
	maxVerifyDetails = 10
)

// verifyConfirmation names the verify tool's request for the user's
// confirmation.
const verifyConfirmation = "confirm_verify"

func (t *tools) verify(ctx context.Context, req *mcp.CallToolRequest, in VerifyInput) (*mcp.CallToolResult, *VerifyResult, error) {
	d := in.asDrift()
	args, config, roots, err := t.driftArgs("verify", "verify", &d)
	if err != nil {
		return nil, nil, err
	}
	defer config.remove()
	flags, err := flagArgs(d)
	if err != nil {
		return nil, nil, err
	}
	args = append(append(args, flags...), "--", d.Out)
	// A person confirms running Terraform on the roots, as for drift.
	if asked := t.confirm(req, userConfirmation{
		name:      verifyConfirmation,
		state:     confirmationState(args, roots, config.sum()),
		message:   verifyQuestion(d) + "?" + runSettings(d, "a clean plan") + verifyRunsTerraform(config),
		command:   args,
		cannotAsk: "The user has to confirm running Terraform on the roots",
		declined:  "The user didn't confirm running Terraform on the roots as they are now, so verify didn't run.",
	}); asked != nil {
		return asked, nil, nil
	}
	stdout, stderr, code, err := t.runReporting(ctx, req, withRootsDigest(config.run(args), roots))
	if err != nil {
		return nil, nil, err
	}
	verified, err := decodeVerify(stdout)
	if err != nil {
		what := "verify couldn't run"
		if stopped(code) {
			what = "verify was stopped"
		}
		return outputErrorResult(fmt.Sprintf("%s (exit code %d):\n%s", what, code, tail(stderr))), nil, nil
	}
	result := verifyResult(verified, code, d.Out)
	return textResult(verifyText(result)), result, nil
}

// verifiedRoot is a root's entry of verify's JSON output, as
// importer's verifiedRoot writes it (see schemas/verify-v1.schema.json).
type verifiedRoot struct {
	Path        string                `json:"path"`
	Environment string                `json:"environment"`
	Checks      []report.Check        `json:"checks"`
	Changes     []report.VerifyChange `json:"changes"`
	Error       string                `json:"error"`
}

// decodeVerify reads the JSON verify prints with --format json: an
// array, which a run that couldn't start doesn't print.
func decodeVerify(content []byte) ([]verifiedRoot, error) {
	var roots []verifiedRoot
	if err := json.NewDecoder(bytes.NewReader(content)).Decode(&roots); err != nil {
		return nil, err
	}
	return roots, nil
}

// verifyResult is what verify printed, roots, from a run that exited with
// code on the output directory out.
func verifyResult(roots []verifiedRoot, code int, out string) *VerifyResult {
	result := &VerifyResult{
		ExitCode: code,
		Roots:    []VerifyRoot{},
		Report:   filepath.Join(out, report.Dir, report.VerifyJSONFile),
	}
	result.Totals.Roots = len(roots)
	var failing, passing []VerifyRoot
	// allPlanClean is whether every root planned clean, those the result
	// leaves out as well as those it lists.
	allPlanClean := true
	for _, r := range roots {
		root := verifyRoot(r)
		switch {
		case r.Error != "":
			result.Totals.NotChecked++
		case !root.Passed:
			result.Totals.Failed++
		default:
			result.Totals.Passed++
		}
		if !root.PlanClean {
			allPlanClean = false
		}
		if root.Passed {
			passing = append(passing, root)
		} else {
			failing = append(failing, root)
		}
	}
	// A root that didn't pass is the one to look at, so it comes first.
	for _, root := range append(failing, passing...) {
		if len(result.Roots) == maxVerifyRoots {
			result.MoreRoots++
			continue
		}
		result.Roots = append(result.Roots, root)
	}
	result.Clean = code == report.ExitOK && result.Totals.Roots > 0 && result.Totals.Passed == result.Totals.Roots && allPlanClean
	return result
}

// verifyRoot is r as a verify result lists it.
func verifyRoot(r verifiedRoot) VerifyRoot {
	root := VerifyRoot{Path: r.Path, Environment: r.Environment, Error: quoteError(r.Error, report.VerifyJSONFile), Checks: []VerifyCheck{}, Passed: r.Error == ""}
	for _, c := range r.Checks {
		check := VerifyCheck{Name: c.Name, Passed: c.Passed, Skipped: c.Skipped}
		if !c.Passed {
			root.Passed = false
		}
		if c.Name == gate.CheckPlan {
			root.PlanClean = c.Passed && !c.Skipped
		}
		if !c.Passed || c.Skipped {
			check.Details = boundedDetails(c.Details, r.Changes, c.Name == gate.CheckPlan)
		}
		root.Checks = append(root.Checks, check)
	}
	if !root.Passed {
		root.PlanClean = root.PlanClean && r.Error == ""
	}
	for _, c := range r.Changes {
		if len(root.Changes) == maxVerifyChanges {
			root.MoreChanges++
			continue
		}
		root.Changes = append(root.Changes, c)
	}
	return root
}

// boundedDetails returns the first maxVerifyDetails of details, each
// cut to maxLine bytes. Those of the plan check that say what a change in
// changes does are left out, as the result lists the change.
func boundedDetails(details []string, changes []report.VerifyChange, plan bool) []string {
	var kept []string
	for _, d := range details {
		if plan && slices.ContainsFunc(changes, func(c report.VerifyChange) bool { return strings.HasPrefix(d, c.Address+": ") }) {
			continue
		}
		if len(kept) == maxVerifyDetails {
			kept = append(kept, fmt.Sprintf("and %d more in verify.json", len(details)-len(kept)))
			break
		}
		if len(d) > maxLine {
			d = d[:cutAt([]byte(d), maxLine)] + " [cut]"
		}
		kept = append(kept, d)
	}
	return kept
}

// verifyText summarises result.
func verifyText(result *VerifyResult) string {
	t := result.Totals
	text := fmt.Sprintf("Verified %d roots: %d passed, %d failed a check, %d couldn't be checked (exit code %d).", t.Roots, t.Passed, t.Failed, t.NotChecked, result.ExitCode)
	if result.Clean {
		text += " The plan of every root is clean: it imports the resources and changes nothing else."
	} else {
		text += " Not clean: undo the edit that broke it and verify again; never apply."
	}
	for _, r := range result.Roots {
		if r.Passed {
			continue
		}
		name := r.Path
		if r.Environment != "" {
			name += " (" + r.Environment + ")"
		}
		switch {
		case r.Error != "":
			text += fmt.Sprintf("\n%s couldn't be checked: %s", name, r.Error)
		default:
			var failed []string
			for _, c := range r.Checks {
				if !c.Passed {
					failed = append(failed, c.Name)
				}
			}
			text += fmt.Sprintf("\n%s failed %s", name, strings.Join(failed, ", "))
			if n := len(r.Changes) + r.MoreChanges; n > 0 {
				text += fmt.Sprintf(": the plan would change %d resources", n)
			}
		}
	}
	if result.MoreRoots > 0 {
		text += fmt.Sprintf("\nThe result lists the first %d roots and leaves out %d more, which passed: %s has every root.", maxVerifyRoots, result.MoreRoots, result.Report)
	}
	return text
}

// verifyQuestion asks the user to check the roots of in, those its roots
// patterns match, as its environments, without the question mark, for a
// confirmation to go on.
func verifyQuestion(in DriftInput) string {
	question := fmt.Sprintf("Check the roots in %q", in.Out)
	if len(in.Roots) > 0 {
		question += " that match " + quoteAll(in.Roots)
	}
	if len(in.Environments) > 0 {
		question += " as the environments " + quoteAll(in.Environments)
	}
	return question + " again, after an edit, with the verification gate: format, validate, a plan that shows nothing but the imports, the output standard, scanners, secrets and determinism"
}

// verifyRunsTerraform says, for a confirmation, what a verify run does,
// and what config, the configuration file, if any, sets.
func verifyRunsTerraform(config *toolConfig) string {
	return " verify runs Terraform's init and plan on a copy of each root, which run the providers and modules it names with the credentials this server has, and read the cloud: they were checked to be those arkwarden-import generates roots with, but confirm only for roots you trust. Secret variables take the values of the roots' own var files, never of this server's environment." +
		config.message() +
		" arkwarden-import reads the cloud and writes only the verification results; it never applies anything, nor changes the roots or the state."
}
