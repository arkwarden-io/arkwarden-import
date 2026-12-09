// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hc-install/product"
	"github.com/hashicorp/hc-install/releases"
	"github.com/hashicorp/terraform-exec/tfexec"
	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/filelock"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// DefaultRegistry is the registry provider sources without a host use.
const DefaultRegistry = "registry.terraform.io"

// Files Terraform keeps in a root.
const (
	// LocalStateFileName is the file Terraform's local backend keeps a
	// workspace's state in: the default one's in the root, each other
	// one's under terraform.tfstate.d.
	LocalStateFileName = "terraform.tfstate"
	// WorkspaceStateDir holds the local state of each workspace but the
	// default one, in terraform.tfstate.d/<workspace>/terraform.tfstate.
	WorkspaceStateDir = "terraform.tfstate.d"
	// LockFileName is Terraform's dependency lock file.
	LockFileName = ".terraform.lock.hcl"
)

// WorkspaceStateFile returns where the local backend of the root in dir
// keeps the state of the workspace named workspace:
// terraform.tfstate.d/<workspace>/terraform.tfstate.
func WorkspaceStateFile(dir, workspace string) string {
	return filepath.Join(dir, WorkspaceStateDir, workspace, LocalStateFileName)
}

// VarFileOptions returns names, var files of the root in dir by path in
// it with forward slashes, as -var-file options and as absolute paths.
// Terraform fails the plan on one that isn't there.
func VarFileOptions(dir string, names []string) ([]tfexec.PlanOption, []string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	var vars []tfexec.PlanOption
	var paths []string
	for _, name := range names {
		path := filepath.Join(abs, filepath.FromSlash(name))
		vars = append(vars, tfexec.VarFile(path))
		paths = append(paths, path)
	}
	return vars, paths, nil
}

// Binary describes an engine binary: Terraform or OpenTofu, which run the
// same configuration through the same CLI.
type Binary struct {
	// Name is the executable's name, without .exe.
	Name string
	// Registry is the host provider sources without one resolve to.
	Registry string
	// Minimum is the first release with import blocks and
	// `plan -generate-config-out`.
	Minimum *version.Version
	// Tested is the newest release arkwarden-import is tested with: a binary it
	// downloads, or keeps in its cache, is of that minor release or older,
	// so that a new minor release reaches users only with a release of
	// arkwarden-import. A binary the user installs may be newer. Nil for an
	// engine that isn't downloaded.
	Tested *version.Version
	// install downloads the newest release b allows into a directory and
	// returns the binary's path; nil if the engine isn't downloaded
	// automatically.
	install func(ctx context.Context, b Binary, dir string) (string, error)
}

var (
	// TerraformBinary is HashiCorp Terraform, downloaded if not installed.
	// Tested is the Terraform of the container image (Dockerfile), which a
	// test keeps in step.
	TerraformBinary = Binary{
		Name:     "terraform",
		Registry: DefaultRegistry,
		Minimum:  version.Must(version.NewVersion("1.5.0")),
		Tested:   version.Must(version.NewVersion("1.17.0")),
		install:  installLatestTerraform,
	}
	// TofuBinary is OpenTofu, downloaded if not installed. Tested is the
	// OpenTofu of the container image (Dockerfile), which a test keeps in
	// step.
	TofuBinary = Binary{
		Name:     "tofu",
		Registry: "registry.opentofu.org",
		Minimum:  version.Must(version.NewVersion("1.6.0")),
		Tested:   version.Must(version.NewVersion("1.13.0")),
		install:  installLatestTofu,
	}
)

// findMu serializes Binary.Find (see there).
var findMu sync.Mutex

// versionOf reports the version of the engine binary at execPath.
type versionOf func(ctx context.Context, execPath string) (*version.Version, error)

