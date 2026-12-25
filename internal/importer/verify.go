// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	goversion "github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/envmerge"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// verifiedRoot is one root's gate results, as --format json prints them.
type verifiedRoot struct {
	Path string `json:"path"`
	// Environment is, for a root environments share, the environment it
	// was planned as.
	Environment string         `json:"environment,omitempty"`
	Checks      []report.Check `json:"checks"`
	// Changes are what its plan had besides importing the resources, when
	// the plan check failed on them: the address of each resource, what the
	// plan does to it and, for an update, the arguments it changes.
	Changes []report.VerifyChange `json:"changes,omitempty"`
	// Findings are what its scanners found, each about the resource it
	// imports at the address the finding names, as report.md lists them.
	Findings []report.Finding `json:"findings,omitempty"`
	// Error is why the root couldn't be checked, if it couldn't: its
	// checks are then empty.
	Error string `json:"error,omitempty"`
}

// name is the root's path, with the environment it was planned as in
// brackets for a root environments share.
func (r verifiedRoot) name() string {
	if r.Environment != "" {
		return r.Path + " (" + r.Environment + ")"
	}
	return r.Path
}

// verifyNothing reports an output directory with no roots. Nothing to check is
// not a root that couldn't be checked: a scheduled run reaches it before the
// first import is merged. No file, no lock.
func verifyNothing(w io.Writer, out, format string) error {
	if err := writeVerified(w, nil, format); err != nil {
		return err
	}
	if format == FormatText {
		_, err := fmt.Fprintf(w, "no generated roots in %s: nothing to check\n", out)
		return err
	}
	logging.Warnf("no generated roots in %s: nothing to check", out)
	return nil
}

// verifyEnv is the environment Terraform runs in on roots that may come from
// someone else, as it does for drift (see untrustedTerraform), and the
// release of what it holds.
func verifyEnv(options VerifyOptions) (map[string]string, func(), error) {
	if !options.UntrustedRoots {
		return nil, func() {}, nil
	}
	private, err := tfrun.MkdirTempHeld(tfrun.DriftPattern)
	if err != nil {
		return nil, nil, err
	}
	env, err := untrustedTerraform(private, options.ProviderSources)
	if err != nil {
		tfrun.RemoveHeld(private)
		return nil, nil, err
	}
	return env, func() { tfrun.RemoveHeld(private) }, nil
}

// verifyChecker holds what checking each root of a Verify run shares.
type verifyChecker struct {
	options  VerifyOptions
	run      string
	binary   tfrun.Binary
	execPath string
	cacheDir string
	env      map[string]string
	schemas  *tfrun.SchemaCache
	scanners []gate.Scanner
}

// checkVerifyOptions refuses options Verify can't run with, and returns the
// scanner policy directories options names. An unset Parallel becomes one.
func checkVerifyOptions(options *VerifyOptions) ([]string, error) {
	if err := checkEngine(options.Engine); err != nil {
		return nil, err
	}
	if options.Format != FormatText && options.Format != FormatJSON {
		return nil, fmt.Errorf("--format must be %s or %s, not %q", FormatText, FormatJSON, options.Format)
	}
	if options.EngineTimeout < 0 {
		return nil, errors.New("--engine-timeout can't be negative")
	}
	if options.EngineParallelism < 0 {
		return nil, errors.New("--engine-parallelism can't be negative")
	}
	// Left unset, as by a caller from before the flag, one at a time.
	if options.Parallel == 0 {
		options.Parallel = 1
	}
	if options.Parallel < 1 {
		return nil, errors.New("--parallel must be at least 1")
	}
	policies, err := resolvePolicies(options.Policies)
	if err != nil {
		return nil, err
	}
	for _, p := range options.Roots {
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("--root %q: %w", p, err)
		}
	}
	return policies, nil
}

