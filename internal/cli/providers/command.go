// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package providers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/managed"
	"github.com/arkwarden-io/arkwarden-import/internal/ratelimit"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/sentence"
)

// DocsURL is the address of the documentation site, which flag help points
// to: a page's address is DocsURL followed by its name and a slash, such as
// DocsURL + "usage/#filtering".
const DocsURL = "https://arkwarden-io.github.io/arkwarden-import/"

// A provider command is described by a definition, which command turns
// into the cobra command import and discover add. When the command runs,
// it hands the importer its options with the definition's checker and
// planner (see importer.Run.Import): the checker checks the provider's
// own flags without reaching the cloud, which with the options' own
// checks is all --check runs; the planner reads the flags into a plan:
// the scopes to import (accounts, subscriptions or projects) and, for
// each, the Import calls that cover it.

// definition describes one provider's command.
type definition struct {
	// name is the command's name, under which the provider registers.
	name string
	// newProvider returns a new provider. Every Import
	// call gets one of its own.
	newProvider func() harvest.Provider
	// short and long are the command's help.
	short, long string
	// sampleServices and sampleIDs are examples of --services and --id
	// values, for the help of the flags every provider has.
	sampleServices, sampleIDs string
	// parallelScopes says what --parallel counts, such as "accounts of
	// --accounts or --organization".
	parallelScopes string
	// flags adds the provider's own flags to the command's persistent
	// flags, each bound to a field of options or to a value of the
	// provider's own, and returns the checker and the planner that read
	// them.
	flags func(flags *pflag.FlagSet, options *importer.Options) (checker, planner)
	// stores sets the store of the backend the provider's cloud keeps
	// state in, such as S3 for AWS, in the stores --managed-state reads
	// with (see managedStores). The store links the cloud's SDK, as the
	// provider does, so only a build with the provider has it.
	stores func(stores *managed.Stores)
	// stateLookup looks for the state of the provider's backend (see
	// harvest.Profile.Backend), where that backend creates a missing one
	// (see drift.Options.StateLookups).
	stateLookup drift.StateLookup
	// identitySettings returns settings, the Init settings of a call that
	// covers scope, with the identity the configuration file's
	// environment says scope is read with (see harvest.Scope.Identity) in
	// place of the command's own: its profile, role, tenant or service
	// account (see identifying).
	identitySettings func(settings harvest.ProviderSettings, scope string, id config.Identity) harvest.ProviderSettings
	// settings are what arkwarden-import writes the provider blocks of the
	// provider's roots with, by source address: its own and those of the
	// providers its curated modules use (see Settings).
	settings map[string]harvest.BlockSettings
}

// checker rejects what the options and the provider's own flags say that
// no plan could do, without reaching the cloud.
type checker func(options importer.Options) error

// planner expands the options and the provider's own flags, which the
// checker has checked, into the scopes to import, and returns the plan,
// before anything is imported.
type planner func(ctx context.Context, options importer.Options) (plan, error)

// plan is what one run of a provider command imports.
type plan struct {
	// kind names one of scopes in logs and failures: "account",
	// "subscription" or "project".
	kind string
	// scopes are the accounts, subscriptions or projects to import, each
	// apart (see importer.Plan). Without any, calls covers the one scope
	// the credentials reach, and is passed "" for it.
	scopes []string
	// calls returns the Import calls that cover one scope, in order, from
	// the command's checked options.
	calls func(options importer.Options, scope string) []call
	// newProvider, if set, returns the provider of each Import call in
	// place of the definition's, such as an AWS provider scoped to
	// CloudFormation stacks.
	newProvider func() harvest.Provider
	// identify, if set, returns settings, the Init settings of a call that
	// covers scope, with the identity the environments of the
	// configuration file read scope with.
	identify func(settings harvest.ProviderSettings, scope string) harvest.ProviderSettings
}

// call is one Import call (see importer.Call).
type call struct {
	options importer.Options
	// settings are what the provider's Init reads. They also name the
	// call's inventory (see --reuse-inventory), so a call must have the
	// same settings under discover and import.
	settings harvest.ProviderSettings
	// where says what the call covers, such as "region eu-west-1", for the
	// log; empty logs nothing.
	where string
	// first makes the call go before the calls of its scope that run at
	// once (see importer.Call).
	first bool
}