// Find returns a binary of at least b.Minimum, in this order: explicitPath
// (which must qualify), b.Name on PATH, a binary cached in cacheDir of
// b.Tested's minor release or older, or, for engines downloaded
// automatically, the newest such release downloaded into cacheDir.
// Terraform downloads are verified against HashiCorp's signed checksums,
// and OpenTofu's against the OpenTofu project's.
func (b Binary) Find(ctx context.Context, explicitPath, cacheDir string) (string, error) {
	// One at a time: imports running in parallel would download into the
	// same cache.
	findMu.Lock()
	defer findMu.Unlock()
	return b.find(ctx, explicitPath, cacheDir, BinaryVersion)
}

func (b Binary) find(ctx context.Context, explicitPath, cacheDir string, versionOf versionOf) (string, error) {
	if explicitPath != "" {
		if err := b.checkVersion(ctx, explicitPath, versionOf); err != nil {
			return "", err
		}
		return explicitPath, nil
	}
	cached := filepath.Join(cacheDir, b.fileName())
	candidates := []string{cached}
	if onPath, err := exec.LookPath(b.Name); err == nil {
		candidates = append([]string{onPath}, candidates...)
	}
	var skipped []error
	for _, path := range candidates {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		err := b.checkVersion(ctx, path, versionOf)
		if err == nil && path == cached {
			err = b.checkTested(ctx, path, versionOf)
		}
		if err == nil {
			return path, nil
		}
		// Say why an installed binary isn't used, rather than download
		// another quietly.
		logging.Warnf("%s: not using %s: %v", b.Name, path, err)
		skipped = append(skipped, err)
	}
	if b.install == nil {
		err := fmt.Errorf("%s %s or newer not found on PATH; install it, or pass its path", b.Name, b.Minimum)
		if len(skipped) > 0 {
			err = fmt.Errorf("%w: %w", err, errors.Join(skipped...))
		}
		return "", err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	return b.install(ctx, b, cacheDir)
}

func (b Binary) checkVersion(ctx context.Context, execPath string, versionOf versionOf) error {
	v, err := versionOf(ctx, execPath)
	if err != nil {
		return fmt.Errorf("%s at %s: %w", b.Name, execPath, err)
	}
	if v.LessThan(b.Minimum) {
		return fmt.Errorf("%s at %s is %s; %s or newer is required", b.Name, execPath, v, b.Minimum)
	}
	return nil
}

// checkTested checks that the binary at execPath, one arkwarden-import
// downloaded, is of b.Tested's minor release or older.
func (b Binary) checkTested(ctx context.Context, execPath string, versionOf versionOf) error {
	if b.Tested == nil {
		return nil
	}
	v, err := versionOf(ctx, execPath)
	if err != nil {
		return fmt.Errorf("%s at %s: %w", b.Name, execPath, err)
	}
	policy := holdlist.From(ctx)
	if !b.downloadsUnder(policy).Check(v) {
		if last := b.heldAt(policy); last != nil && b.downloadsUnder(holdlist.Policy{Lifted: true}).Check(v) {
			return fmt.Errorf("%s at %s is %s, newer than %s, the last release before %s", b.Name, execPath, v, last, holdlist.Incident)
		}
		return fmt.Errorf("%s at %s is %s, newer than the %s arkwarden-import is tested with", b.Name, execPath, v, b.Tested)
	}
	return nil
}

// downloads returns the releases arkwarden-import downloads of b: from
// b.Minimum up to b.Tested's minor release.
func (b Binary) downloads() version.Constraints {
	return b.downloadsUnder(holdlist.Default())
}

// downloadsUnder is downloads under policy: Terraform's stop at the last
// release before the breach of HashiCorp's CI while the hold is on (see
// holdlist).
func (b Binary) downloadsUnder(policy holdlist.Policy) version.Constraints {
	s := b.Tested.Segments()
	constraint := fmt.Sprintf(">= %s, < %d.%d.0", b.Minimum, s[0], s[1]+1)
	if last := b.heldAt(policy); last != nil {
		constraint += ", <= " + last.String()
	}
	return version.MustConstraints(version.NewConstraint(constraint))
}

// heldAt returns the newest release of b before the breach while policy
// holds it back, else nil. OpenTofu isn't HashiCorp's.
func (b Binary) heldAt(policy holdlist.Policy) *version.Version {
	if b.Name == "terraform" {
		return policy.TerraformLastGood()
	}
	return nil
}

func (b Binary) fileName() string {
	if runtime.GOOS == "windows" {
		return b.Name + ".exe"
	}
	return b.Name
}

// BinaryVersion returns the version of the Terraform or OpenTofu binary
// at execPath. OpenTofu answers `version -json` like Terraform.
func BinaryVersion(ctx context.Context, execPath string) (*version.Version, error) {
	tf, err := tfexec.NewTerraform(os.TempDir(), execPath)
	if err != nil {
		return nil, err
	}
	v, _, err := tf.Version(ctx, true)
	return v, err
}

func installLatestTerraform(ctx context.Context, b Binary, dir string) (string, error) {
	src := &releases.LatestVersion{Product: product.Terraform, Constraints: b.downloadsUnder(holdlist.From(ctx)), InstallDir: dir}
	if err := src.Validate(); err != nil {
		return "", err
	}
	path, err := src.Install(ctx)
	if err != nil {
		return "", fmt.Errorf("install terraform: %w", err)
	}
	return path, nil
}

// initSlot serializes terraform init within the process. The roots of
// several accounts can generate in parallel, sharing one plugin cache,
// which Terraform doesn't guarantee to be safe for concurrent installs;
// other processes wait for the cache's lock (see lockPluginCache). It is a
// channel rather than a mutex, so that a root waiting for its turn stops
// waiting when its context is done.
var initSlot = make(chan struct{}, 1)

// lockPluginCache waits until this process holds the lock of the plugin
// cache dir, or ctx is done. The lock is a file next to the cache, named
// after it with .lock, where Terraform, which reads the cache, never
// looks.
func lockPluginCache(ctx context.Context, dir string) (*filelock.Lock, error) {
	path := filepath.Clean(dir) + ".lock"
	lock, err := filelock.Wait(ctx, path, func() {
		logging.Infof("waiting for another process to finish installing providers into %s", dir)
	})
	if err != nil {
		return nil, fmt.Errorf("lock the plugin cache %s: %w", dir, err)
	}
	return lock, nil
}

// Initer is what Init runs: a Terraform, or anything that can init.
type Initer interface {
	Init(ctx context.Context, opts ...tfexec.InitOption) error
}

// Init runs terraform init in tf's working directory, after the pre-init
// step (see BeforeInit), one at a time (see initSlot). An init that fails reaching a registry or a
// download, such as on a timeout, runs once more after initRetryDelay: an
// init downloads every provider and module of a root, and one slow answer
// would otherwise fail the root. One that fails for anything else, such
// as the configuration, doesn't.
func Init(ctx context.Context, tf Initer, opts ...tfexec.InitOption) error {
	release, err := BeforeInit(ctx, tf)
	if err != nil {
		return err
	}
	defer release()
	select {
	case initSlot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-initSlot }()
	err = tf.Init(ctx, opts...)
	var timedOut *timeoutError
	if err == nil || ctx.Err() != nil || errors.As(err, &timedOut) || !networkInitError(err) {
		return err
	}
	logging.Warnf("terraform init failed reaching the network, trying once more in %s: %v", initRetryDelay, err)
	select {
	case <-time.After(initRetryDelay):
	case <-ctx.Done():
		return err
	}
	return tf.Init(ctx, opts...)
}

// HoldOverrideFile is the override file the pre-init step writes (see
// BeforeInit) to bound the providers of a root while terraform init runs:
// Terraform merges it over the root's required_providers, and the step's
// release function removes it again, so it is never part of a root's files.
const HoldOverrideFile = "zz_arkwarden_hold_override.tf"

// preInit is the step that runs before every init (see BeforeInit): it
// bounds the HashiCorp providers of a root while the hold is on, for the
// length of the init (see package holdbound, which registers it). Set once,
// by that package's init.
var preInit func(ctx context.Context, dir string) (release func(), err error)

// SetPreInit registers the step that runs in a root's directory before
// every init, under the hold on HashiCorp releases (see BeforeInit). The
// function it returns undoes what the step wrote, once the init is done.
func SetPreInit(step func(ctx context.Context, dir string) (release func(), err error)) {
	preInit = step
}

// BeforeInit runs the pre-init step in the working directory of tf, a
// Terraform that has one, where ctx's hold on HashiCorp releases is on: init
// would choose the newest release of a provider whose requirement has no
// upper bound, held or not. It fails where the step can't bound a
// requirement, and where none is registered, as an init that can't be
// bounded must not run. On success it returns the function that undoes the
// step, never nil: the caller runs it after the init, so that what the step
// wrote bounds the init alone and stays out of the root's files. Init calls
// it; a Terraform that flushes an in-memory root first (see run.Workspace)
// calls it after the flush, and reports no directory to Init.
func BeforeInit(ctx context.Context, tf any) (release func(), err error) {
	nothing := func() {}
	if holdlist.From(ctx).Lifted {
		return nothing, nil
	}
	rooted, ok := tf.(interface{ WorkingDir() string })
	if !ok || rooted.WorkingDir() == "" {
		return nothing, nil
	}
	if preInit == nil {
		return nil, errors.New("terraform init: no step is registered to bound the HashiCorp providers of the root before it runs, and init would choose releases held back since the breach of HashiCorp's CI")
	}
	if installer, ok := tf.(interface {
		InstallModules(context.Context) (string, error)
	}); ok {
		ctx = context.WithValue(ctx, moduleInstallerKey{}, installer.InstallModules)
	}
	release, err = preInit(ctx, rooted.WorkingDir())
	if err != nil {
		return nil, err
	}
	if release == nil {
		release = nothing
	}
	return release, nil
}

type moduleInstallerKey struct{}

// InstallModules installs the modules of the root the pre-init step runs
// for, as terraform get does, without installing its providers: the step
// needs them to read which providers the modules require. It returns the
// directory Terraform keeps its working files in (see Terraform), and
// fails where the Terraform of the init can't (see BeforeInit).
func InstallModules(ctx context.Context) (string, error) {
	install, ok := ctx.Value(moduleInstallerKey{}).(func(context.Context) (string, error))
	if !ok {
		return "", errors.New("this Terraform can't install modules without their providers")
	}
	return install(ctx)
}

// initRetryDelay is how long Init waits before it runs an init that
// failed reaching the network again.
var initRetryDelay = 5 * time.Second

// networkFailures are what Terraform and OpenTofu, and Go's HTTP client in
// their errors, say when an init fails reaching a registry or a download
// rather than for the configuration.
var networkFailures = []string{
	"could not connect to",
	"failed to request discovery document",
	"Client.Timeout exceeded",
	"TLS handshake timeout",
	"i/o timeout",
	"connection reset by peer",
	"connection refused",
	"no such host",
	"unexpected EOF",
	"context deadline exceeded",
	"502 Bad Gateway",
	"503 Service Unavailable",
	"504 Gateway Timeout",
	"429 Too Many Requests",
}

// networkInitError reports whether err, of an init, says it failed
// reaching the network.
func networkInitError(err error) bool {
	msg := err.Error()
	for _, s := range networkFailures {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// timeoutError is the error of a Terraform command that ran longer than
// it may (see WithTimeout).
type timeoutError struct {
	timeout time.Duration
}

func (e *timeoutError) Error() string {
	return fmt.Sprintf("timed out after %s", e.timeout)
}

// Unwrap makes a timeout a context.DeadlineExceeded.
func (e *timeoutError) Unwrap() error {
	return context.DeadlineExceeded
}

// timedTerraform is a Terraform whose every command runs for at most
// timeout. A command still running then is stopped, and fails with a
// timeoutError, unless the caller's context was done first.
type timedTerraform struct {
	Terraform
	timeout time.Duration
}

// WithTimeout returns tf with each command bounded by timeout (see
// timedTerraform), or tf itself if timeout is 0 or tf is bounded already.
func WithTimeout(tf Terraform, timeout time.Duration) Terraform {
	if timeout <= 0 {
		return tf
	}
	if _, ok := tf.(*timedTerraform); ok {
		return tf
	}
	return &timedTerraform{Terraform: tf, timeout: timeout}
}

// bounded runs command with a context that ends after t.timeout.
func (t *timedTerraform) bounded(ctx context.Context, command func(context.Context) error) error {
	timed, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()
	err := command(timed)
	if err != nil && ctx.Err() == nil && errors.Is(timed.Err(), context.DeadlineExceeded) {
		return &timeoutError{timeout: t.timeout}
	}
	return err
}

func (t *timedTerraform) InstallModules(ctx context.Context) (string, error) {
	var dataDir string
	err := t.bounded(ctx, func(ctx context.Context) (err error) {
		dataDir, err = t.Terraform.InstallModules(ctx)
		return err
	})
	return dataDir, err
}

func (t *timedTerraform) Init(ctx context.Context, opts ...tfexec.InitOption) error {
	return t.bounded(ctx, func(ctx context.Context) error {
		return t.Terraform.Init(ctx, opts...)
	})
}

func (t *timedTerraform) PlanJSON(ctx context.Context, w io.Writer, opts ...tfexec.PlanOption) (bool, error) {
	var changes bool
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		changes, err = t.Terraform.PlanJSON(ctx, w, opts...)
		return err
	})
	return changes, err
}

func (t *timedTerraform) Validate(ctx context.Context) (*tfjson.ValidateOutput, error) {
	var out *tfjson.ValidateOutput
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		out, err = t.Terraform.Validate(ctx)
		return err
	})
	return out, err
}

