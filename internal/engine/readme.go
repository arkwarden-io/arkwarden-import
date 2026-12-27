// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/report/mdtext"
)

// GitignoreFile keeps state, plans, Terraform's working directory, variable
// values and arkwarden-import's checkpoints (.arkwarden-import) out of version
// control. Variable files can hold the secret values variables.tf asks for.
const GitignoreFile = `.terraform/
*.tfstate
*.tfstate.*
*.tfplan
crash.log
crash.*.log
*.tfvars
*.tfvars.json
override.tf
override.tf.json
*_override.tf
*_override.tf.json
.arkwarden-import/
`

// readmeFile describes a directory Generate wrote: what it imports, the
// secret variables to set, what was left out, and the steps to take it
// under management.
func readmeFile(result *Result) []byte {
	total := len(result.Imported)
	if total == 0 && len(result.Removed) > 0 {
		return handedOverReadme(result)
	}
	var b strings.Builder
	b.WriteString("# Imported resources\n\n")
	fmt.Fprintf(&b, "arkwarden-import generated this configuration for %d existing %s:\n\n", total, plural(total, "resource", "resources"))
	b.WriteString(importedTypesTable(result.Imported))

	b.WriteString("\n## Next steps\n\n")
	step := 1
	if len(result.Secrets) > 0 {
		b.WriteString(secretsStep(step, result.Secrets))
		step++
	}
	removes := len(result.Removed) > 0 || len(result.Retyped) > 0 || len(result.Forgotten) > 0
	b.WriteString(planStep(step, result, removes))
	fmt.Fprintf(&b, "%d. %s\n", step+1, applyStepText(result))
	if len(result.Moves) > 0 || removes {
		fmt.Fprintf(&b, "%d. Delete `%s` and `%s`: the import, moved and removed blocks have done their job.\n", step+2, rootfile.ImportsFileName, rootfile.MovesFileName)
	} else {
		fmt.Fprintf(&b, "%d. Delete `%s`: the import blocks have done their job.\n", step+2, rootfile.ImportsFileName)
	}
	if calls := importingCalls(result); len(calls) > 0 {
		b.WriteString(moduleImportsStep(step+3, calls))
	}
	b.WriteString(readmeClosingSections(result))
	return []byte(b.String())
}

// importedTypesTable is the README table of how many resources of each type
// were imported, by type name.
func importedTypesTable(imported []rootfile.Import) string {
	types := map[string]int{}
	for _, imp := range imported {
		types[imp.Type]++
	}
	names := make([]string, 0, len(types))
	for t := range types {
		names = append(names, t)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("| Type | Count |\n|---|---|\n")
	for _, t := range names {
		fmt.Fprintf(&b, "| `%s` | %d |\n", t, types[t])
	}
	return b.String()
}

// secretsStep is the README step n that lists the secret variables to set.
func secretsStep(n int, secrets []secret.Variable) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d. Set the secret variables in `%s`. arkwarden-import never writes secret values into the configuration: set each from your secret store, such as AWS Secrets Manager, Azure Key Vault or Google Secret Manager, or with `TF_VAR_<name>`, and keep the values out of version control (`.gitignore` excludes `.tfvars` files):\n\n", n, hclfile.VariablesFileName)
	for _, s := range secrets {
		fmt.Fprintf(&b, "   - `%s`: %s of `%s`\n", s.Variable, s.Attribute, s.Address)
	}
	b.WriteString("\n")
	return b.String()
}

// planStep is the README step n that runs terraform init and plan, saying
// what the plan should show; removes is whether the root removes, retypes or
// forgets resources.
func planStep(n int, result *Result, removes bool) string {
	planned := "Every resource should be planned for import,"
	switch {
	case len(result.Moves) > 0 && removes:
		planned = fmt.Sprintf("Every resource should be planned for import, or as moved for those `%s` moves, or as forgotten, not destroyed, for those it removes (see Moves),", rootfile.MovesFileName)
	case len(result.Moves) > 0:
		planned = fmt.Sprintf("Every resource should be planned for import, or as moved for those `%s` moves (see Moves),", rootfile.MovesFileName)
	case removes:
		planned = fmt.Sprintf("Every resource should be planned for import, or as forgotten, not destroyed, for those `%s` removes (see Moves),", rootfile.MovesFileName)
	}
	if stateOnlyUpdates(result.Gate) {
		// Such as Google Cloud labels, which an import leaves out of state.
		return fmt.Sprintf("%d. Run `terraform init` and `terraform plan`. %s with no changes but the updates the checks below list: to arguments the provider keeps only in state, which the import leaves unset.\n", n, planned)
	}
	return fmt.Sprintf("%d. Run `terraform init` and `terraform plan`. %s with no changes.\n", n, planned)
}