func Verify(ctx context.Context, options VerifyOptions, w io.Writer) error {
	out, format := options.Out, options.Format
	policies, err := checkVerifyOptions(&options)
	if err != nil {
		return err
	}
	roots, err := selectVerifyRoots(out, out, options.Roots)
	if err != nil {
		return err
	}
	if len(roots) == 0 && options.RootsDigest == "" {
		return verifyNothing(w, out, format)
	}
	// Its inits and plans write into the roots, as an import does.
	lock, err := lockOutput(out, options.ForceUnlock)
	if err != nil {
		return err
	}
	if lock != nil {
		defer func() { _ = lock.Unlock() }()
	}
	// run is the directory the roots are checked in: with a roots digest,
	// a copy of them as the user confirmed them, as for drift; verify.json
	// is written into out all the same.
	run := out
	if options.RootsDigest != "" {
		confirmed, err := copyConfirmedRoots(out, options.RootsDigest, confirmedCopy{readmes: true})
		if err != nil {
			return err
		}
		defer confirmed.remove()
		run = confirmed.copy
		if roots, err = selectVerifyRoots(run, out, options.Roots); err != nil {
			return err
		}
		// Confirmed roots that are gone are refused, never "nothing to check".
		if len(roots) == 0 {
			return &ExitError{Code: report.ExitCouldNotRun, Err: fmt.Errorf("no generated roots in %s, where roots were confirmed: nothing was checked", out)}
		}
	}
	binary := engineBinary(options.Engine)
	cacheDir, err := arkwardenImportCacheDir()
	if err != nil {
		return err
	}
	execPath, err := binary.Find(ctx, options.TerraformPath, filepath.Join(cacheDir, binary.Name))
	if err != nil {
		return err
	}
	env, release, err := verifyEnv(options)
	if err != nil {
		return err
	}
	defer release()
	// The roots' checks share the providers' schemas they read.
	//nolint:contextcheck // a scanner's version is read once for the process, so no caller's context bounds it
	c := &verifyChecker{options: options, run: run, binary: binary, execPath: execPath, cacheDir: cacheDir, env: env, schemas: &tfrun.SchemaCache{}, scanners: gate.DefaultScanners(policies)}
	results := verifyTargets(ctx, options.Parallel, verifyTargetsOf(run, roots, options.Environments), c.check)
	if err := writeVerified(w, results, format); err != nil {
		return err
	}
	return finishVerify(out, results)
}

// check runs the gate on the root t names, with the result for that root.
func (c *verifyChecker) check(ctx context.Context, t verifyTarget) verifiedRoot {
	options := c.options
	root := verifiedRoot{Path: t.path, Environment: t.env}
	if t.err != nil {
		root.Error = t.err.Error()
		return root
	}
	var opts engine.Options
	provider := rootProvider(c.run, t.dir, options)
	var identity rootIdentity
	if provider != nil {
		cat, err := providerCatalogue(provider, options.Catalogue)
		if err != nil {
			root.Error = err.Error()
			return root
		}
		opts = catalogueVerifyOptions(cat, lockedProviderVersion(t.dir, c.binary.Registry, provider))
	}
	identity, err := useRootIdentity(ctx, options.Identities, options.ProviderSettings, provider, t.dir, t.env)
	if err != nil {
		root.Error = err.Error()
		return root
	}
	opts.Scanners, opts.CommandTimeout = c.scanners, options.EngineTimeout
	// Each check runs in a private copy of the root (see engine.Verify).
	newTF := func(d string) (tfrun.Terraform, error) {
		tf, err := tfrun.New(d, c.execPath, filepath.Join(c.cacheDir, "plugins"), identity.over(c.env), c.schemas, tfrun.Parallelism(options.EngineParallelism))
		if err != nil {
			return nil, err
		}
		if options.UntrustedRoots {
			// A root from someone else could name a variable after any
			// TF_VAR_ secret of this process and send its value out:
			// such roots get none, only the values of their own var
			// files.
			return tf, nil
		}
		// Plans read the TF_VAR_ values the help promises.
		return tfrun.WithEnvVars(tf, d), nil
	}
	checks, managed, err := verifyRoot(ctx, newTF, t, opts)
	if err != nil {
		root.Error = identity.about(err.Error())
		return root
	}
	root.Findings = report.GateFindings(root.Path, root.Environment, managed, checks)
	for _, ck := range checks {
		// A plan that failed under an environment's identity says so.
		if !ck.Passed && !ck.Skipped && identity.from != "" {
			ck.Details = append([]string{"read with " + identity.from}, ck.Details...)
		}
		root.Checks = append(root.Checks, report.Check{Name: ck.Name, Passed: ck.Passed, Skipped: ck.Skipped, Reason: ck.Reason, Details: ck.Details})
		for _, ch := range ck.Changes {
			root.Changes = append(root.Changes, report.VerifyChange{Address: ch.Address, Actions: ch.Actions, Attributes: ch.Attributes})
		}
	}
	return root
}

// finishVerify writes verify.json and returns the error verify exits with.
// A verify.json that can't be written, such as in an output directory that is
// mounted read-only, is a warning: the checks have run, and their results
// decide the exit code, not whether a file for arkwarden-import export could be
// written.
func finishVerify(out string, results []verifiedRoot) error {
	if err := writeVerifiedFile(out, results); err != nil {
		logging.Warnf("%s isn't written (%v); arkwarden-import export can't describe this run", filepath.Join(report.Dir, report.VerifyJSONFile), err)
	}
	return verifyExit(results)
}