func (t *timedTerraform) ProvidersSchema(ctx context.Context) (*tfjson.ProviderSchemas, error) {
	var schemas *tfjson.ProviderSchemas
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		schemas, err = t.Terraform.ProvidersSchema(ctx)
		return err
	})
	return schemas, err
}

func (t *timedTerraform) ShowPlanFile(ctx context.Context, planPath string, opts ...tfexec.ShowOption) (*tfjson.Plan, error) {
	var p *tfjson.Plan
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		p, err = t.Terraform.ShowPlanFile(ctx, planPath, opts...)
		return err
	})
	return p, err
}

func (t *timedTerraform) FormatCheck(ctx context.Context, opts ...tfexec.FormatOption) (bool, []string, error) {
	var formatted bool
	var unformatted []string
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		formatted, unformatted, err = t.Terraform.FormatCheck(ctx, opts...)
		return err
	})
	return formatted, unformatted, err
}

// timedDriftTerraform is a DriftTerraform whose every command runs for at
// most a timeout (see timedTerraform).
type timedDriftTerraform struct {
	*timedTerraform
	drift DriftTerraform
}

// DriftWithTimeout returns tf with each command bounded by timeout (see
// timedDriftTerraform), or tf itself if timeout is 0 or tf is bounded
// already.
func DriftWithTimeout(tf DriftTerraform, timeout time.Duration) DriftTerraform {
	if _, ok := tf.(*timedDriftTerraform); ok || timeout <= 0 {
		return tf
	}
	return &timedDriftTerraform{timedTerraform: &timedTerraform{Terraform: tf, timeout: timeout}, drift: tf}
}