// applyStepText is the text of the README step that applies, which says in
// what order to apply the roots that hand resources over.
func applyStepText(result *Result) string {
	step := "Run `terraform apply` to record the resources in state"
	switch {
	case len(result.Removed) > 0 && len(result.Arrived) > 0:
		step += ", after applying the roots the resources it imports come from, and before applying the roots those it removes go to (see Moves)"
	case len(result.Removed) > 0:
		step += ", before applying the roots those it removes go to (see Moves)"
	case len(result.Arrived) > 0:
		step += ", after applying the roots the resources it imports from other roots come from (see Moves)"
	}
	// Only the Google provider has terraform_labels, and its update of them
	// calls the API, unlike other updates of arguments kept in state.
	plan := result.Gate.Named(gate.CheckPlan)
	if plan.Passed && slices.ContainsFunc(plan.Details, func(d string) bool {
		return strings.Contains(d, gate.StateOnlyChange) && strings.Contains(d, "terraform_labels")
	}) {
		return step + ". It changes no value in the cloud, but the Google provider updates each resource whose labels the plan updates to the labels it already has, so apply with credentials that may update those resources, such as your deployment identity."
	}
	return step + ". It changes nothing in the cloud."
}

// readmeClosingSections is what follows the README's next steps: the left
// out resources, moves, those gone from the cloud, modules, warnings and the
// gate's checks.
func readmeClosingSections(result *Result) string {
	var b strings.Builder
	if len(result.Rejected) > 0 {
		fmt.Fprintf(&b, "\n## Left out\n\nTerraform couldn't import these resources, or generate valid configuration for them. `%s` has their blocks and errors: fix them and move the import blocks into `%s` and the resources into the configuration, or leave the resources out.\n\n", rootfile.RejectedFileName, rootfile.ImportsFileName)
		for _, r := range result.Rejected {
			fmt.Fprintf(&b, "- `%s`\n", r.Address)
		}
	}
	b.WriteString(movesSection(result))
	if len(result.NotInCloud) > 0 {
		b.WriteString(notInCloudSection(result.NotInCloud))
	}
	if len(result.Modules) > 0 {
		b.WriteString(modulesSection(result.Modules))
	}
	if len(result.Warnings) > 0 {
		b.WriteString("\n## Warnings\n\n")
		for _, w := range result.Warnings {
			fmt.Fprintf(&b, "- %s.\n", mdtext.Prose(w))
		}
	}
	b.WriteString(gate.ChecksSection(result.Gate))
	return b.String()
}

// handedOverReadme describes a root whose resources all go to other roots
// now (see Vacate): what is left to do is forget them.
func handedOverReadme(result *Result) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "# Handed over resources\n\narkwarden-import generated this root before. Its resources now go to other roots of the output, which import them, so it keeps only what Terraform needs to forget them: `%s`, `%s` and `%s`.\n", rootfile.VersionsFileName, rootfile.ProvidersFileName, rootfile.MovesFileName)
	b.WriteString("\n## Next steps\n\n")
	fmt.Fprintf(&b, "1. Run `terraform init` and `terraform plan`. Every resource the removed blocks in `%s` remove should be planned as forgotten, not destroyed, with no other changes.\n", rootfile.MovesFileName)
	b.WriteString("2. Run `terraform apply`, before applying the roots the resources go to (see Moves). It removes them from this root's state, and changes nothing in the cloud.\n")
	fmt.Fprintf(&b, "3. Delete `%s`: the removed blocks have done their job, and the root manages nothing.\n", rootfile.MovesFileName)
	b.WriteString(movesSection(result))
	b.WriteString(gate.ChecksSection(result.Gate))
	return []byte(b.String())
}

// stateOnlyUpdates reports whether the plan check passed with resources
// that update state-only arguments (see gate.PlanCheck).
func stateOnlyUpdates(checks gate.Gate) bool {
	c := checks.Named(gate.CheckPlan)
	return c.Passed && slices.ContainsFunc(c.Details, func(d string) bool { return strings.Contains(d, gate.StateOnlyChange) })
}