// verifyRoot runs the gate on the root t names, and returns its checks
// with the resources it imports. A root environments share is planned as
// t's environment, with its var files.
func verifyRoot(ctx context.Context, newTF func(string) (tfrun.Terraform, error), t verifyTarget, opts engine.Options) (gate.Gate, []engine.Managed, error) {
	if t.env == "" {
		checks, err := engine.Verify(ctx, newTF, t.dir, opts)
		if err != nil {
			return nil, nil, err
		}
		managed, err := engine.ImportedAddresses(t.dir)
		return checks, managed, err
	}
	checks, err := envmerge.VerifyMerged(ctx, newTF, t.dir, t.env, envmerge.MergeOptions{Gate: engine.FullGate(opts), StateOnly: opts.StateOnly, CommandTimeout: opts.CommandTimeout})
	if err != nil {
		return nil, nil, err
	}
	ids, err := hclfile.MergedImportIDs(t.dir, t.env)
	if err != nil {
		return nil, nil, err
	}
	return checks, engine.MergedManaged(ids), nil
}

// selectVerifyRoots returns the generated roots under dir, a copy of the
// output directory out or out itself, which patterns match: none matches
// every root.
func selectVerifyRoots(dir, out string, patterns []string) ([]string, error) {
	all, err := generatedRoots(dir)
	if err != nil {
		return nil, err
	}
	// No roots at all is for the caller to report: nothing to check.
	if len(all) == 0 {
		return nil, nil
	}
	var roots []string
	for _, root := range all {
		if matchesRoot(patterns, relativePath(dir, root)) {
			roots = append(roots, root)
		}
	}
	if len(roots) == 0 {
		return nil, fmt.Errorf("no root in %s matches --root %s", out, strings.Join(patterns, ", "))
	}
	return roots, nil
}

// verifyTarget is a root verify checks, as the environment env for a root
// environments share; err, if set, is why it can't be checked.
type verifyTarget struct {
	// dir is the root's directory, and path its path in the output
	// directory, as the results name it.
	dir, path, env string
	err            error
}

// verifyTargetsOf returns what verify checks of roots, the roots in out:
// each root, or, for a root environments share, each of its environments
// that environments names (every one when it names none). An environment
// of environments that none of the roots environments share has is a
// target that can't be checked, as drift refuses it: checking nothing is
// not a pass. Without such roots, environments has nothing to apply to.
func verifyTargetsOf(out string, roots, environments []string) []verifyTarget {
	var targets []verifyTarget
	found := map[string]bool{}
	for _, dir := range roots {
		path := relativePath(out, dir)
		envs, err := hclfile.MergedEnvironments(dir)
		if err != nil || len(envs) == 0 {
			targets = append(targets, verifyTarget{dir: dir, path: path, err: err})
			continue
		}
		for _, env := range envs {
			found[env] = true
			if len(environments) == 0 || slices.Contains(environments, env) {
				targets = append(targets, verifyTarget{dir: dir, path: path, env: env})
			}
		}
	}
	for _, env := range environments {
		if len(found) > 0 && !found[env] {
			targets = append(targets, verifyTarget{path: "--environment " + env, err: errors.New("no root the environments share has it under vars/")})
		}
	}
	return targets
}

// verifyTargets checks each of targets with check, up to parallel at a
// time, as drift checks its roots (see checkDriftRoots), and returns their
// results in the targets' order. A root that can't be checked has why in
// its result, so the others go on; one that panics has the panic, and
// stops the others. A target that wasn't started has the context's error
// when the context ended, or else names the root that stopped the others.
func verifyTargets(ctx context.Context, parallel int, targets []verifyTarget, check func(context.Context, verifyTarget) verifiedRoot) []verifiedRoot {
	parallel = max(parallel, 1)
	results := make([]verifiedRoot, len(targets))
	names := make([]string, len(targets))
	for i, t := range targets {
		results[i] = verifiedRoot{Path: t.path, Environment: t.env}
		names[i] = results[i].name()
	}
	name := func(i int) string { return names[i] }
	started := make([]bool, len(targets))
	var mu sync.Mutex
	var panicked string
	err := eachCall(ctx, make(chan struct{}, parallel), len(targets), 0, parallel, name, func(ctx context.Context, i int) error {
		started[i] = true
		err := importSafely(names[i], func() error {
			results[i] = check(ctx, targets[i])
			return nil
		})
		if err != nil {
			results[i].Error = err.Error()
			mu.Lock()
			if panicked == "" {
				panicked = names[i]
			}
			mu.Unlock()
		}
		return err
	})
	if err == nil {
		return results
	}
	reason := "not started, as " + panicked + " panicked"
	if ctx.Err() != nil {
		reason = ctx.Err().Error()
	}
	for i := range targets {
		if !started[i] {
			results[i].Error = reason
		}
	}
	return results
}

