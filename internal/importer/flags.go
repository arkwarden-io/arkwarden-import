// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// Import engines selectable with --engine.
const (
	EngineTerraform = "terraform"
	EngineTofu      = "tofu"
)

// Values of --format: text prints a summary, json the import report (see
// package report) on stdout too.
const (
	FormatText = "text"
	FormatJSON = "json"
)

// engineBinary is the binary --engine runs.
func engineBinary(name string) tfrun.Binary {
	if name == EngineTofu {
		return tfrun.TofuBinary
	}
	return tfrun.TerraformBinary
}

// checkImportOptions rejects values of --format, --modules, --fold and --policy-style the import
// would otherwise silently ignore.
func checkImportOptions(options Options) error {
	if options.Format != "" && options.Format != FormatText && options.Format != FormatJSON {
		return fmt.Errorf("--format must be %s or %s, not %q", FormatText, FormatJSON, options.Format)
	}
	switch options.Modules {
	case "", ModulesRegistry, ModulesLatestUntested, ModulesLocal, ModulesNone:
	default:
		return fmt.Errorf("--modules must be %s, %s, %s or %s, not %q", ModulesRegistry, ModulesLatestUntested, ModulesLocal, ModulesNone, options.Modules)
	}
	switch options.Fold {
	case "", FoldNone, FoldForEach:
	default:
		return fmt.Errorf("--fold must be %s or %s, not %q", FoldNone, FoldForEach, options.Fold)
	}
	switch options.PolicyStyle {
	case "", PolicyStyleJSONEncode, PolicyStyleDocument:
	default:
		return fmt.Errorf("--policy-style must be %s or %s, not %q", PolicyStyleJSONEncode, PolicyStyleDocument, options.PolicyStyle)
	}
	if err := checkPolicyFailOn(options); err != nil {
		return err
	}
	if err := checkPolicyExclude(options.PolicyExclude, options.Policies); err != nil {
		return err
	}
	if err := checkPolicyPreview(options); err != nil {
		return err
	}
	return checkFilters(options)
}

// checkFilters rejects an --id, --tag or --where that doesn't parse. --id
// applies to every service; a filter on a tag or another attribute only
// takes effect where the service's lister passes it to the API it lists
// with (such as AWS EC2 instance tags), so it says so.
func checkFilters(options Options) error {
	filters, err := options.filters()
	if err != nil {
		return err
	}
	for _, f := range filters {
		if f.Path != "id" {
			logging.Warnf("a filter on %s only applies to services whose lister supports it (see the provider's page); others list everything", f.Path)
		}
	}
	return nil
}

// resolvePolicies returns the --policy directories as absolute paths, so
// that conftest, which runs in each directory it checks, finds them, and
// fails when one isn't a directory, or when there are some and conftest,
// which checks the roots against them, isn't on PATH: an explicit
// request isn't skipped quietly, as a scanner nobody asked for is.
func resolvePolicies(dirs []string) ([]string, error) {
	return resolvePolicyDirs(dirs, "checking the roots against policies")
}

// resolvePolicyDirs is resolvePolicies for a command that does something
// else with the policies, which the error says (see resolvePolicies).
func resolvePolicyDirs(dirs []string, doing string) ([]string, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	if _, err := exec.LookPath(gate.ConftestBinary); err != nil {
		return nil, fmt.Errorf("--policy: %s needs %s on PATH (see https://www.conftest.dev/install/): %w", doing, gate.ConftestBinary, err)
	}
	resolved := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return nil, fmt.Errorf("--policy: %w", err)
		}
		if info, err := os.Stat(abs); err != nil {
			return nil, fmt.Errorf("--policy: %w", err)
		} else if !info.IsDir() {
			return nil, fmt.Errorf("--policy: %s isn't a directory", dir)
		}
		resolved = append(resolved, abs)
	}
	return resolved, nil
}

// Values of --policy-style: how the roots write the policies of the
// resources, such as an IAM role's trust policy.
const (
	// PolicyStyleJSONEncode keeps policies as the jsonencode({...}) call
	// Terraform writes.
	PolicyStyleJSONEncode = "jsonencode"
	// PolicyStyleDocument writes each policy the provider has a data
	// source for as one, such as AWS's aws_iam_policy_document, the
	// argument reading its json, where the data source writes the same
	// policy; the others stay as they are, and the report says why.
	PolicyStyleDocument = "document"
)

// Values of --fold: whether the roots fold resources that are alike.
const (
	// FoldNone keeps every resource as the block Terraform wrote it.
	FoldNone = "none"
	// FoldForEach writes three or more resources of one type, in one file,
	// whose blocks differ only in literal values, such as queues that have
	// other names, as one resource with a for_each, keyed by their labels,
	// where the plan stays the same; import blocks and moved blocks follow
	// them to their new addresses.
	FoldForEach = "for_each"
)

// checkFilterTypes rejects an --id whose type the provider doesn't list:
// the filter only narrows the type it names, so a misspelt one, or one
// with the provider's prefix (aws_vpc for vpc), would narrow nothing, and the
// import would take every resource. A provider that can't say which types
// its services list (see harvest.Profile.ListedTypes) isn't checked.
func checkFilterTypes(provider harvest.Provider, options Options) error {
	listed := provider.Profile().ListedTypes
	if len(listed) == 0 || len(options.IDFilters) == 0 {
		return nil
	}
	filters, err := options.filters()
	if err != nil {
		return err
	}
	prefixes := []string{provider.Name() + "_", catalogueName(provider.Name()) + "_"}
	known := map[string]bool{}
	for typ := range listed {
		known[trimProviderPrefix(typ, prefixes)] = true
	}
	for _, typ := range options.QueryTypes {
		known[trimProviderPrefix(typ, prefixes)] = true
	}
	var errs []error
	for _, f := range filters {
		if f.Path != "id" || f.Service == "" || known[f.Service] {
			continue
		}
		if bare := trimProviderPrefix(f.Service, prefixes); bare != f.Service && known[bare] {
			errs = append(errs, fmt.Errorf("--id %s=...: name the type without the provider's prefix, as in %s=<id>", f.Service, bare))
			continue
		}
		candidates := slices.Sorted(maps.Keys(known))
		errs = append(errs, fmt.Errorf("--id %s=...: %s lists no resource type %s%s", f.Service, provider.Name(), f.Service, didYouMean(trimProviderPrefix(f.Service, prefixes), candidates)))
	}
	return errors.Join(errs...)
}

// trimProviderPrefix returns typ without the first of prefixes it has.
func trimProviderPrefix(typ string, prefixes []string) string {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(typ, p); ok {
			return rest
		}
	}
	return typ
}
