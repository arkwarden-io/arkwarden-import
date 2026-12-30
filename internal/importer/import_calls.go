// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/match"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/runstate"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// Command is what one provider command imports: its options, as its
// flags and the configuration file set them, and how they expand into the
// scopes to import and the Import calls that cover each (see Run.Import).
type Command struct {
	Options Options
	// Provider is a provider of the command's cloud, which the options are
	// checked against (see checkOptions).
	Provider harvest.Provider
	// Check rejects what the provider's own flags say that no plan could
	// do, without reaching the cloud; nil checks nothing more.
	Check func(options Options) error
	// CheckOnly stops once the options are checked, as --check does.
	CheckOnly bool
	// Plan expands the checked options into the scopes to import, before
	// anything is imported. Its context carries the run's limiter (see
	// Run.withLimiter).
	Plan func(ctx context.Context, options Options) (Plan, error)
	// steps are those of each Import call, which tests replace; zero lists
	// and generates (see engineSteps).
	steps callSteps
}

// Plan is what a command imports: the scopes, accounts, subscriptions or
// projects, and the Import calls that cover each.
type Plan struct {
	// Kind names one of Scopes in logs and failures: "account",
	// "subscription" or "project".
	Kind string
	// Scopes are the accounts, subscriptions or projects to import, each
	// apart (see Run.importEach). Without any, Calls covers the one scope
	// the credentials reach, and is passed "" for it.
	Scopes []string
	// Calls returns the Import calls that cover one scope, in order.
	Calls func(scope string) []Call
}

// once returns p with each scope's calls worked out once, for a caller that
// reads them before the run does.
func (p Plan) once() Plan {
	calls := map[string][]Call{}
	var mu sync.Mutex
	of := p.Calls
	p.Calls = func(scope string) []Call {
		mu.Lock()
		defer mu.Unlock()
		c, ok := calls[scope]
		if !ok {
			c = of(scope)
			calls[scope] = c
		}
		return c
	}
	return p
}

// Call is one of the Import calls that cover a scope (see
// Run.importScope): the provider, options and settings of one, with what the
// log says about it.
type Call struct {
	Provider harvest.Provider
	Options  Options
	// Settings are what the provider is initialised with. They also name
	// the call's inventory (see --reuse-inventory), so a call has the same
	// settings under discover and import.
	Settings harvest.ProviderSettings
	// Where says what the call covers, such as "region eu-west-1", for the
	// log; empty logs nothing.
	Where string
	// First makes the call go before the calls that run at once, one at a
	// time, as AWS's global and us-east-1 calls do. The calls it applies
	// to come first.
	First bool
}