// verifyExit returns the error verify exits with: report.ExitCouldNotRun
// when a root couldn't be checked, else report.ExitIncomplete when a
// check failed, naming each root and why.
func verifyExit(results []verifiedRoot) error {
	var couldNot, failed []string
	for _, r := range results {
		if r.Error != "" {
			couldNot = append(couldNot, r.name()+": "+r.Error)
			continue
		}
		for _, c := range r.Checks {
			if !c.Passed {
				failed = append(failed, fmt.Sprintf("%s: %s failed: %s", r.name(), c.Name, strings.Join(c.Details, "; ")))
			}
		}
	}
	if len(couldNot) > 0 {
		return &ExitError{Code: report.ExitCouldNotRun, Err: fmt.Errorf("%d roots couldn't be checked:\n%s", len(couldNot), strings.Join(append(couldNot, failed...), "\n"))}
	}
	if len(failed) > 0 {
		return &ExitError{Code: report.ExitIncomplete, Err: errors.New(strings.Join(failed, "\n"))}
	}
	return nil
}

// writeVerifiedFile writes the results into verify.json in the report
// directory of out, as --format json prints them, so that arkwarden-import
// export can describe the run (see report.VerifyJSONFile). It is written
// whatever the format and the results are, so that a run that failed its
// checks leaves its file too.
func writeVerifiedFile(out string, results []verifiedRoot) error {
	content, err := marshalVerified(results)
	if err != nil {
		return err
	}
	dir := filepath.Join(out, report.Dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteFile(filepath.Join(dir, report.VerifyJSONFile), append(content, '\n'), 0o644)
}

// marshalVerified is the JSON of verify.json and of --format json: the
// roots' results, with each root's checks written as [] and never null, also
// for a root that couldn't be checked, and a run with no root as [] (see
// schemas/verify-v1.schema.json). Credentials are redacted as in the report:
// Terraform's errors can quote a value.
func marshalVerified(results []verifiedRoot) ([]byte, error) {
	results = append([]verifiedRoot{}, results...)
	for i := range results {
		if results[i].Checks == nil {
			results[i].Checks = []report.Check{}
		}
	}
	content, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		return nil, err
	}
	redacted, _ := secretdetect.RedactJSON(string(content))
	return []byte(redacted), nil
}

func writeVerified(w io.Writer, results []verifiedRoot, format string) error {
	if format == FormatJSON {
		content, err := marshalVerified(results)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "%s\n", content)
		return err
	}
	var findings []report.Finding
	for _, r := range results {
		findings = append(findings, r.Findings...)
		status := "passed"
		var failedNames, skippedNames []string
		for _, c := range r.Checks {
			switch {
			case !c.Passed:
				failedNames = append(failedNames, c.Name)
			case c.Skipped:
				skippedNames = append(skippedNames, c.Name)
			}
		}
		if len(failedNames) > 0 {
			status = "failed " + strings.Join(failedNames, ", ")
		}
		if len(skippedNames) > 0 {
			status += "; skipped " + strings.Join(skippedNames, ", ")
		}
		if r.Error != "" {
			status = "couldn't be checked: " + r.Error
		}
		if _, err := fmt.Fprintf(w, "%s: %s\n", r.name(), status); err != nil {
			return err
		}
	}
	if len(findings) == 0 {
		return nil
	}
	_, err := fmt.Fprintf(w, "\nFindings by resource:\n%s", report.ListFindings(findings))
	return err
}

