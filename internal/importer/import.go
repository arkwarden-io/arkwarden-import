// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/discovery"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/managed"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// Defaults of the flags every provider command shares.
const (
	// DefaultListTimeout is how long one service may list in one scope.
	DefaultListTimeout = 30 * time.Minute
	// DefaultListParallel is how many services of one scope list at once.
	DefaultListParallel = 4
	// DefaultEngineTimeout is how long one Terraform or OpenTofu command may
	// run, such as one plan of a root.
	DefaultEngineTimeout = time.Hour
)

// Options is what one Import call imports, and how. The provider commands
// fill it in from their flags; most fields are named after the flag that
// sets them. An Import call reads them as given: what it works out from
// them, such as the catalogue, the services "*" stands for, or the
// layout with its account and region in, is its own (see callContext).
type Options struct {
	// What to list.

	// Services are the services to import; "*" stands for all of them
	// (see ResolveServices).
	Services []string
	// Skip are services to leave out of Services.
	Skip []string
	// QueryTypes are the resource types the query service lists through
	// Terraform's list resources (see harvest.QueryService).
	QueryTypes []string
	// optionalQueryTypes are those of QueryTypes that @catalogued named
	// (see expandQueryTypes).
	optionalQueryTypes map[string]bool
	// IDFilters, TagFilters and WhereFilters keep only the resources these
	// filters match: --id, --tag and --where, as harvest.ParseIDFilter,
	// ParseTagFilter and ParseWhereFilter read them.
	IDFilters    []string
	TagFilters   []string
	WhereFilters []string
	// Verbose logs more of what the listers do.
	Verbose bool
	// ListTimeout bounds how long one service lists; 0 means no limit.
	ListTimeout time.Duration
	// ListParallel is how many services list at once, where the provider
	// allows it.
	ListParallel int
	// RateLimit is the most requests a second to each cloud API.
	RateLimit float64

	// Where the output goes.

	// Layout lays out the generated roots (see Path).
	Layout string
	// Out is the output directory.
	Out string
	// Format is FormatText, or FormatJSON to also print the report on
	// stdout.
	Format string
	// Stdout is where FormatJSON prints the report: the command's output,
	// os.Stdout if nil.
	Stdout io.Writer
	// EnvTags are the tag keys whose value names a resource's environment.
	EnvTags []string
	// DefaultEnv is the environment of what no environment tag places,
	// instead of sharedEnv; "" for sharedEnv.
	DefaultEnv string
	// MergeEnvironments merges the roots of a stack's environments, which
	// the configuration file's environments name, into one root they share
	// (see mergePhase.run).
	MergeEnvironments bool
	// MergeEnvironmentsChosen says MergeEnvironments was set, by
	// --merge-environments or a configuration file, rather than left at its
	// default: set to true, it needs environments to merge (see
	// config.CheckMergeEnvironments).
	MergeEnvironmentsChosen bool
	// ReportTags are the tag keys the report counts resources by.
	ReportTags []string
	// OwnerKeys are the tag keys, tried in order, that say who owns a
	// resource, for the report and the selection's owner rules; none:
	// report.DefaultOwnerKeys.
	OwnerKeys []string
	// Modules says which modules hold clusters of resources (see
	// ModulesRegistry and the other Modules values).
	Modules string
	// Fold is whether the roots fold resources that differ only in literal
	// values into one with a for_each (see FoldNone and FoldForEach).
	Fold string
	// ImportsInModules has the generated local modules hold their resources'
	// import blocks, in an imports.tf of their own, instead of the root's
	// imports.tf importing into module.<call>.<address>. Experimental: it
	// needs Terraform 1.16.1 or later, and with OpenTofu or an older
	// Terraform the roots keep their import blocks, with a warning.
	ImportsInModules bool
	// PolicyStyle is how the roots write policies the provider can write as
	// blocks (see PolicyStyleJSONEncode and PolicyStyleDocument).
	PolicyStyle string
	// ModulesChosen says Modules was set, by --modules or a configuration
	// file, rather than left at its default.
	ModulesChosen bool
	// Match is the directory of an existing Terraform repository, which
	// the roots match where it settles how its team writes Terraform: the
	// versions it requires, how it spreads resources over files, what it
	// labels the only resource of a type, and the versions of the modules
	// it calls (see package match). Only discover ignores it.
	Match string
	// Catalogue is a directory of catalogue files that extend the
	// built-in catalogue.
	Catalogue string
	// Policies are directories of OPA policies, written in Rego, that
	// conftest checks the generated roots against in the verification
	// gate, absolute paths (see resolvePolicies).
	Policies []string
	// PolicyFailOn is --policy-fail-on: with --selection and --policy, the
	// level of the policies' findings on the selected entries (report.PolicyFailOnFailure
	// or report.PolicyFailOnWarning) at which the import stops before it
	// reads anything from the cloud, or before it generates anything for what
	// only the listing shows, with exit code 6 (see importGated);
	// empty or report.PolicyFailOnNever lists the findings and goes on.
	PolicyFailOn string
	// PolicyFailOnUnjudged is --policy-fail-on-unjudged: it stops the import
	// as PolicyFailOn does when a selected entry's tags weren't read.
	PolicyFailOnUnjudged bool
	// PolicyExclude is --policy-exclude, discover's: failure leaves out of
	// the selection file it writes the entries that break a deny rule.
	PolicyExclude string
	// PolicyPreview is --policy-preview: the import generates its roots in a
	// scratch directory under Out instead of in Out, and writes what the
	// policies say about them onto the entries of the selection file (see
	// preview.go).
	PolicyPreview bool
	// previewOf is, during a preview, the output directory the user named;
	// Out is the scratch directory under it then.
	previewOf string
	// Engine is EngineTerraform or EngineTofu; empty means Terraform.
	Engine string
	// TerraformPath is the engine's binary; empty finds or installs it.
	TerraformPath string
	// EngineTimeout bounds each command of the engine, such as one plan of
	// a root; 0 means no limit.
	EngineTimeout time.Duration
	// EngineParallelism is the -parallelism of each plan and apply of the
	// engine, how many resources Terraform handles at once; 0 leaves its
	// default of 10.
	EngineParallelism int
	// SplitThreshold is how many resources a root of the default layout
	// may have: one with more goes by service instead, in a root for each
	// under its directory (see DefaultSplitThreshold); 0 never splits. A
	// Layout of the command's own is never split.
	SplitThreshold int

	// Which resources to import, and how to treat earlier runs.

	// Selection is the selection file discover writes and import follows.
	Selection string
	// Ignore is the ignore list (--ignore): resources discover and import
	// leave out, whatever the selection says.
	Ignore string
	// PrintAccounts prints the cloud accounts the command would read, and
	// lists nothing (--print-accounts).
	PrintAccounts bool
	// Mode is what the run lists and imports: what Selection includes,
	// what the default selection includes without a file (--all), or, for
	// discover, a listing into the selection file instead of an import.
	Mode Mode
	// ManagedState is state whose resources are left out, as already
	// managed by Terraform.
	ManagedState []string
	// ManagedStores open the object stores ManagedState is read from: the
	// provider commands set those of the clouds compiled in. A store left
	// nil reads no state of its kind, and says so.
	ManagedStores managed.Stores
	// IncludeOwned imports the resources whose tags or labels say another
	// Terraform state or tool manages them, which are left out otherwise
	// (see engine.OwnerTags.OwnedBy).
	IncludeOwned bool
	// WithDependencies adds to what the selection keeps the resources it
	// leaves out that those it keeps refer to, as far as the listing says
	// (see selection.Dependencies), so that they are imported rather than
	// read through data sources or variables.
	WithDependencies bool
	// App, for discover, scopes the selection file to an application: each
	// is a seed, a resource's import ID or ARN or tag:<key>[=<value>], and
	// the file includes the seeds and what they refer to, directly or
	// through each other, as far as the listing says, and leaves out the
	// rest (see selection.AppScope).
	App []string
	// AppDependents, with App, includes what refers to the seeds too.
	AppDependents bool
	// Report, for discover, prints the estate ranking of the selection file it
	// wrote after it (--report): as Markdown, or under the "estate" key of the
	// JSON summary with Format json. It needs EstateReport, which the command
	// sets, as this package can't make the view itself.
	Report bool
	// EstateReport makes the view Report prints, of the selection file at
	// selection and the inventories saved in out: it reads files and makes no
	// call to the cloud.
	EstateReport func(selection, out string) (EstateView, error)
	// AllowPartial accepts output some services or resources are missing
	// from.
	AllowPartial bool
	// Resume skips the roots a previous, identical run generated, and
	// generates again those a previous run didn't finish.
	Resume bool
	// Roots is what the run does with the roots earlier runs generated:
	// generate them again (--regenerate), or add to them (--incremental).
	Roots RootsMode
	// RemoveGone, with RootsIncremental, makes an incremental import act on
	// what it finds no longer in the cloud (see listedHere.notInCloud),
	// under the same conditions it reports it: it writes a removed block,
	// with destroy = false, for each such resource into the root's
	// moves.tf, and deletes the resource's block and import block from
	// the root, so that a plan makes state forget the resource without
	// destroying anything (--remove-gone).
	RemoveGone bool
	// UntrustedRoots says the roots Terraform runs on, such as those an
	// incremental import adds to, may come from someone else, as the MCP
	// server's runs take them: Terraform keeps its working files for each
	// root in a directory of the run's own, rather than in the root's
	// .terraform, and installs only the providers at ProviderSources, from
	// their registries alone (see untrustedTerraform).
	UntrustedRoots bool
	// ProviderSources are, with UntrustedRoots, the source addresses of
	// the providers Terraform may install: the compiled providers'.
	ProviderSources []string
	// ReuseInventory imports from what discover listed, instead of listing
	// again.
	ReuseInventory bool
	// CheckPublicAccess works out which resources are open to everyone on
	// the internet, where the provider can (see
	// harvest.ProviderWithPublicAccess), and keeps the answers in the output
	// directory, for an export (--check-public-access).
	CheckPublicAccess bool
	// ForceUnlock writes to Out even when another run holds its lock, or
	// the lock can't be taken (see lockOutput).
	ForceUnlock bool

	// Where the provider lists: read by the provider commands.

	// Regions are the AWS or Google Cloud regions to import.
	Regions []string
	// ProviderScope is what the provider command's own flags say of where
	// to list and what to import, such as AWS's --profile, --accounts and
	// --cfn-stack, or Azure's --resource-group. The command builds it and
	// reads it, with its provider, through each call's settings; the importer
	// asks of it only the capabilities harvest declares for a scope (see
	// harvest.StackScoped), and does without those it lacks.
	ProviderScope any
	// Parallel is how many accounts, subscriptions or projects import at
	// once (see Run.importEach), and how many Import calls of the command, in
	// every account and region, list or generate at once in all (see
	// Run.importScope).
	Parallel int
}