// Import runs cmd into r, the command's run, which the caller finishes
// (see Run.Do): it checks the options, once, whatever the command covers:
// --merge-environments against the configuration file's environments
// (see config.CheckMergeEnvironments), the --policy directories (see
// resolvePolicies) and the rest (see checkOptions), then the provider's
// own flags, and with CheckOnly stops there; else it judges the selection
// file's entries with --policy before anything is read (see
// judgeBeforeImport), plans the scopes,
// imports each (see Run.importScope), and merges the roots of each
// stack's environments (see mergePhase.run). A scope that fails is
// recorded and the others go on (see Run.importEach).
func (r *Run) Import(ctx context.Context, cmd Command) error {
	options := cmd.Options
	if err := config.CheckMergeEnvironments(r.environments, options.MergeEnvironments, options.MergeEnvironmentsChosen); err != nil {
		return err
	}
	if err := resolveImportPolicies(ctx, &options); err != nil {
		return err
	}
	if err := expandQueryTypes(cmd.Provider, &options); err != nil {
		return err
	}
	if err := checkOptions(cmd.Provider, options); err != nil {
		return err
	}
	// From here an import that can't run says so in its report, even if it
	// stops before anything is listed, so that an earlier run's report in
	// the output isn't taken for this one's (see Run.finish). --check and
	// discover write none.
	// A preview reports into its scratch directory, once it has one.
	if !cmd.CheckOnly && !options.discovers() && !options.PrintAccounts && !options.PolicyPreview && !r.used {
		r.options = options
	}
	judgeEntries, err := r.checkInputs(ctx, options)
	if err != nil {
		return err
	}
	if cmd.Check != nil {
		if err := cmd.Check(options); err != nil {
			return err
		}
	}
	if cmd.CheckOnly {
		return r.checkQueryCost(ctx, cmd, options)
	}
	if options.PrintAccounts {
		return r.printAccounts(ctx, cmd)
	}
	// Whatever the run comes to, it says what it checked.
	defer r.logPublicAccess(cmd.Provider, options)
	if options.PolicyPreview {
		if err := r.startPreview(&options); err != nil {
			return err
		}
	}
	// Before the scopes are planned, which resolves credentials, and before
	// anything is listed or read: what the policies say of the selection
	// is all they can say without the cloud.
	if judgeEntries {
		if err := r.judgeBeforeImport(ctx, options, cmd.Provider.Profile().Traits.CaseInsensitiveIDs); err != nil {
			return err
		}
	}
	// The scopes are planned in the run, so that what the providers
	// resolve to plan them, such as the credentials, serves the Import
	// calls too.
	plan, err := cmd.Plan(r.withLimiter(ctx, options.RateLimit), options)
	if err != nil {
		return err
	}
	if options.discovers() && usesQuery(options) {
		// Said before any is made.
		plan = plan.once()
		cost := queryCost(options, plan)
		logQueryCost(cmd.Provider.Name(), cost)
		r.queryCost = &cost
	}
	steps := cmd.steps
	if steps.list == nil {
		steps = engineSteps
		if !options.discovers() {
			if err := r.requireEngine(ctx, options); err != nil {
				return err
			}
		}
	}
	importScope := func(scopeRun *Run, scope string) error {
		return scopeRun.importScope(ctx, options, scope, plan.Calls(scope), steps)
	}
	switch {
	case judgeEntries && options.gated():
		err = r.importGated(ctx, options, plan, steps)
	case plan.Scopes == nil:
		err = importScope(r, "")
	default:
		err = r.importEach(options, plan.Kind, plan.Scopes, importScope)
	}
	if err != nil {
		return err
	}
	// A preview's roots are judged as generated: merging them across
	// environments changes no resource's configuration.
	if options.PolicyPreview {
		return r.judgePreview(ctx, options)
	}
	// Once every scope is imported: the environments of a stack may be in
	// different accounts, subscriptions or projects.
	return r.mergePhase().run(ctx)
}