// modulesSection lists the module calls and the clusters of resources that
// stayed in the root, with why.
func modulesSection(calls []ModuleCall) string {
	var b strings.Builder
	b.WriteString("\n## Modules\n\n")
	var declined []ModuleCall
	made := 0
	for _, c := range calls {
		if c.Declined != "" {
			declined = append(declined, c)
			continue
		}
		if made == 0 {
			b.WriteString("These resources are managed through modules. arkwarden-import kept each module call only because the plan was the same as with the resources in the root.\n\n| Call | Module | Resources |\n|---|---|---|\n")
		}
		made++
		source := "`" + c.Source + "`"
		if c.Version != "" {
			source += " " + c.Version
		}
		fmt.Fprintf(&b, "| `module.%s` | %s | %s |\n", c.Name, source, codeList(c.Resources))
	}
	if len(declined) > 0 {
		if made > 0 {
			b.WriteString("\n")
		}
		b.WriteString("These resources stay in the root, as a module couldn't manage them the same way:\n\n")
		for _, c := range declined {
			fmt.Fprintf(&b, "- %s (`%s` %s): %s\n", codeList(c.Resources), c.Source, c.Version, c.Declined)
		}
	}
	return b.String()
}

// importingCalls returns the module calls that pass import_ids.
func importingCalls(result *Result) []ModuleCall {
	var calls []ModuleCall
	for _, m := range result.Modules {
		if m.ImportIDs && m.Declined == "" {
			calls = append(calls, m)
		}
	}
	return calls
}

// moduleImportsStep is the README step that deletes what the modules that
// import their own resources have of their imports: each call's import_ids,
// and in each module its imports.tf and import_ids variable, once every
// root that calls the module has recorded its resources.
func moduleImportsStep(n int, calls []ModuleCall) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d. Delete the imports of the modules that import their own resources, which have done their job too: the `%s` argument of each call below, and in each module it calls, `%s` and the `%s` variable (a module that other roots call too, once they are applied as well):\n\n", n, hclfile.ImportIDsVariable, rootfile.ImportsFileName, hclfile.ImportIDsVariable)
	for _, c := range calls {
		fmt.Fprintf(&b, "   - `module.%s`, from `%s`\n", c.Name, c.Source)
	}
	return b.String()
}

// notInCloudSection lists the resources of the root that the incremental
// import which added to it didn't find in the cloud, where it listed all
// there is, with what to do about them: a plan would create them again,
// and one with its import block still in imports.tf fails, as there is
// nothing to import. arkwarden-import changes nothing the root has, so the
// blocks stay for people to delete, unless it was asked to take them out
// (--remove-gone, see Result.Forgotten), which movesSection lists.
func notInCloudSection(gone []rootfile.Import) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n## No longer in the cloud\n\nThe incremental import that last added to this root didn't find these resources, though it listed every resource of their type where they were: they have been deleted since. The next plan would create them again, and fails while `%s` still has their import blocks. Delete each one's import block, if `%s` still has it, then either delete its resource block, and anything that refers to it, and plan; or, if it should exist, plan to create it again.\n\n", rootfile.ImportsFileName, rootfile.ImportsFileName)
	for _, g := range gone {
		fmt.Fprintf(&b, "- %s (%s)\n", mdtext.Code(g.Type+"."+g.Name), mdtext.Code(g.ID))
	}
	return b.String()
}