func (t *timedDriftTerraform) StatePull(ctx context.Context, opts ...tfexec.StatePullOption) (string, error) {
	var state string
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		state, err = t.drift.StatePull(ctx, opts...)
		return err
	})
	return state, err
}

func (t *timedDriftTerraform) WorkspaceSelect(ctx context.Context, workspace string, opts ...tfexec.WorkspaceSelectOption) error {
	return t.bounded(ctx, func(ctx context.Context) error {
		return t.drift.WorkspaceSelect(ctx, workspace, opts...)
	})
}

func (t *timedDriftTerraform) Apply(ctx context.Context, opts ...tfexec.ApplyOption) error {
	return t.bounded(ctx, func(ctx context.Context) error {
		return t.drift.Apply(ctx, opts...)
	})
}

func (t *timedDriftTerraform) ShowStateFile(ctx context.Context, statePath string, opts ...tfexec.ShowOption) (*tfjson.State, error) {
	var state *tfjson.State
	err := t.bounded(ctx, func(ctx context.Context) error {
		var err error
		state, err = t.drift.ShowStateFile(ctx, statePath, opts...)
		return err
	})
	return state, err
}

// EmptyStatePattern names the temporary directories of EmptyState.
const EmptyStatePattern = "arkwarden-import-state-"

// EmptyState returns the path of a state file that doesn't exist, in a
// new temporary directory, and a function that removes the directory.
// Plans with it read no state (see Stateless), and its lock is
// in that directory.
func EmptyState() (string, func(), error) {
	empty, err := os.MkdirTemp("", EmptyStatePattern)
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(empty, LocalStateFileName), func() { _ = os.RemoveAll(empty) }, nil
}

