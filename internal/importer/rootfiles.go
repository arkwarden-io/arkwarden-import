// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	goversion "github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/match"
)

// rootFiles are the files every output directory starts with, and the
// versions they pin.
type rootFiles struct {
	files         map[string][]byte // versions.tf and providers.tf
	engineVersion string
	provider      rootfile.Provider // Version is the constraint
	// version is the provider version the constraint pins the release
	// line of, which decides the catalogue entries that depend on it.
	version *goversion.Version
	// heldBack says which modules keep the provider below its newest
	// release, within its newest major release, if any do.
	heldBack string
	// refused are the module versions that accept only an older major
	// release of the provider: their adapters aren't used.
	refused []moduleConstraint
	// capped says the provider is held below its newest release by a cap
	// (see capOf), rather than by what the modules accept.
	capped bool
	// bounded says the provider's constraint stops at the last release
	// before the breach of HashiCorp's CI (see holdlist), so that a
	// later terraform init installs none after it.
	bounded bool
	// bound is the release that constraint stops at, if bounded, which
	// matched writes again after it settles the constraint.
	bound *goversion.Version
	// required, if set, is how the repository --match reads bounds the
	// Terraform releases the roots require (see matched).
	required *rootfile.VersionStyle
}

// rootConfig renders versions.tf and providers.tf for every output
// directory: required_version from the oldest Terraform release generated
// configuration works with (rootfile.MinimumVersion; Generate raises it for
// what a root uses), and the provider pinned to its newest minor release
// line in registry (the engine's default registry), unless its source names
// another: the newest release the module versions the import may call
// accept (constraints). A module version that accepts no release of the
// provider's newest major release line doesn't hold the provider back: it
// is refused, and the import doesn't call it (see newestMajor). A
// registryURL replaces the registry, for tests.
func rootConfig(ctx context.Context, client *http.Client, registry, registryURL, execPath string, p rootfile.Provider, constraints []moduleConstraint) (*rootFiles, error) {
	engineVersion, err := tfrun.BinaryVersion(ctx, execPath)
	if err != nil {
		return nil, err
	}
	source := qualifiedSource(registry, p.Source)
	latest, err := versions.LatestProviderVersion(ctx, client, registryURL, source)
	if err != nil {
		return nil, err
	}
	constraints, refused := newestMajor(ctx, client, registryURL, source, latest, constraints)
	for _, c := range refused {
		logging.Warnf("%s %s: not called: it accepts %s %s, and the newest release is %s; its resources stay in the root", c.module, c.version, p.Source, c.constraint, latest)
	}
	chosen, held := latest, ""
	all := make([]goversion.Constraints, 0, len(constraints)+1)
	for _, c := range constraints {
		all = append(all, c.constraint)
	}
	limit, capped := capOf(source)
	// The cap applies when the newest release is one it keeps out, and
	// also when the newest release the hold or the minimum release age
	// leaves is under it but its minor line, which ~> admits, reaches it:
	// the cap's release then is what terraform init would install.
	capExcludes := capped && limit.excludes(latest)
	capped = capped && (capExcludes || limit.admittedBy(rootfile.ProviderConstraint(latest)))
	if capped {
		all = append(all, limit.constraint())
	}
	if len(all) > 0 {
		v, err := versions.ProviderVersion(ctx, client, registryURL, source, all)
		var declined []moduleConstraint
		if err != nil && capped {
			// The cap exists to avoid the newest release, so it stays:
			// the modules that accept nothing under it are declined.
			v, constraints, declined, err = pinUnderCap(ctx, client, registryURL, source, limit, constraints)
			if err != nil {
				return nil, err
			}
			for _, c := range declined {
				logging.Warnf("%s %s: not called: it accepts %s %s, and no release under %s, which holds %s back (%s), is among them; its resources stay in the root", c.module, c.version, p.Source, c.constraint, limit.below, p.Source, limit.reason)
			}
			refused = append(refused, declined...)
		}
		switch {
		case err != nil:
			// The modules' calls then fail their plans and are declined.
			logging.Warnf("%s: %v; pinning the newest release, %s", p.Source, err, latest)
		case v.LessThan(latest):
			chosen, held = v, heldBack(latest, constraints)
			if capExcludes {
				held = strings.TrimPrefix(held+"; ", "; ") + p.Source + " " + limit.reason
			}
			logging.Infof("%s: pinning %s: %s", p.Source, v, held)
		}
	}
	p.Version = rootfile.ProviderConstraint(chosen)
	if capped {
		// ~> 6.73 would let terraform init install the release the cap
		// keeps out: pin the patch releases of the chosen minor only.
		p.Version = rootfile.PatchConstraint(chosen)
	}
	// A HashiCorp provider's constraint stops at its last release before
	// the breach (see holdlist), whatever ~> would admit.
	bound, err := versions.HoldBound(ctx, client, registryURL, source)
	if err != nil {
		return nil, err
	}
	p.Version = holdlist.Bounded(p.Version, bound)
	isBounded := bound != nil
	if isBounded {
		held = strings.TrimPrefix(held+"; ", "; ") + "releases after the last one before " + holdlist.Incident + " are held back (see " + versions.VersionsDocs + ")"
	}
	providers, err := rootfile.ProvidersFile(p)
	if err != nil {
		return nil, err
	}
	return &rootFiles{
		files: map[string][]byte{
			rootfile.VersionsFileName:  rootfile.VersionsFile(rootfile.RequiredVersion(rootfile.MinimumVersion()), p),
			rootfile.ProvidersFileName: providers,
		},
		engineVersion: engineVersion.String(),
		provider:      p,
		heldBack:      held,
		refused:       refused,
		version:       chosen,
		capped:        capped,
		bounded:       isBounded,
		bound:         bound,
	}, nil
}