// printAccounts prints to stdout the cloud accounts, subscriptions or
// projects the command would read, one "<provider> <account>" a line, as
// an ignore list names them, without listing anything or writing a file.
func (r *Run) printAccounts(ctx context.Context, cmd Command) error {
	options := cmd.Options
	plan, err := cmd.Plan(r.withLimiter(ctx, options.RateLimit), options)
	if err != nil {
		return err
	}
	scopes := plan.Scopes
	if scopes == nil {
		scopes = []string{""}
	}
	var lines []string
	for _, scope := range scopes {
		calls := plan.Calls(scope)
		if len(calls) == 0 {
			continue
		}
		// The calls of a scope are of one account.
		c := calls[0]
		callCtx := runstate.NewContext(ctx, r.shared.runState(c.Options.RateLimit))
		provider := c.Provider
		if err := provider.Init(callCtx, c.Settings); err != nil {
			return err
		}
		where, err := discoveryScope(callCtx, provider)
		if err != nil {
			return err
		}
		cloud, account := selection.CloudOfScope(where)
		if account == "" {
			return fmt.Errorf("%s: which account it reads can't be told", provider.Name())
		}
		if line := cloud + " " + account; !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	// The run keeps no other option, so that finish writes no report.
	r.options.Stdout = options.Stdout
	for _, line := range lines {
		if _, err := fmt.Fprintln(r.stdout(), line); err != nil {
			return err
		}
	}
	return nil
}

// requireEngine finds, or installs, the engine the import generates its
// roots with, once, before anything is listed: an import without one
// couldn't run (report.ExitCouldNotRun), where one that finds the engine
// failing in each root left everything out and exits 1, or 3 with
// --allow-partial, which a script reads as "the output has the rest". The
// calls find it again from the cache it leaves.
func (r *Run) requireEngine(ctx context.Context, options Options) error {
	binary := engineBinaryOf(options)
	cacheDir, err := arkwardenImportCacheDir()
	if err != nil {
		return &ExitError{Code: report.ExitCouldNotRun, Err: err}
	}
	if _, err := r.tools.find(ctx, binary, options.TerraformPath, filepath.Join(cacheDir, binary.Name)); err != nil {
		return &ExitError{Code: report.ExitCouldNotRun, Err: fmt.Errorf("%w (--terraform-path names another %s binary)", err, binary.Name)}
	}
	return nil
}

// resolveImportPolicies replaces options.Policies with the policy
// directories the command runs with.
func resolveImportPolicies(ctx context.Context, options *Options) error {
	// Import and verify check the roots against --policy in the gate (see
	// resolvePolicies); discover judges the selection file's entries with it
	// once it is written, and checks now that the policies can run, so that
	// a policy that doesn't compile costs no listing (see verifyPolicies).
	if options.discovers() {
		policies, err := resolveSelectionPolicies(options.Policies)
		if err != nil {
			return err
		}
		if len(policies) > 0 {
			if err := verifyPolicies(ctx, policies); err != nil {
				return err
			}
		}
		options.Policies = policies
		return nil
	}
	policies, err := resolvePolicies(options.Policies)
	if err != nil {
		return err
	}
	options.Policies = policies
	return nil
}

// checkInputs rejects the files and sources the command reads that can't be
// used, before anything is listed. It reports whether the selection file's
// entries are judged before anything is read (see judgeBeforeImport).
func (r *Run) checkInputs(ctx context.Context, options Options) (judgeEntries bool, err error) {
	// With a selection file the same --policy directories also judge its
	// entries before anything is read (see judgeBeforeImport): checked now,
	// so that policies that don't compile cost no listing, and --check
	// finds them.
	if options.judgesSelection() {
		if judgeEntries, err = verifyImportPolicies(ctx, options); err != nil {
			return false, err
		}
	}
	if err := r.loadIgnore(options.Ignore); err != nil {
		return false, err
	}
	// A --selection file that doesn't load is rejected before anything is
	// listed (discover writes it instead). The run keeps what it loaded,
	// so the file is read once.
	if options.Selection != "" && !options.discovers() {
		if _, err := r.selectionFile(options); err != nil {
			return false, fmt.Errorf("--selection: %w", err)
		}
	}
	// A repository to --match that can't be read is rejected before anything
	// is listed. The run keeps what it read, so the repository is read once.
	if options.Match != "" && !options.discovers() {
		m, err := match.Read(options.Match)
		if err != nil {
			return false, fmt.Errorf("--match: %w", err)
		}
		r.shared.match = m
	}
	// Discover merges into the file it finds, which fails after the
	// listing if it doesn't load: say so now.
	if options.discovers() {
		path := options.Selection
		if path == "" {
			path = DefaultSelectionFile
		}
		if _, err := selection.Load(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("the selection file discover updates: %w", err)
		}
	}
	// So is a --managed-state=backend the configuration has no backend for.
	if slices.Contains(options.ManagedState, backendState) {
		if _, err := backendStateSource(r.backend, os.Getenv); err != nil {
			return false, err
		}
	}
	return judgeEntries, nil
}

// logWhere logs what the call covers, if Where says.
func (c Call) logWhere() {
	c.logStep("importing resources")
}

// logStep logs that the call got to step, such as "listed resources", in
// what it covers, if Where says: with calls running at once, the log
// tells when each starts and finishes listing and generating.
func (c Call) logStep(step string) {
	if c.Where != "" {
		logging.Infof("%s: %s in %s", c.Provider.Name(), step, c.Where)
	}
}

// callSteps are the two steps of an Import call, which tests replace:
// listing it into a run, and generating its roots with those of the
// scope's other calls.
type callSteps struct {
	list     func(ctx context.Context, run *Run, c Call) (*listedCall, error)
	generate func(ctx context.Context, c *listedCall, roots map[string][]rootfile.Import) error
}

// engineSteps list a call (see listCall) and generate its roots with the
// engine (see listedCall.generate).
var engineSteps = callSteps{
	list: func(ctx context.Context, run *Run, c Call) (*listedCall, error) {
		return listCall(ctx, run, c.Provider, c.Options, c.Settings)
	},
	generate: func(ctx context.Context, c *listedCall, roots map[string][]rootfile.Import) error {
		return c.generate(ctx, roots)
	},
}

// importScope makes calls, the Import calls that cover one scope, an
// account, subscription or project, which scope names (empty without
// one), into r, the scope's run, with steps and the command's options: it
// lists every call first, then generates each call's roots, so that each
// root refers to the roots of every other call of the scope (see
// scopeRoots), as a regional root of an AWS account to its global root's
// IAM roles, and the global root to a regional bucket. Another scope's roots are never referred to: its
// resources are read with other credentials.
//
// Both steps go call by call: the first call, and the First calls after
// it, one at a time, as the first installs Terraform and the provider into
// the caches every root shares and its lock file pins the provider for the
// others; then the rest, options.Parallel at a time, over every scope of
// the command (see shared.callSlots). Each call records into a run of its
// own (see Run.child), merged into r in the order of calls, so the report
// doesn't depend on which finished first; with several, each logs when it
// starts and finishes listing, and generating its roots. The first call
// that fails stops the others, and its error is the scope's; nothing is
// generated after a call fails to list.
func (r *Run) importScope(ctx context.Context, options Options, scope string, calls []Call, steps callSteps) error {
	listed, err := r.listScope(ctx, options, scope, calls, steps)
	if err != nil || listed == nil {
		return err
	}
	return listed.generate(ctx)
}

// listedScope is a scope whose calls are all listed and none generated
// yet (see Run.listScope). What its calls did is in their runs until
// generate, or merge for a scope that isn't generated, puts it into the
// scope's run.
type listedScope struct {
	// merge merges the calls' runs into the scope's.
	merge func()
	// calls are the listed calls, nil for one that listed nothing to
	// generate.
	calls []*listedCall
	// generate generates the calls' roots, and then merges.
	generate func(context.Context) error
}

// listScope is the first step of importScope: it lists every call into a
// run of its own. It returns nil, with no error, where there is nothing to
// generate, as for discover; then, and on an error, what the calls did is
// in r already.
func (r *Run) listScope(ctx context.Context, options Options, scope string, calls []Call, steps callSteps) (result *listedScope, err error) {
	if len(calls) == 0 {
		return nil, nil
	}
	// A command's calls share its run. Before the calls record anything: a
	// run that can't take the lock writes nothing into the output (see
	// Run.finish).
	if err := r.lockOut(options); err != nil {
		return nil, err
	}
	if err := r.resetPublicAccess(options); err != nil {
		return nil, err
	}
	if !r.used {
		// Should the calls fail before any records, the run still writes
		// its report (see Run.finish).
		r.options = options
	}
	if !options.discovers() {
		// Loaded before the calls share it.
		if _, err := r.selectionFile(options); err != nil {
			return nil, err
		}
	}
	// What the scope reads of the output is what earlier imports left.
	r.openOutput(options.Out)
	runs := make([]*Run, len(calls))
	for i := range runs {
		runs[i] = r.child()
	}
	// Whatever happens, what each call did goes into the report, in the
	// order of calls.
	merge := func() {
		for _, child := range runs {
			r.merge(child)
		}
	}
	defer func() {
		if result == nil {
			merge()
		}
	}()
	lead := 1
	for lead < len(calls) && calls[lead].First {
		lead++
	}
	slots := r.shared.callSlots(options.Parallel)
	name := callNames(scope, calls)
	// One call alone has no others to tell its steps from.
	several := len(calls) > 1
	logStep := func(i int, step string) {
		if several {
			calls[i].logStep(step)
		}
	}

	listed := make([]*listedCall, len(calls))
	err = eachCall(ctx, slots, len(calls), lead, options.Parallel, name, func(ctx context.Context, i int) error {
		calls[i].logWhere()
		var err error
		listed[i], err = steps.list(ctx, runs[i], calls[i])
		if err == nil {
			logStep(i, "listed resources")
		}
		return err
	})
	if err != nil || options.discovers() {
		return nil, err
	}
	generate := func(ctx context.Context) error {
		defer merge()
		// Before any root is generated: what goes from one to another is
		// worked out from where the roots had their resources before.
		if err := planHandovers(r.outputIndex(options.Out), listed); err != nil {
			return err
		}
		if err := markMerging(options, listed); err != nil {
			return err
		}

		byDirs := make([]map[string][]rootfile.Import, len(calls))
		for i, c := range listed {
			if c != nil {
				byDirs[i] = c.byDir
			}
		}
		// The first lock file seeds the calls after it, as one run's calls
		// share it (see generateDir). Only the calls that go one at a time set
		// it, before the others start.
		seed := r.lock
		// Once every root is generated, or the calls stopped: what a root that
		// failed left half handed over.
		defer warnIncomplete(r, listed)
		return eachCall(ctx, slots, len(calls), lead, options.Parallel, name, func(ctx context.Context, i int) error {
			if listed[i] == nil {
				return nil
			}
			if runs[i].lock == nil {
				runs[i].lock = seed
			}
			// A call that found nothing has no roots to log.
			roots := len(listed[i].byDir) > 0
			if roots {
				logStep(i, "generating the roots")
			}
			err := steps.generate(ctx, listed[i], scopeRoots(byDirs, i))
			if i < lead && seed == nil {
				seed = runs[i].lock
			}
			if err == nil && roots {
				logStep(i, "generated the roots")
			}
			return err
		})
	}
	return &listedScope{merge: merge, calls: listed, generate: generate}, nil
}

// callNames names each of a scope's calls in an error. One call alone
// goes by its scope's name, as the scope's failure does.
func callNames(scope string, calls []Call) func(int) string {
	return func(i int) string {
		if len(calls) == 1 && scope != "" {
			return scope
		}
		if calls[i].Where != "" {
			return calls[i].Where
		}
		return "call " + strconv.Itoa(i+1)
	}
}

// eachCall runs do for 0 to n-1: the first lead of them one at a time, in
// order, then the others, up to parallel at once (one below 1), each
// holding one of slots while it runs. The first that fails, or panics,
// cancels the context the others run with, and none start after it; its
// error is returned, with its name when there are several. An interrupt
// of ctx shows in the error of one of several.
func eachCall(ctx context.Context, slots chan struct{}, n, lead, parallel int, name func(int) string, do func(context.Context, int) error) error {
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var first error
	fail := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if first == nil {
			first = err
			cancel()
		}
	}
	failed := func() bool {
		mu.Lock()
		defer mu.Unlock()
		return first != nil
	}
	at := func(i int) {
		select {
		case slots <- struct{}{}:
		case <-callCtx.Done():
			fail(callCtx.Err())
			return
		}
		defer func() { <-slots }()
		err := importSafely(name(i), func() error { return do(callCtx, i) })
		switch {
		case err == nil:
		case n > 1:
			fail(fmt.Errorf("%s: %w", name(i), err))
		default:
			fail(err)
		}
	}

	for i := 0; i < min(lead, n) && !failed(); i++ {
		at(i)
	}
	started := make(chan struct{}, max(parallel, 1))
	var wg sync.WaitGroup
	for i := lead; i < n && !failed(); i++ {
		started <- struct{}{}
		if failed() {
			<-started
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-started }()
			at(i)
		}()
	}
	wg.Wait()

	if err := ctx.Err(); n > 1 && first != nil && err != nil && !errors.Is(first, err) {
		// What failed because of the interrupt still reads as one.
		return fmt.Errorf("%w: %w", err, first)
	}
	return first
}