// stackScoped reports whether the import takes only the resources of
// stacks the user names (see harvest.StackScoped).
func (o Options) stackScoped() bool {
	s, ok := o.ProviderScope.(harvest.StackScoped)
	return ok && s.StackScoped()
}

// managedStateSource returns source, a --managed-state source, with the
// settings the provider's scope reads managed state with, if it has any
// (see harvest.ManagedStateScope).
func (o Options) managedStateSource(source string) string {
	if s, ok := o.ProviderScope.(harvest.ManagedStateScope); ok {
		return s.ManagedStateSource(source)
	}
	return source
}

// listsInPart says why the provider's scope may leave out of the listing
// what the cloud still has, "" when it lists in full (see
// harvest.PartialListingScope).
func (o Options) listsInPart() string {
	if s, ok := o.ProviderScope.(harvest.PartialListingScope); ok {
		return s.ListsInPart()
	}
	return ""
}

// scopeGroup names the group of its account, subscription or project the
// import takes, "" for all of it (see harvest.GroupScope).
func (o Options) scopeGroup() string {
	if s, ok := o.ProviderScope.(harvest.GroupScope); ok {
		return s.ScopeGroup()
	}
	return ""
}

// checkEngine rejects an --engine other than EngineTerraform or
// EngineTofu; "" stands for EngineTerraform. import, drift and verify all
// check it here, so that each says the same.
func checkEngine(name string) error {
	switch name {
	case "", EngineTerraform, EngineTofu:
		return nil
	}
	return fmt.Errorf("unknown --engine %q: use %s or %s", name, EngineTerraform, EngineTofu)
}