// movesSection lists what moves.tf moves: the resources of a root
// generated again at other addresses than before, from where its state
// has them; those of another name of their type now, which its removed
// blocks forget and its import blocks import again; what its removed
// blocks hand over to other roots; and what the root imports that other
// roots hand over, which must be applied first. It is empty if there is
// none of these.
func movesSection(result *Result) string {
	if len(result.Moves) == 0 && len(result.Retyped) == 0 && len(result.Removed) == 0 && len(result.Arrived) == 0 && len(result.Forgotten) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Moves\n")
	if len(result.Moves) > 0 {
		fmt.Fprintf(&b, "\nThese resources have other addresses than when this root was generated before. The moved blocks in `%s` move them in state, so the plan shows each as moved rather than destroyed and created again.\n\n| From | To |\n|---|---|\n", rootfile.MovesFileName)
		for _, m := range result.Moves {
			fmt.Fprintf(&b, "| `%s` | `%s` |\n", m.From, m.To)
		}
	}
	if len(result.Retyped) > 0 {
		fmt.Fprintf(&b, "\nThese resources are of another name of their type now, which no moved block can follow. The removed blocks in `%s` make this root's state forget them where it had them, without destroying them, and the import blocks in `%s` import them again where they are now. Removed blocks with `destroy = false` need Terraform 1.7 or OpenTofu 1.10, so `%s` requires 1.10 or later while `%s` has them.\n\n| Was | Is now |\n|---|---|\n", rootfile.MovesFileName, rootfile.ImportsFileName, rootfile.VersionsFileName, rootfile.MovesFileName)
		for _, r := range result.Retyped {
			fmt.Fprintf(&b, "| `%s` | `%s` |\n", r.From, r.To)
		}
	}
	if len(result.Removed) > 0 {
		fmt.Fprintf(&b, "\nThese resources go to other roots of the output now. The removed blocks in `%s` make this root's state forget them, without destroying them, and the other roots import them. Apply this root first, then the root each goes to: until then, both would manage it. Removed blocks with `destroy = false` need Terraform 1.7 or OpenTofu 1.10, so `%s` requires 1.10 or later while `%s` has them.\n\n| Removed | Goes to |\n|---|---|\n", rootfile.MovesFileName, rootfile.VersionsFileName, rootfile.MovesFileName)
		for _, r := range result.Removed {
			var roots []string
			for _, d := range r.Resources {
				if !slices.Contains(roots, d.Root) {
					roots = append(roots, d.Root)
				}
			}
			sort.Strings(roots)
			to := "another root"
			if len(roots) > 0 {
				to = codeList(roots)
			}
			removed := "`" + r.From + "`"
			if r.Instance != "" {
				// A moved block moves it to From first, for the removed block.
				removed = fmt.Sprintf("`%s`, moved to `%s`", r.Instance, r.From)
			}
			fmt.Fprintf(&b, "| %s | %s |\n", removed, to)
		}
	}
	if len(result.Forgotten) > 0 {
		fmt.Fprintf(&b, "\nThese resources are no longer in the cloud. The removed blocks in `%s` make this root's state forget them, without destroying anything, and their resource and import blocks are deleted. Removed blocks with `destroy = false` need Terraform 1.7 or OpenTofu 1.10, so `%s` requires 1.10 or later while `%s` has them.\n\n", rootfile.MovesFileName, rootfile.VersionsFileName, rootfile.MovesFileName)
		for _, g := range result.Forgotten {
			fmt.Fprintf(&b, "- %s (%s)\n", mdtext.Code(g.Type+"."+g.Name), mdtext.Code(g.ID))
		}
	}
	if len(result.Arrived) > 0 {
		b.WriteString("\nThese resources come from other roots of the output, whose removed blocks make their state forget them. Apply the root each comes from first, then this root, which imports it: until then, both would manage it.\n\n| Imported | Comes from | Was |\n|---|---|---|\n")
		for _, a := range result.Arrived {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` |\n", a.To, a.Root, a.From)
		}
	}
	return b.String()
}

func codeList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = "`" + s + "`"
	}
	return strings.Join(quoted, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// WriteReadme writes the README of dir, a root that holds result.
func WriteReadme(dir string, result *Result) error {
	return fsutil.WriteFile(filepath.Join(dir, rootfile.ReadmeFileName), readmeFile(result), 0o644)
}

// checkReadme runs scanSecrets' checks on the README Generate wrote after
// the gate ran, which the gate couldn't see, with values the secret values
// no file may contain. Should the README hold one, G6 fails and the README
// is written again to say so.
func checkReadme(dir string, result *Result, values []string) error {
	content, err := os.ReadFile(filepath.Join(dir, rootfile.ReadmeFileName))
	if err != nil {
		return err
	}
	found := secret.InFile(secret.NewMatcher(values), rootfile.ReadmeFileName, string(content))
	if len(found) == 0 {
		return nil
	}
	for i, c := range result.Gate {
		if c.Name == gate.CheckSecrets {
			result.Gate[i].Passed = false
			result.Gate[i].Details = append(result.Gate[i].Details, found...)
		}
	}
	return WriteReadme(dir, result)
}