// WithoutLocalState returns tf for dir, whose plans read no state: if dir
// has the local state of a root applied without a backend (see
// LocalStateFileName), they plan with an empty state outside dir instead
// (see EmptyState), as the engine plans a root with a backend, whose state it
// never reaches. With dir's state, Terraform would skip the import of
// each resource the state has, and so generate no configuration for it;
// the root's own plans, by whoever applies it, skip those imports, and
// its moved blocks move the state's resources. The state is never
// written, as a plan doesn't write state. The function it returns removes
// the empty state's directory.
func WithoutLocalState(tf Terraform, dir string) (Terraform, func(), error) {
	if _, err := os.Stat(filepath.Join(dir, LocalStateFileName)); errors.Is(err, fs.ErrNotExist) {
		return tf, func() {}, nil
	} else if err != nil {
		return nil, nil, err
	}
	state, remove, err := EmptyState()
	if err != nil {
		return nil, nil, err
	}
	return Stateless(tf, state), remove, nil
}

// Stateless returns tf with its plans reading the state at state, which
// doesn't exist (see EmptyState), rather than its directory's (see
// statelessTerraform).
func Stateless(tf Terraform, state string) Terraform {
	return &statelessTerraform{Terraform: tf, state: state}
}

// statelessTerraform is a Terraform whose plans read the state at state,
// which doesn't exist (see EmptyState), rather than the state of the
// directory it plans, in terraform.tfstate or a workspace's: -state
// takes the place of both.
type statelessTerraform struct {
	Terraform
	state string
}

func (s *statelessTerraform) PlanJSON(ctx context.Context, w io.Writer, opts ...tfexec.PlanOption) (bool, error) {
	// -state is a legacy flag, which Terraform and OpenTofu still take for
	// the local backend; a backend block for the empty state instead would
	// change the backend that terraform init records in the root.
	state := tfexec.State(s.state) //nolint:staticcheck // see above
	return s.Terraform.PlanJSON(ctx, w, append(slices.Clone(opts), state)...)
}

// LocalStateFile reports whether name is a file Terraform's local backend
// keeps a root's state in, its backups and its lock, which the output's
// .gitignore leaves out; its workspaces' states are in the directory
// WorkspaceStateDir.
func LocalStateFile(name string) bool {
	return strings.HasPrefix(name, LocalStateFileName) || name == ".terraform.tfstate.lock.info"
}
