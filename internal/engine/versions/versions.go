// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package versions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/runstate"
)

// registryTimeout bounds one registry request; registryBodyLimit bounds
// what the registry's answer may hold.
const (
	registryTimeout   = 30 * time.Second
	registryBodyLimit = 4 << 20
)

// registryAttempts is how many times a registry lookup is tried when the
// connection fails or the registry answers 429 or 5xx; registryBackoff is
// the wait before the second attempt, doubled before each later one.
const registryAttempts = 3

const registryBackoff = time.Second

// registryBackoffKey carries, in a lookup's context, a wait that replaces
// registryBackoff, for tests.
type registryBackoffKey struct{}

// registryAnswersKey is the key of a run's registry answers kept with the
// run (see registryAnswers).
type registryAnswersKey struct{}

// registryAnswers returns the registry's answers by URL that ctx's run
// remembers: one import asks once, however many accounts and regions it
// covers, and every root it generates pins the same release. They are
// kept with the run (see runstate.Kept), so that another run in the
// process, such as a later import with the MCP server, asks again and gets
// the releases published since; a context of no run shares the answers of
// every such call in the process.
func registryAnswers(ctx context.Context) *sync.Map {
	return runstate.Kept(runstate.FromContext(ctx), registryAnswersKey{}, func() *sync.Map { return &sync.Map{} })
}

// getRegistry returns what the registry answers at url, what names the
// lookup in errors, retrying a failed connection, a 429 or a 5xx answer.
func getRegistry(ctx context.Context, client *http.Client, url, what string) ([]byte, error) {
	answers := registryAnswers(ctx)
	if content, ok := answers.Load(url); ok {
		return content.([]byte), nil
	}
	var content []byte
	var err error
	wait := registryBackoff
	if d, ok := ctx.Value(registryBackoffKey{}).(time.Duration); ok {
		wait = d
	}
	for attempt := 1; ; attempt++ {
		var retry bool
		content, retry, err = fetchVersions(ctx, client, url)
		if err == nil || !retry || attempt == registryAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("look up %s: %w", what, ctx.Err())
		case <-time.After(wait):
		}
		wait *= 2
	}
	if err != nil {
		return nil, fmt.Errorf("look up %s: %w", what, err)
	}
	answers.Store(url, content)
	return content, nil
}

// LatestProviderVersion asks the registry for the newest release of the
// provider at source ("hashicorp/aws" or "registry.terraform.io/hashicorp/aws"),
// leaving out prereleases and the releases the hold list and the minimum
// release age keep out (see holdlist). baseURL replaces https://<host>
// when not empty, for tests.
func LatestProviderVersion(ctx context.Context, client *http.Client, baseURL, source string) (*version.Version, error) {
	return ProviderVersion(ctx, client, baseURL, source, nil)
}