// importerPlan returns p as the importer takes it (see importer.Plan),
// with options, the command's checked options: each call gets a new
// provider from p.newProvider, or else from newProvider.
func (p plan) importerPlan(options importer.Options, newProvider func() harvest.Provider) importer.Plan {
	if p.newProvider != nil {
		newProvider = p.newProvider
	}
	return importer.Plan{Kind: p.kind, Scopes: p.scopes, Calls: func(scope string) []importer.Call {
		planned := p.calls(options, scope)
		calls := make([]importer.Call, len(planned))
		for i, c := range planned {
			if p.identify != nil {
				c.settings = p.identify(c.settings, scope)
			}
			calls[i] = importer.Call{Provider: newProvider(), Options: c.options, Settings: c.settings, Where: c.where, First: c.first}
		}
		return calls
	}}
}

// identifying returns f, which sets the identity of one provider's
// settings, as a definition's identitySettings: for settings of another
// type it changes nothing.
func identifying[S harvest.ProviderSettings](f func(settings S, scope string, id config.Identity) S) func(harvest.ProviderSettings, string, config.Identity) harvest.ProviderSettings {
	return func(settings harvest.ProviderSettings, scope string, id config.Identity) harvest.ProviderSettings {
		typed, ok := settings.(S)
		if !ok {
			return settings
		}
		return f(typed, scope, id)
	}
}

// define registers the provider d describes.
func define(d definition) {
	register(d.name, d.command, d.newProvider)
	for source, s := range d.settings {
		compiledSettings[source] = s
	}
	if d.stores != nil {
		d.stores(&compiledStores)
	}
	if d.stateLookup != nil {
		compiledStateLookups[d.newProvider().Profile().Backend.Type] = d.stateLookup
	}
}

// RunFunc runs a provider command, called with c and args, into run, which
// the caller finishes (see importer.Run.Do).
type RunFunc func(c *cobra.Command, args []string, run *importer.Run) error

// command returns d's command, whose flags write into its own copy of
// options, and what runs it: import passes zero options, discover options
// with Discover set.
func (d definition) command(options importer.Options) (*cobra.Command, RunFunc) {
	cmd := &cobra.Command{
		Use:   d.name,
		Short: d.short,
		Long:  d.long,
		// Everything it takes is a flag: an argument, such as --check
		// after a --, is a mistake.
		Args: cobra.NoArgs,
	}
	modes := BaseFlags(cmd.PersistentFlags(), &options, d.sampleServices, d.sampleIDs)
	ParallelFlag(cmd, &options, d.parallelScopes)
	checkScopes, planScopes := d.flags(cmd.PersistentFlags(), &options)
	var check bool
	cmd.PersistentFlags().BoolVar(&check, CheckFlag, false, "check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource)")
	runE := func(c *cobra.Command, _ []string, run *importer.Run) error {
		// The command's context reaches every Import call, so that an
		// interrupt stops the import.
		ctx := c.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		// --format=json prints the report where the command prints, as
		// an MCP server or a test running it in process captures it.
		if err := modes.Apply(&options); err != nil {
			return err
		}
		options.Stdout = c.OutOrStdout()
		options.ModulesChosen = c.Flags().Changed("modules")
		options.ManagedStores = managedStores(compiledStores)
		options.MergeEnvironmentsChosen = c.Flags().Changed("merge-environments")
		return run.Import(ctx, importer.Command{
			Options:   options,
			Provider:  d.newProvider(),
			Check:     checkScopes,
			CheckOnly: check,
			Plan: func(ctx context.Context, options importer.Options) (importer.Plan, error) {
				p, err := planScopes(ctx, options)
				if err != nil {
					return importer.Plan{}, err
				}
				if d.identitySettings != nil {
					scopeIdentity := run.ScopeIdentity(d.newProvider().Profile())
					p.identify = func(settings harvest.ProviderSettings, scope string) harvest.ProviderSettings {
						if id := scopeIdentity(scope); len(id) > 0 {
							return d.identitySettings(settings, scope, id)
						}
						return settings
					}
				}
				return p.importerPlan(options, d.newProvider), nil
			},
		})
	}
	return cmd, runE
}