// matched makes the root files those of the repository m read, where it
// settles them (see match.Match.Provider and match.Match.RequiredVersion):
// the provider's version constraint and the Terraform releases the roots
// require, which the engine raises to what a root's configuration needs.
// It writes versions.tf again, and keeps what it matched of the required
// releases for the engine. A nil m leaves them as they are.
func (f *rootFiles) matched(m *match.Match) {
	if m == nil {
		return
	}
	if c, ok := m.Provider(f.provider.Source, f.version, f.capped || f.bounded || f.heldBack != "", f.provider.Version); ok {
		// Whatever the repository requires, the hold's bound stays.
		f.provider.Version = holdlist.Bounded(c, f.bound)
	}
	minimum := rootfile.MinimumVersion()
	required := rootfile.RequiredVersion(minimum)
	engineVersion, _ := goversion.NewVersion(f.engineVersion)
	if lower, upper, ok := m.RequiredVersion(engineVersion, minimum, required); ok {
		f.required = &rootfile.VersionStyle{Lower: lower, Upper: upper}
		required = f.required.Constraint(minimum)
	}
	f.files[rootfile.VersionsFileName] = rootfile.VersionsFile(required, f.provider)
}

// writeGitignore writes a .gitignore for Terraform into the output
// directory. One it already has keeps its lines, in their order: only the
// entries of engine.GitignoreFile it lacks are added at its end, so that
// running again changes nothing.
func writeGitignore(outputDir string) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(outputDir, ".gitignore")
	existing, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// Atomically: accounts imported in parallel write it at the same time.
		return fsutil.WriteFile(path, []byte(engine.GitignoreFile), 0o644)
	}
	if err != nil {
		return err
	}
	content, changed := withGitignoreEntries(string(existing))
	if !changed {
		return nil
	}
	return fsutil.WriteFile(path, []byte(content), 0o644)
}

// withGitignoreEntries returns the content of a .gitignore with the entries
// of engine.GitignoreFile it lacks added at its end, and whether it added
// any. Its own lines stay as they are, in the line ending it uses.
func withGitignoreEntries(content string) (string, bool) {
	have := map[string]bool{}
	for _, line := range strings.Split(content, "\n") {
		have[strings.TrimSpace(line)] = true
	}
	eol := "\n"
	if strings.Contains(content, "\r\n") {
		eol = "\r\n"
	}
	var missing []string
	for _, line := range strings.Split(engine.GitignoreFile, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") && !have[line] {
			missing = append(missing, line)
		}
	}
	if len(missing) == 0 {
		return content, false
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += eol
	}
	return content + strings.Join(missing, eol) + eol, true
}

// engineProvider describes the provider for the generated configuration.
func engineProvider(provider harvest.Provider) rootfile.Provider {
	name := provider.Name()
	source := provider.Profile().Source
	if source == "" {
		source = "hashicorp/" + name
	}
	var config map[string]interface{}
	if providers, ok := provider.ProviderBlock()["provider"].(map[string]interface{}); ok {
		config, _ = providers[name].(map[string]interface{})
	}
	return rootfile.Provider{Name: name, Source: source, Config: config}
}

// qualifiedSource adds registry to a provider source without a host:
// hashicorp/aws resolves to registry.terraform.io/hashicorp/aws in
// Terraform and registry.opentofu.org/hashicorp/aws in OpenTofu.
func qualifiedSource(registry, source string) string {
	if strings.Count(source, "/") == 1 {
		return registry + "/" + source
	}
	return source
}

// BackendFileName holds a generated root's state backend.
const BackendFileName = "backend.tf"

// pinUnderCap returns the newest release of the provider at source under
// limit that the module versions in constraints accept, with the ones it
// keeps, taken in order, and the ones it declines because no release under
// the cap is among those the ones before them accept too. It fails when no
// release is under the cap.
func pinUnderCap(ctx context.Context, client *http.Client, registryURL, source string, limit providerCap, constraints []moduleConstraint) (v *goversion.Version, kept, declined []moduleConstraint, err error) {
	all := []goversion.Constraints{limit.constraint()}
	for _, c := range constraints {
		if _, err := versions.ProviderVersion(ctx, client, registryURL, source, append(slices.Clone(all), c.constraint)); err != nil {
			declined = append(declined, c)
			continue
		}
		all = append(all, c.constraint)
		kept = append(kept, c)
	}
	v, err = versions.ProviderVersion(ctx, client, registryURL, source, all)
	return v, kept, declined, err
}