// ProviderVersion is LatestProviderVersion within constraints: the newest
// release every one of them accepts.
func ProviderVersion(ctx context.Context, client *http.Client, baseURL, source string, constraints []version.Constraints) (*version.Version, error) {
	parts := strings.Split(source, "/")
	if len(parts) == 2 {
		parts = append([]string{tfrun.DefaultRegistry}, parts...)
	}
	if len(parts) != 3 {
		return nil, fmt.Errorf("provider source %q is not [host/]namespace/type", source)
	}
	if baseURL == "" {
		baseURL = "https://" + parts[0]
	}
	url := fmt.Sprintf("%s/v1/providers/%s/%s/versions", baseURL, parts[1], parts[2])
	what := source + " versions"
	content, err := getRegistry(ctx, client, url, what)
	if err != nil {
		return nil, err
	}
	var body struct {
		Versions []struct {
			Version string `json:"version"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(content, &body); err != nil {
		return nil, fmt.Errorf("look up %s: %w", what, err)
	}
	policy := holdlist.From(ctx)
	var published map[string]time.Time
	if holdNeedsDates(policy) {
		var err error
		if published, err = publishedDates(ctx, client, baseURL, parts, policy); err != nil {
			return nil, err
		}
	}
	var latest, held *version.Version
	var heldReason string
	released := false
	for _, entry := range body.Versions {
		v, err := version.NewVersion(entry.Version)
		if err != nil || v.Prerelease() != "" {
			continue
		}
		released = true
		if !accepts(constraints, v) {
			continue
		}
		if reason := policy.Reject(source, v, published[v.String()]); reason != "" {
			if held == nil || v.GreaterThan(held) {
				held, heldReason = v, reason
			}
			continue
		}
		if latest == nil || v.GreaterThan(latest) {
			latest = v
		}
	}
	switch {
	case !released:
		return nil, fmt.Errorf("look up %s: %s lists no releases", what, url)
	case latest == nil && held != nil:
		return nil, fmt.Errorf("look up %s: no release meets %s that may be used: %s %s is %s", what, joinConstraints(constraints), source, held, heldReason)
	case latest == nil:
		return nil, fmt.Errorf("look up %s: no release meets %s", what, joinConstraints(constraints))
	}
	if held != nil && held.GreaterThan(latest) {
		logSkipped(ctx, source, held, heldReason, latest)
	}
	return latest, nil
}

// holdNeedsDates reports whether policy can reject a release by its
// date.
func holdNeedsDates(p holdlist.Policy) bool {
	return p.MinAge > 0 || !p.Lifted
}

// registryDatesKey is the key of what a run logged about release dates it
// couldn't read (see registryAnswers).
type registryDatesKey struct{}

// publishedDates returns when the registry says each release of the
// provider at parts (host, namespace, type) was published, by version, or
// nil if it says nothing: the Terraform Registry's v2 API has the dates,
// which its v1 list of releases leaves out, and the OpenTofu registry has
// none, where only the hold list's last good releases apply.
//
// Without the dates the hold can't tell a release of a HashiCorp provider
// the hold list lacks from one published after the breach, so, while the
// hold is on, that is an error and no release is chosen; for the providers
// the list names, and for other publishers, whose minimum release age
// can't then be checked, it is a warning.
func publishedDates(ctx context.Context, client *http.Client, baseURL string, parts []string, policy holdlist.Policy) (map[string]time.Time, error) {
	source := strings.Join(parts, "/")
	url := fmt.Sprintf("%s/v2/providers/%s/%s?include=provider-versions&fields%%5Bprovider-versions%%5D=version,published-at", baseURL, parts[1], parts[2])
	var body struct {
		Included []struct {
			Attributes struct {
				Version     string `json:"version"`
				PublishedAt string `json:"published-at"`
			} `json:"attributes"`
		} `json:"included"`
	}
	var err error
	if baseURL == "https://"+parts[0] && parts[0] != tfrun.DefaultRegistry {
		err = fmt.Errorf("%s publishes no release dates", parts[0])
	} else {
		var content []byte
		if content, err = getRegistry(ctx, client, url, source+" release dates"); err == nil {
			err = json.Unmarshal(content, &body)
		}
	}
	if err == nil && len(body.Included) == 0 {
		err = errors.New("it lists no release dates")
	}
	if err != nil {
		if policy.NeedsDates(source) {
			return nil, fmt.Errorf("look up %s release dates: %w; without them no release of %s can be shown to predate %s, so none is chosen: retry, pin the release yourself in the root's versions.tf, or pass --lift-hashicorp-hold once HashiCorp has rotated its keys (see %s)", source, err, source, holdlist.Incident, VersionsDocs)
		}
		warnOnce(ctx, source, func() {
			logging.Warnf("%s: the release dates are unavailable (%v); the minimum release age isn't checked, and only the releases the hold list names are held", source, err)
		})
		return nil, nil
	}
	dates := make(map[string]time.Time, len(body.Included))
	for _, entry := range body.Included {
		t, err := time.Parse(time.RFC3339, entry.Attributes.PublishedAt)
		if err != nil {
			continue
		}
		if v, err := version.NewVersion(entry.Attributes.Version); err == nil {
			dates[v.String()] = t
		}
	}
	return dates, nil
}

// VersionsDocs is the page that explains the hold on HashiCorp releases.
const VersionsDocs = "https://arkwarden-io.github.io/arkwarden-import/versions/"

// warnOnce runs log once for each key in ctx's run.
func warnOnce(ctx context.Context, key string, log func()) {
	seen := runstate.Kept(runstate.FromContext(ctx), registryDatesKey{}, func() *sync.Map { return &sync.Map{} })
	if _, loaded := seen.LoadOrStore(key, struct{}{}); !loaded {
		log()
	}
}

// registrySkipKey is the key of the releases a run logged as skipped.
type registrySkipKey struct{}

// logSkipped says, once for each release in a run, that held, newer than
// the release chosen, was not used, and why.
func logSkipped(ctx context.Context, source string, held *version.Version, reason string, chosen *version.Version) {
	warnOnceFor := runstate.Kept(runstate.FromContext(ctx), registrySkipKey{}, func() *sync.Map { return &sync.Map{} })
	if _, loaded := warnOnceFor.LoadOrStore(source+" "+held.String(), struct{}{}); loaded {
		return
	}
	logging.Warnf("%s %s: skipped, %s; using %s (--lift-hashicorp-hold and --min-release-age change this)", source, held, reason, chosen)
}

// HoldBound returns the newest release of the provider at source that
// the hold list allows, which a generated constraint must not admit
// anything newer than, or nil if the hold is lifted or the provider isn't
// HashiCorp's: the last good release of a provider the hold list names,
// else, for another HashiCorp provider, the newest release the registry
// says was published before the breach. It fails when the registry's dates
// can't be read, or none of its releases predates the breach, as a bound
// that isn't known can't be left out.
func HoldBound(ctx context.Context, client *http.Client, baseURL, source string) (*version.Version, error) {
	policy := holdlist.From(ctx)
	if policy.Lifted || !holdlist.IsHashiCorp(source) {
		return nil, nil
	}
	if last := policy.LastGood(source); last != nil {
		return last, nil
	}
	parts := strings.Split(source, "/")
	if len(parts) == 2 {
		parts = append([]string{tfrun.DefaultRegistry}, parts...)
	}
	if len(parts) != 3 {
		return nil, fmt.Errorf("provider source %q is not [host/]namespace/type", source)
	}
	if baseURL == "" {
		baseURL = "https://" + parts[0]
	}
	dates, err := publishedDates(ctx, client, baseURL, parts, policy)
	if err != nil {
		return nil, err
	}
	var bound *version.Version
	for s, published := range dates {
		v, err := version.NewVersion(s)
		if err != nil || v.Prerelease() != "" || !published.Before(holdlist.HoldFrom) {
			continue
		}
		if bound == nil || v.GreaterThan(bound) {
			bound = v
		}
	}
	if bound == nil {
		return nil, fmt.Errorf("look up %s release dates: no release of it predates %s, so none can be chosen: pin a release yourself, or pass --lift-hashicorp-hold once HashiCorp has rotated its keys (see %s)", source, holdlist.Incident, VersionsDocs)
	}
	return bound, nil
}

// accepts reports whether every one of constraints accepts v.
func accepts(constraints []version.Constraints, v *version.Version) bool {
	for _, c := range constraints {
		if !c.Check(v) {
			return false
		}
	}
	return true
}

func joinConstraints(constraints []version.Constraints) string {
	s := make([]string, len(constraints))
	for i, c := range constraints {
		s[i] = c.String()
	}
	return strings.Join(s, " and ")
}

// ModuleRelease is a release of a registry module, with the versions of
// each provider it accepts, by provider source (such as hashicorp/aws).
type ModuleRelease struct {
	Version   *version.Version
	Providers map[string]version.Constraints
}

// ModuleReleases lists the releases of the registry module at source
// (namespace/name/system, with //path for a submodule, as in a module
// call's source), newest first, leaving out prereleases. Each has the
// provider versions the module, or the submodule, accepts. baseURL
// replaces https://registry.terraform.io when not empty, for tests.
func ModuleReleases(ctx context.Context, client *http.Client, baseURL, source string) ([]ModuleRelease, error) {
	module, subdir, _ := strings.Cut(source, "//")
	if strings.Count(module, "/") != 2 {
		return nil, fmt.Errorf("module source %q is not namespace/name/system", source)
	}
	if baseURL == "" {
		baseURL = "https://" + tfrun.DefaultRegistry
	}
	what := source + " versions"
	content, err := getRegistry(ctx, client, baseURL+"/v1/modules/"+module+"/versions", what)
	if err != nil {
		return nil, err
	}
	type providers []struct {
		Name    string `json:"name"`
		Source  string `json:"source"`
		Version string `json:"version"`
	}
	var body struct {
		Modules []struct {
			Versions []struct {
				Version string `json:"version"`
				Root    struct {
					Providers providers `json:"providers"`
				} `json:"root"`
				Submodules []struct {
					Path      string    `json:"path"`
					Providers providers `json:"providers"`
				} `json:"submodules"`
			} `json:"versions"`
		} `json:"modules"`
	}
	if err := json.Unmarshal(content, &body); err != nil {
		return nil, fmt.Errorf("look up %s: %w", what, err)
	}
	var releases []ModuleRelease
	for _, m := range body.Modules {
		for _, entry := range m.Versions {
			v, err := version.NewVersion(entry.Version)
			if err != nil || v.Prerelease() != "" {
				continue
			}
			ps := entry.Root.Providers
			if subdir != "" {
				ps = nil
				for _, s := range entry.Submodules {
					if s.Path == subdir {
						ps = s.Providers
					}
				}
			}
			release := ModuleRelease{Version: v, Providers: map[string]version.Constraints{}}
			for _, p := range ps {
				if p.Version == "" {
					continue
				}
				c, err := version.NewConstraint(p.Version)
				if err != nil {
					continue
				}
				source := p.Source
				if source == "" {
					source = "hashicorp/" + p.Name
				}
				release.Providers[strings.ToLower(source)] = c
			}
			releases = append(releases, release)
		}
	}
	if len(releases) == 0 {
		return nil, fmt.Errorf("look up %s: no releases", what)
	}
	sort.Slice(releases, func(i, j int) bool { return releases[i].Version.GreaterThan(releases[j].Version) })
	return releases, nil
}

// fetchVersions returns what the registry answers at url, within
// registryTimeout: a registry that hangs must not hold the import up for
// good. retry says whether another attempt may succeed: after a failed
// connection or a timeout, or a 429 or 5xx answer.
func fetchVersions(ctx context.Context, client *http.Client, url string) (content []byte, retry bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, !errors.Is(err, context.Canceled), err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500, fmt.Errorf("%s returned %s", url, resp.Status)
	}
	content, err = io.ReadAll(io.LimitReader(resp.Body, registryBodyLimit+1))
	if err != nil {
		return nil, true, err
	}
	// Cut off, the answer would fail as JSON that ends too soon.
	if len(content) > registryBodyLimit {
		return nil, false, fmt.Errorf("%s answered with more than %d MiB, the most arkwarden-import reads", url, registryBodyLimit>>20)
	}
	return content, false, nil
}

// LockedVersion returns the version of the provider at source
// (host/namespace/type) that a dependency lock file records, or "" if it
// records none.
func LockedVersion(lock []byte, source string) string {
	f, err := hclfile.Parse(tfrun.LockFileName, lock)
	if err != nil {
		return ""
	}
	for _, b := range f.Syntax.Blocks {
		if b.Type != "provider" || len(b.Labels) != 1 || !strings.EqualFold(b.Labels[0], source) {
			continue
		}
		if attr, ok := b.Body.Attributes["version"]; ok {
			if v, diags := attr.Expr.Value(nil); !diags.HasErrors() && v.Type() == cty.String && !v.IsNull() {
				return v.AsString()
			}
		}
	}
	return ""
}

// PinnedToLock returns versions, a file with a terraform block, with each
// provider its required_providers names that lock records pinned to the
// locked release's minor line (see ProviderConstraint): init then accepts
// the lock, instead of failing on a constraint the locked release doesn't
// meet. While policy's hold is on, a HashiCorp provider's constraint stops
// at the newer of the last good release and the locked one (see
// holdlist.Policy.ExistingBound), so init can't install a held release. Requirements that aren't literal, and providers lock doesn't
// record, stay as they are.
func PinnedToLock(policy holdlist.Policy, versions, lock []byte) ([]byte, error) {
	f, diags := hclfile.ParseDiagnostics(rootfile.VersionsFileName, versions)
	if diags.HasErrors() {
		return nil, diags
	}
	changed := false
	for _, tb := range f.Edit().Body().Blocks() {
		if tb.Type() != "terraform" {
			continue
		}
		for _, rb := range tb.Body().Blocks() {
			if rb.Type() != "required_providers" {
				continue
			}
			for name, attr := range rb.Body().Attributes() {
				expr, diags := hclsyntax.ParseExpression(attr.Expr().BuildTokens(nil).Bytes(), rootfile.VersionsFileName, hcl.InitialPos)
				if diags.HasErrors() {
					continue
				}
				v, diags := expr.Value(nil)
				if diags.HasErrors() || !v.Type().IsObjectType() || !v.Type().HasAttribute("source") {
					continue
				}
				source := v.GetAttr("source")
				if source.IsNull() || source.Type() != cty.String {
					continue
				}
				locked, err := version.NewVersion(LockedVersionOf(lock, source.AsString()))
				if err != nil {
					continue
				}
				requirement := v.AsValueMap()
				constraint := rootfile.ProviderConstraint(locked)
				if bound := policy.ExistingBound(source.AsString(), locked); bound != nil {
					constraint = holdlist.Bounded(constraint, bound)
				}
				requirement["version"] = cty.StringVal(constraint)
				rb.Body().SetAttributeValue(name, cty.ObjectVal(requirement))
				changed = true
			}
		}
	}
	if !changed {
		return versions, nil
	}
	return hclwrite.Format(f.Edit().Bytes()), nil
}

// LockedVersionOf is LockedVersion for a provider source as
// required_providers names it: without a host, it is the provider of the
// Terraform or the OpenTofu registry, whichever the lock records.
func LockedVersionOf(lock []byte, source string) string {
	if strings.Count(source, "/") >= 2 {
		return LockedVersion(lock, source)
	}
	for _, registry := range []string{tfrun.DefaultRegistry, tfrun.TofuBinary.Registry} {
		if v := LockedVersion(lock, registry+"/"+source); v != "" {
			return v
		}
	}
	return ""
}