// CheckFlag is the flag of a provider command that checks its flags and
// exits without listing anything.
const CheckFlag = "check"

// BaseFlags adds the flags every provider command has to flags, bound to
// options. Their names are also the keys of a configuration file's
// settings. sampleRes and sampleIDs are examples of --services and --id
// values for the help. --all, --regenerate and --incremental set the
// returned ModeFlags instead, which Apply turns into options' Mode and
// Roots once the flags and the configuration file have been read.
func BaseFlags(flags *pflag.FlagSet, options *importer.Options, sampleRes, sampleIDs string) *ModeFlags {
	// What to list.
	flags.StringSliceVarP(&options.Services, "services", "s", nil, "services to import, such as "+sampleRes+`, or "*" for all (arkwarden-import services <provider> lists them)`)
	flags.StringSliceVar(&options.Skip, "skip", nil, "services to leave out of --services, such as "+sampleRes)
	flags.StringSliceVar(&options.QueryTypes, "query-types", nil, "resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see "+DocsURL+"usage/#listing-through-terraform)")
	flags.StringArrayVar(&options.IDFilters, "id", nil, "keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as "+sampleIDs+"; repeat for other types (see "+DocsURL+"usage/#filtering)")
	flags.StringArrayVar(&options.TagFilters, "tag", nil, "keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see "+DocsURL+"usage/#filtering)")
	flags.StringArrayVar(&options.WhereFilters, "where", nil, "keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see "+DocsURL+"usage/#filtering)")
	flags.BoolVarP(&options.Verbose, "verbose", "v", false, "log more, such as the requests to the cloud's APIs")
	flags.DurationVar(&options.ListTimeout, "list-timeout", importer.DefaultListTimeout, "longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit)")
	flags.IntVar(&options.ListParallel, "list-parallel", importer.DefaultListParallel, "how many services of an account and region, a subscription or a project to list at once")
	flags.Float64Var(&options.RateLimit, "rate-limit", ratelimit.DefaultRate, "most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit)")

	// Where the output goes, and how it is generated.
	flags.StringVar(&options.Layout, "layout", importer.DefaultLayout, "directories of the generated roots, one root each, from {out}, {provider} ("+sentence.List(Names(), "or")+"), {account}, {region}, {service} and {env} (see --env-tags)")
	flags.IntVar(&options.SplitThreshold, "split-threshold", importer.DefaultSplitThreshold, "with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see "+DocsURL+"output/#layout)")
	flags.StringVarP(&options.Out, "out", "o", report.DefaultOut, "directory to write the generated roots and the report to")
	flags.StringSliceVar(&options.EnvTags, "env-tags", nil, "tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env)")
	flags.StringVar(&options.DefaultEnv, "default-env", "", "environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/")
	flags.BoolVar(&options.MergeEnvironments, "merge-environments", true, "with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see "+DocsURL+"configuration/#environments)")
	flags.StringSliceVar(&options.ReportTags, "report-tags", nil, "tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary)")
	flags.StringSliceVar(&options.OwnerKeys, "owner-keys", nil, "tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase)")
	flags.StringVar(&options.Modules, "modules", importer.ModulesRegistry, "registry moves clusters of resources into curated public modules"+moduleFamilies()+", at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root")
	flags.BoolVar(&options.ImportsInModules, "imports-in-modules", false, "experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see "+DocsURL+"modules/#import-blocks-in-modules)")
	flags.StringVar(&options.Fold, "fold", importer.FoldNone, "none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see "+DocsURL+"output/#folding-similar-resources)")
	flags.StringVar(&options.Match, "match", "", "directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see "+DocsURL+"usage/#matching-an-existing-repository)")
	AddEngineFlags(flags, EngineFlags{
		Engine: &options.Engine, TerraformPath: &options.TerraformPath, EngineTimeout: &options.EngineTimeout, EngineParallelism: &options.EngineParallelism,
		Format: &options.Format, Catalogue: &options.Catalogue, ForceUnlock: &options.ForceUnlock, Policies: &options.Policies,
		FormatHelp:    "text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it)",
		CatalogueHelp: ": import IDs, arguments to leave out, default skips, data sources",
		PolicyHelp:    policyHelp(options.Mode),
	})

	// Which resources to import, and how earlier runs count.
	flags.StringVar(&options.Selection, "selection", "", "selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml)")
	flags.StringVar(&options.Ignore, "ignore", "", "ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see "+DocsURL+"usage/#ignoring-resources)")
	flags.BoolVar(&options.PrintAccounts, "print-accounts", false, "print the cloud accounts, subscriptions or projects the command would read, one \"<provider> <account>\" a line, and list nothing")
	flags.BoolVar(&options.UntrustedRoots, "untrusted-roots", false, "run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first")
	modes := &ModeFlags{}
	flags.BoolVar(&modes.all, "all", false, "import everything the default selection includes, without a selection file")
	flags.StringSliceVar(&options.ManagedState, "managed-state", nil, "leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state")
	flags.BoolVar(&options.IncludeOwned, "include-owned", false, "import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default")
	flags.BoolVar(&options.WithDependencies, "with-dependencies", false, "also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see "+DocsURL+"usage/#choosing-what-to-import)")
	if options.Mode != importer.ModeDiscover {
		flags.StringVar(&options.PolicyFailOn, "policy-fail-on", report.PolicyFailOnNever, "with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource has a finding of the --policy rules in package inventory at this level or above: failure (a deny rule), warning (a warn rule too) or never, which lists the findings and goes on; a resource the policies say nothing of, such as one whose tags weren't read, never stops it unless --policy-fail-on-unjudged is set (see "+DocsURL+"usage/#policy-before-import)")
		flags.BoolVar(&options.PolicyPreview, "policy-preview", false, "experimental: with --selection and --policy, generate the configuration in a scratch directory under <out>/.arkwarden-import instead of in --out, run the policies on it, and write what they find onto the entries of the selection file, with stage generated, so that resources can be left out before anything is written to --out; the same command without --policy-preview and with --resume then reuses the generated roots (see "+DocsURL+"usage/#preview-the-generated-configuration)")
		flags.BoolVar(&options.PolicyFailOnUnjudged, "policy-fail-on-unjudged", false, "with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource's tags weren't read, so that rules on tags couldn't judge it (see "+DocsURL+"usage/#policy-before-import)")
	}
	if options.Mode == importer.ModeDiscover {
		flags.StringVar(&options.PolicyExclude, "policy-exclude", "", "with --policy, failure leaves out of the selection file the resources that break a deny rule: include: false, with the rule in the entry's reason, which later runs keep; off by default, as findings are advice (see "+DocsURL+"usage/#policy-before-import)")
		flags.StringArrayVar(&options.App, "app", nil, "scope the selection file to an application: include this seed and everything it refers to, directly or through each other, as far as the listing says, and leave the rest out; a seed is a resource's import ID or ARN, or tag:<key>=<value> (tag:<key> for any value) for every resource with the tag; repeat for more seeds, and list the services the application uses; adds no request to the cloud, and fails if a seed names no listed resource (see "+DocsURL+"usage/#choosing-what-to-import)")
		flags.BoolVar(&options.AppDependents, "app-dependents", false, "with --app, include the resources that refer to the seeds too, and those that refer to them in turn, such as the listeners of a load balancer")
		flags.BoolVar(&options.Report, "report", false, "after the selection file is written, print the estate ranking of what nothing manages, as arkwarden-import estate does (Markdown; with --format json, under the estate key of the summary); reads the selection file and the saved inventories and makes no request to the cloud (see "+DocsURL+"estate/)")
	}
	flags.BoolVar(&options.AllowPartial, "allow-partial", false, "keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1")
	flags.BoolVar(&options.Resume, "resume", false, "skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way")
	flags.BoolVar(&modes.regenerate, "regenerate", false, "generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed")
	flags.BoolVar(&modes.incremental, "incremental", false, "add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have")
	flags.BoolVar(&options.RemoveGone, "remove-gone", false, "with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported")
	flags.BoolVar(&options.CheckPublicAccess, "check-public-access", false, "work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see "+DocsURL+"usage/#public-access)")
	flags.BoolVar(&options.ReuseInventory, "reuse-inventory", false, "import from the resources arkwarden-import discover listed into the same --out, instead of listing them again")
	return modes
}