// checkOptions rejects what a provider command was told that no Import
// call could do, before any account, region or project is planned: no
// --services where no --cfn-stack says which to list, an unknown
// --engine, --format or --modules, a filter that doesn't parse, an import
// that says neither --selection nor --all, --services or --skip naming
// services provider has no service of, what checkQuery rejects of the
// query service, a --layout checkLayout rejects,
// --default-env without environments to split roots into, a
// negative --rate-limit, --list-timeout, --list-parallel, --parallel or
// --engine-timeout, a --catalogue directory that doesn't load, and the
// selection file and managed state sources it can tell are wrong (see
// checkSources).
// Checked once, they fail the command the same way however many scopes
// it covers, instead of failing each scope and reading as a partial
// import.
func checkOptions(provider harvest.Provider, options Options) error {
	// Checked first, once the configuration file has had its chance to set
	// --services. A command scoped to CloudFormation stacks needs none: the
	// types of the stacks' resources say which services to list.
	if len(options.Services) == 0 && !options.stackScoped() {
		return errNoServices
	}
	if options.Out == "" {
		return errNoOut
	}
	if err := checkEngine(options.Engine); err != nil {
		return err
	}
	if err := checkImportOptions(options); err != nil {
		return err
	}
	if err := checkModes(options); err != nil {
		return err
	}
	// An overlay can add services, such as an AWS cloud_control entry of
	// a new service, so the provider knows of them before the names are
	// checked.
	if options.Catalogue != "" {
		cat, err := providerCatalogue(provider, options.Catalogue)
		if err != nil {
			return fmt.Errorf("--catalogue: %w", err)
		}
		if p, ok := provider.(harvest.ProviderWithCatalogue); ok {
			p.SetCatalogue(cat)
		}
	}
	known := provider.ServiceNames()
	for _, f := range []struct {
		flag  string
		names []string
	}{{"--services", options.Services}, {"--skip", options.Skip}} {
		flag, names := f.flag, f.names
		var unknown []string
		for _, name := range names {
			if !slices.Contains(known, name) && name != "*" {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			var hints []string
			for _, name := range unknown {
				if near := nearest(name, known); len(near) > 0 {
					hints = append(hints, fmt.Sprintf("%s: did you mean %s?", name, strings.Join(near, ", ")))
				}
			}
			hint := ""
			if len(hints) > 0 {
				hint = "; " + strings.Join(hints, "; ")
			}
			return fmt.Errorf("%s: %s has no service %s (arkwarden-import services %s lists them)%s", flag, provider.Name(), strings.Join(unknown, ", "), provider.Name(), hint)
		}
	}
	if !options.stackScoped() && len(resolveServices(provider, options, true)) == 0 {
		return errNoServicesLeft
	}
	if err := checkFilterTypes(provider, options); err != nil {
		return err
	}
	if err := checkQuery(provider, options); err != nil {
		return err
	}
	if err := checkLayout(options.Layout, options.EnvTags); err != nil {
		return err
	}
	if options.DefaultEnv != "" && len(options.EnvTags) == 0 && !strings.Contains(options.Layout, "{env}") {
		return errDefaultEnvWithoutSplit
	}
	for _, f := range []struct {
		flag     string
		negative bool
	}{
		{"--rate-limit", options.RateLimit < 0},
		{"--list-timeout", options.ListTimeout < 0},
		{"--list-parallel", options.ListParallel < 0},
		{"--parallel", options.Parallel < 0},
		{"--engine-timeout", options.EngineTimeout < 0},
		{"--engine-parallelism", options.EngineParallelism < 0},
		{"--split-threshold", options.SplitThreshold < 0},
	} {
		if f.negative {
			return fmt.Errorf("%s can't be negative", f.flag)
		}
	}
	return checkSources(options)
}

// errNoServices is the error for a provider command that says no
// services to list.
var errNoServices = errors.New("--services is required (flag or config file)")

// errNoServicesLeft is the error for --skip that leaves --services nothing
// to list.
var errNoServicesLeft = errors.New("--skip leaves no service to list: --services names only services that --skip names")

// errNoOut is the error for an empty --out, as an unset variable gives.
var errNoOut = errors.New("--out is empty: name the directory to write the roots and the report to")

// errDefaultEnvWithoutSplit is the error for --default-env where no
// environment tag splits the roots.
var errDefaultEnvWithoutSplit = errors.New("--default-env names the environment of what no environment tag places: use it with --env-tags, or {env} in --layout")

// layoutPlaceholders are the placeholders a --layout may use.
var layoutPlaceholders = []string{"{out}", "{provider}", "{account}", "{region}", "{service}", "{env}"}

// placeholder matches a placeholder of a --layout.
var placeholder = regexp.MustCompile(`\{[^{}]*\}`)

// checkLayout rejects a --layout ("" is the default) that would put roots
// outside --out, or that has a placeholder nothing fills in, and
// --env-tags with a layout of its own that has no {env} to split
// environments into.
func checkLayout(layout string, envTags []string) error {
	if layout == "" {
		return nil
	}
	for _, p := range placeholder.FindAllString(layout, -1) {
		if !slices.Contains(layoutPlaceholders, p) {
			return fmt.Errorf("--layout %q: unknown placeholder %s: use %s", layout, p, strings.Join(layoutPlaceholders, ", "))
		}
	}
	rest, ok := strings.CutPrefix(layout, "{out}")
	if !ok || (rest != "" && rest[0] != '/' && rest[0] != '\\') {
		return fmt.Errorf("--layout %q must start with {out}/, so that the roots go under --out", layout)
	}
	segments := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	if slices.Contains(segments, "..") {
		return fmt.Errorf("--layout %q leads out of --out through a .. segment", layout)
	}
	if len(envTags) > 0 && layout != DefaultLayout && !strings.Contains(layout, "{env}") {
		return fmt.Errorf("--env-tags splits roots by environment, but --layout %q has no {env}: add it where the environment goes", layout)
	}
	return nil
}

// checkSources rejects the sources the import reads that can be checked
// before anything is listed: a --managed-state source that doesn't parse
// or, for a local path, doesn't exist. The state itself is read once the
// resources are listed. The --selection file is checked as the run loads
// it, once (see Run.Import).
func checkSources(options Options) error {
	// The configured backend's state is resolved with the configuration
	// file (see excludeManaged).
	sources := make([]string, 0, len(options.ManagedState))
	for _, s := range options.ManagedState {
		if s != backendState {
			sources = append(sources, s)
		}
	}
	if err := managed.CheckSources(sources); err != nil {
		return fmt.Errorf("--managed-state: %w", err)
	}
	return nil
}

// ExitError is report.ExitError, kept here for the callers that know it
// from the importer.
type ExitError = report.ExitError

// ExitCode is report.ExitCode.
func ExitCode(err error) int { return report.ExitCode(err) }

// checkFailures returns the error for an import in which failures, of
// services or resources, happened: nil if none did, else an error that
// wraps each of them and exits with report.ExitPartial when allowPartial
// accepts incomplete output, report.ExitIncomplete when it doesn't.
func checkFailures(failures []error, allowPartial bool) error {
	if len(failures) == 0 {
		return nil
	}
	err := fmt.Errorf("%d services or resources could not be imported:\n%w", len(failures), errors.Join(failures...))
	if allowPartial {
		return &ExitError{Code: report.ExitPartial, Err: fmt.Errorf("output is incomplete (--allow-partial is set): %w", err)}
	}
	return &ExitError{Code: report.ExitIncomplete, Err: fmt.Errorf("%w\n%s", err, incompleteHint(failures))}
}

// initFailedEverywhere turns err, the error for an import with failures,
// into one that couldn't run (report.ExitCouldNotRun, whatever
// --allow-partial accepts) when `terraform init` failed in every root the
// import tried: nothing was imported, so there is no partial output to
// accept. It says what to check, the engine itself or the registry it
// reaches, since no root was written that shows which.
func initFailedEverywhere(err error, dirs []report.Directory) error {
	if err == nil || len(dirs) == 0 {
		return err
	}
	for _, d := range dirs {
		if !strings.Contains(d.Error, "terraform init:") {
			return err
		}
	}
	return &ExitError{Code: report.ExitCouldNotRun, Err: fmt.Errorf("%w\nterraform init failed in every root, so nothing was imported: check that the engine runs (--terraform-path names another binary) and that it reaches the registry (see Terraform can't be found or downloaded in docs/troubleshooting.md)", err)}
}

// incompleteHint says how to go on from an import whose output is
// incomplete. A root left as it was says itself what generates it (such
// as --regenerate or --incremental), so --allow-partial, which only
// accepts the output as it is, is suggested for the other failures alone.
func incompleteHint(failures []error) string {
	refused := 0
	for _, f := range failures {
		var r rootRefusal
		if errors.As(f, &r) {
			refused++
		}
	}
	switch refused {
	case 0:
		return "output is incomplete; rerun with --allow-partial to accept partial output"
	case len(failures):
		return "output is incomplete: roots were left as they were; pass what each one above names to generate it"
	default:
		return "output is incomplete: pass what each root left as it was names to generate it; rerun with --allow-partial to accept the other failures"
	}
}

// ResolveServices returns the services options.Services names, made
// concrete: "*" becomes every service of provider (see Services), followed
// by the services named beside it that it leaves out, such as opt-in ones,
// and the services in Skip are taken out, keeping the order of the rest.
func ResolveServices(provider harvest.Provider, options Options) []string {
	return resolveServices(provider, options, false)
}

// resolveServices is ResolveServices, which says nothing if quiet is set,
// for the check of options before the run says it.
func resolveServices(provider harvest.Provider, options Options, quiet bool) []string {
	services := options.Services
	if slices.Contains(options.Skip, "*") {
		return nil
	}
	if slices.Contains(services, "*") {
		all := Services(provider)
		if !quiet {
			logging.Infof("%s: --services=* stands for all %d services", provider.Name(), len(all))
		}
		for _, service := range services {
			if service != "*" && !slices.Contains(all, service) {
				all = append(all, service)
			}
		}
		services = all
	}
	kept := make([]string, 0, len(services))
	for _, service := range services {
		if slices.Contains(options.Skip, service) {
			if !quiet {
				logging.Infof("%s: leaving out %s, which --skip names", provider.Name(), service)
			}
			continue
		}
		kept = append(kept, service)
	}
	return kept
}

// listServices lists the resources of every service of the call c with
// provider, which has been initialised and given the catalogue (see
// Run.prepareCall), parallel services at once, and returns them by
// service. A service that fails to list is left out of them and returned
// among the failures; one that lists in part (see harvest.Partial), or
// takes longer than --list-timeout, keeps what it listed, and is among the
// failures too.
// The error is for what stops the whole listing: a filter that doesn't
// parse, or an interrupt.
//
// The services that list from what the others listed (see
// harvest.Profile.DependentServices), and the query service, list once
// the others are done, given what they listed.
func listServices(ctx context.Context, provider harvest.Provider, c *callContext, parallel int) (map[string][]harvest.Resource, []error, error) {
	options := c.options
	filters, err := options.filters()
	if err != nil {
		return nil, nil, err
	}
	if options.Verbose {
		// A configuration file can set it, after the flags were read.
		logging.SetVerbose(true)
	}
	settings := harvest.Settings{Verbose: options.Verbose, Filters: filters, Unwanted: c.unwanted}
	discoverers := make([]discovery.Discoverer, 0, len(c.services))
	var dependent []discovery.Discoverer
	var waiting harvest.ProviderWithListedByOthers
	var queries []*queryDiscoverer
	for _, service := range c.services {
		d := discovery.Service(service, provider, settings)
		if service == harvest.QueryService && c.query != nil {
			// It lists once the others are done, with the provider
			// release the modules of what they listed pin (see
			// Run.callRoot).
			q := &queryDiscoverer{Discoverer: d, query: func(listed []harvest.Resource) harvest.Query { return c.query(provider, listed) }}
			dependent = append(dependent, q)
			queries = append(queries, q)
			continue
		}
		if slices.Contains(provider.Profile().DependentServices, service) {
			dependent = append(dependent, d)
			if p, ok := provider.(harvest.ProviderWithListedByOthers); ok {
				waiting = p
			}
			continue
		}
		discoverers = append(discoverers, d)
	}

	listOptions := discovery.Options{Timeout: options.ListTimeout, Parallel: parallel}
	results, err := discovery.List(ctx, discoverers, listOptions)
	if err != nil {
		return nil, nil, fmt.Errorf("listing: %w", err)
	}
	if len(dependent) > 0 {
		var listed []harvest.Resource
		for _, result := range results {
			listed = append(listed, result.Resources...)
		}
		if waiting != nil {
			waiting.SetListedByOthers(listed)
		}
		for _, q := range queries {
			q.listedByOthers = listed
		}
		more, err := discovery.List(ctx, dependent, listOptions)
		if err != nil {
			return nil, nil, fmt.Errorf("listing: %w", err)
		}
		results = append(results, more...)
	}

	var failures []error
	byService := make(map[string][]harvest.Resource, len(results))
	for _, result := range results {
		cause := result.Err
		if cause != nil && errors.Is(cause, discovery.ErrDeadline) {
			// Name the flag that sets the deadline, so the fix is plain.
			cause = harvest.Partial(fmt.Errorf("listing took longer than --list-timeout %s, so it stopped: what it listed by then is imported, but more may be missing", options.ListTimeout))
		}
		if cause != nil {
			failures = append(failures, fmt.Errorf("service %s: %w", result.Name, cause))
		}
		if cause != nil && !harvest.IsPartial(cause) {
			continue
		}
		logging.Infof("%s: %d resources listed", result.Name, len(result.Resources))
		byService[result.Name] = append([]harvest.Resource{}, result.Resources...)
	}
	return byService, failures, nil
}

// Services returns the names of provider's services, sorted, without its
// opt-in services (see harvest.Profile.OptInServices): those are imported
// only when named, never as part of "*".
func Services(provider harvest.Provider) []string {
	optIn := provider.Profile().OptInServices
	names := provider.ServiceNames()
	services := make([]string, 0, len(names))
	for _, name := range names {
		if !slices.Contains(optIn, name) {
			services = append(services, name)
		}
	}
	return services
}

// filters returns the filters of --id, --tag and --where, in that order,
// or the error of the first that doesn't parse.
func (o Options) filters() ([]harvest.Filter, error) {
	var filters []harvest.Filter
	for _, flag := range []struct {
		values []string
		parse  func(string) (harvest.Filter, error)
	}{
		{o.IDFilters, harvest.ParseIDFilter},
		{o.TagFilters, harvest.ParseTagFilter},
		{o.WhereFilters, harvest.ParseWhereFilter},
	} {
		for _, raw := range flag.values {
			f, err := flag.parse(raw)
			if err != nil {
				return nil, err
			}
			filters = append(filters, f)
		}
	}
	return filters, nil
}

// filterArgs returns the filters as the command line gives them, such as
// --id=vpc=vpc-1: what an inventory records it was listed with.
func (o Options) filterArgs() []string {
	var args []string
	for _, flag := range []struct {
		name   string
		values []string
	}{{"id", o.IDFilters}, {"tag", o.TagFilters}, {"where", o.WhereFilters}} {
		for _, v := range flag.values {
			args = append(args, "--"+flag.name+"="+v)
		}
	}
	return args
}