// generatedRoots returns the directories under out that an import
// generated, sorted: those with a providers.tf, outside .terraform and
// the copies verify checks roots in (see gate.IsVerifyCopy), the
// generated modules, the bootstrap root and the checkpoints, where an
// incremental import stages what it adds (see stagingDir).
func generatedRoots(out string) ([]string, error) {
	var roots []string
	err := filepath.WalkDir(out, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		topLevel := path != out && filepath.Dir(path) == filepath.Clean(out)
		if d.IsDir() && (d.Name() == ".terraform" || gate.IsVerifyCopy(d.Name()) || (topLevel && (d.Name() == hclfile.ModulesDirName || d.Name() == config.BootstrapDir || d.Name() == CheckpointDir))) {
			return filepath.SkipDir
		}
		// Every root configures its provider; modules don't.
		if !d.IsDir() && d.Name() == rootfile.ProvidersFileName {
			roots = append(roots, filepath.Dir(path))
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no output directory %s", out)
	}
	sort.Strings(roots)
	return roots, err
}

// VerifyOptions say what Verify checks and how.
type VerifyOptions struct {
	Out               string        // the output directory of the import
	Engine            string        // EngineTerraform or EngineTofu
	TerraformPath     string        // the binary, or "" to find or install one
	EngineTimeout     time.Duration // how long each engine command may run; 0 means no limit
	EngineParallelism int           // -parallelism of each plan and apply; 0 means Terraform's default
	Format            string        // FormatText or FormatJSON
	Catalogue         string        // directory of catalogue files the import used, if any
	Policies          []string      // directories of OPA policies conftest checks the roots against, if any
	ForceUnlock       bool          // verify even when another run holds the output directory's lock
	Parallel          int           // how many roots to check at once; at least 1
	// Roots are patterns of the roots' paths in Out, as path.Match takes
	// them, such as aws/*/eu-west-2: a root is checked if one matches its
	// path or a directory it is in. None checks every root.
	Roots []string
	// UntrustedRoots says the roots may come from someone else, as the MCP
	// server's runs take them: Terraform installs providers from their
	// registries alone, never from a filesystem mirror, and only those of
	// ProviderSources, and a plan reads no TF_VAR_ environment variable
	// (see untrustedTerraform).
	UntrustedRoots bool
	// ProviderSources are, with UntrustedRoots, the source addresses of the
	// providers Terraform may install, such as hashicorp/aws. Without any,
	// none installs.
	ProviderSources []string
	// RootsDigest, if set, is the driftpolicy.ReadRoots digest of Out the
	// roots must still have once the output directory is locked: the MCP
	// server's, for the roots the user confirmed. The roots are then
	// checked in a copy of what the digest covers, never in Out, whose
	// files could change while they are (see copyConfirmedRoots).
	RootsDigest string
	// Identities are the configuration file's environments: a root whose
	// account, subscription or project one gives an identity is planned
	// with it (see useRootIdentity). ProviderSettings are the file's
	// settings of each provider's command, such as aws's external-id.
	Identities       config.Environments
	ProviderSettings map[string]map[string]any
	// Provider returns a new provider of the given name, or nil when it
	// isn't compiled in: each root's catalogue comes from its provider.
	Provider func(name string) harvest.Provider
	// Environments are, for the roots environments share, the environments
	// to plan each as; none plans every environment it has.
	Environments []string
	// Names are the providers Provider knows, by which a root's provider
	// blocks find the provider it belongs to (see rootProvider).
	Names []string
}

// rootProvider returns the provider a root belongs to, or nil: the one
// whose Terraform provider the root's providers.tf configures, of those
// options.Names names, else the first directory of the root's path that
// names a provider, as {provider} does in the default layout and in that
// of roots per environment (envs/<env>/{provider}/...).
func rootProvider(out, dir string, options VerifyOptions) harvest.Provider {
	if options.Provider == nil {
		return nil
	}
	if configured := configuredProviders(dir); len(configured) > 0 {
		for _, name := range options.Names {
			p := options.Provider(name)
			if p != nil && slices.Contains(configured, catalogueName(p.Name())) {
				return p
			}
		}
	}
	for _, segment := range strings.Split(relativePath(out, dir), "/") {
		if p := options.Provider(segment); p != nil {
			return p
		}
	}
	return nil
}

// configuredProviders returns the catalogues (see catalogueName) of the
// Terraform providers the provider blocks of dir's providers.tf configure,
// such as google for google-beta; none if it doesn't parse.
func configuredProviders(dir string) []string {
	path := filepath.Join(dir, rootfile.ProvidersFileName)
	content, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	f, diags := hclsyntax.ParseConfig(content, path, hcl.InitialPos)
	if diags.HasErrors() {
		return nil
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	var names []string
	for _, b := range body.Blocks {
		if b.Type == "provider" && len(b.Labels) == 1 {
			names = append(names, catalogueName(b.Labels[0]))
		}
	}
	return names
}

// lockedProviderVersion returns the version of provider that the lock file
// of dir selected, through registry, or nil if it records none: the
// catalogue entries that depend on the provider's version then don't
// apply.
func lockedProviderVersion(dir, registry string, provider harvest.Provider) *goversion.Version {
	lock, err := os.ReadFile(filepath.Join(dir, tfrun.LockFileName))
	if err != nil {
		return nil
	}
	v, err := goversion.NewVersion(versions.LockedVersion(lock, qualifiedSource(registry, engineProvider(provider).Source)))
	if err != nil {
		return nil
	}
	return v
}