// ModeFlags hold --all, --regenerate and --incremental, which options
// replace with one value each: Mode and Roots.
type ModeFlags struct {
	all, regenerate, incremental bool
}

// Apply sets the Mode and Roots of options from the flags, and fails, as
// checkModes did, where they don't go together. options.Mode is
// importer.ModeDiscover for discover, and stays so.
func (m *ModeFlags) Apply(options *importer.Options) error {
	switch {
	case m.regenerate && m.incremental:
		return errors.New("use either --regenerate or --incremental")
	case m.regenerate:
		options.Roots = importer.RootsRegenerate
	case m.incremental:
		options.Roots = importer.RootsIncremental
	}
	if options.RemoveGone && !m.incremental {
		return errors.New("--remove-gone is for --incremental")
	}
	if options.UntrustedRoots {
		// Terraform installs the providers compiled in and no others,
		// whatever the roots' files or states name.
		options.ProviderSources = SourceList(Sources())
	}
	switch {
	case options.Mode == importer.ModeDiscover && m.all:
		return errors.New("discover lists everything; --all is for import")
	case m.all:
		options.Mode = importer.ModeAll
	}
	return nil
}

// moduleFamilies names the families of curated public modules of the
// providers compiled in, as their profiles call them, in parentheses:
// (terraform-aws-modules, Azure Verified Modules and
// terraform-google-modules); nothing when none has any.
func moduleFamilies() string {
	var names []string
	for _, p := range Profiles() {
		if p.ModulesName != "" {
			names = append(names, p.ModulesName)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return " (" + sentence.List(names, "and") + ")"
}

// ParallelFlag adds --parallel to cmd, bound to options.Parallel: how many
// of the scopes what describes import at once.
func ParallelFlag(cmd *cobra.Command, options *importer.Options, what string) {
	cmd.PersistentFlags().IntVar(&options.Parallel, "parallel", 1, "how many "+what+" to import at once, in all; each runs its own Terraform, so memory use grows with it")
}

// checkScopesApart fails when several scopes of kind would share roots:
// pattern names no {account} to put each in directories of its own. An
// empty pattern leaves the layout to the provider.
func checkScopesApart(pattern, kind string) error {
	if pattern != "" && !strings.Contains(pattern, "{account}") {
		return fmt.Errorf("--layout %q needs {account} to keep several %ss apart", pattern, kind)
	}
	return nil
}

// checkRegionsApart rejects a --layout pattern without {region} where
// several kinds, such as resource groups, each take the root of a region,
// so that their roots would share a directory.
func checkRegionsApart(pattern, kind string) error {
	if pattern != "" && !strings.Contains(pattern, "{region}") {
		return fmt.Errorf("--layout %q needs {region} to keep several %ss apart", pattern, kind)
	}
	return nil
}

// appendMissing returns scopes followed by those of found it doesn't
// already hold, in found's order. scopes itself is left as it is.
func appendMissing(scopes, found []string) []string {
	merged := slices.Clone(scopes)
	for _, scope := range found {
		if !slices.Contains(merged, scope) {
			merged = append(merged, scope)
		}
	}
	return merged
}

// policyHelp is --policy's help for a command of mode: discover judges the
// selection file's entries with the policies; the others check the
// generated roots with them (it is "" for those, which have the gate's).
func policyHelp(mode importer.Mode) string {
	if mode != importer.ModeDiscover {
		return "directory of your own OPA policies (Rego) that conftest checks with: the generated roots in the verification gate (G5), where findings are listed and never fail the check, as the roots mirror the cloud, which rules in package inventory are not run on; and, with --selection, each entry of the selection file the rules in package inventory judge, before anything is read from the cloud (findings are advice unless --policy-fail-on says otherwise); repeat or comma-separate for several. Needs conftest on PATH (see " + DocsURL + "usage/#policy-before-import and " + DocsURL + "output/#your-own-policies)"
	}
	return "directory of your own OPA policies (Rego, package inventory) that conftest judges each entry of the selection file with, once it is written: the findings go on the entries as a policy list, with a digest of the policies and of conftest and OPA in the file's header, and are advice, never changing include (unless --policy-exclude says so) or the exit code; repeat or comma-separate for several. Needs conftest on PATH (see " + DocsURL + "usage/#policy-before-import)"
}
