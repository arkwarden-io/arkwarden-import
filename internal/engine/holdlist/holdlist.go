// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package holdlist keeps arkwarden-import from choosing a HashiCorp
// release published after the 5 December 2026 breach of HashiCorp's CI,
// and makes it wait a minimum age for any provider release.
//
// On 5 December 2026 two HashiCorp bot accounts pushed workflows that
// stole secrets from the CI of the AWS, AzureRM and Google providers and
// other HashiCorp repositories, apparently including the key that signs
// every HashiCorp release and the token that syncs the Terraform
// Registry. The next release could be correctly signed and hostile. Until
// HashiCorp confirms it has rotated the keys, a HashiCorp provider
// release is used only if it was published before 5 December, and a
// release of any provider only once it is a minimum age old.
package holdlist

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/go-version"
)

// Incident names the breach in what arkwarden-import logs.
const Incident = "the 5 December 2026 HashiCorp CI breach"

// DefaultMinAge is how old a provider release must be to be chosen.
const DefaultMinAge = 7 * 24 * time.Hour

// HoldFrom is when the breach began: a HashiCorp release published on or
// after it is held.
var HoldFrom = time.Date(2026, time.December, 5, 0, 0, 0, 0, time.UTC)

// lastGood are the newest releases before the breach of the HashiCorp
// providers arkwarden-import uses, by namespace and type (StepSecurity,
// 8 December 2026). The registry's release list has no dates, so a
// release newer than these is held whatever date the registry's other
// API gives it.
var lastGood = map[string]*version.Version{
	"hashicorp/aws":         version.Must(version.NewVersion("6.75.0")),
	"hashicorp/azurerm":     version.Must(version.NewVersion("5.16.0")),
	"hashicorp/google":      version.Must(version.NewVersion("8.12.0")),
	"hashicorp/google-beta": version.Must(version.NewVersion("8.12.0")),
	"hashicorp/hcp":         version.Must(version.NewVersion("0.115.0")),
}

// terraformLastGood is the newest Terraform release before the breach
// (1.17.3, 2 December 2026).
var terraformLastGood = version.Must(version.NewVersion("1.17.3"))

// Policy says which releases may be chosen.
type Policy struct {
	// Lifted lifts the hold on HashiCorp releases: set once HashiCorp
	// confirms it has rotated its signing keys.
	Lifted bool
	// MinAge is how old a provider release must be, 0 for no minimum.
	MinAge time.Duration
	// Now replaces time.Now, for tests.
	Now func() time.Time
}

// Default is the policy when nothing sets another: the hold on, and the
// minimum age of DefaultMinAge.
func Default() Policy { return Policy{MinAge: DefaultMinAge} }

type contextKey struct{}

// WithPolicy returns ctx with p as its policy: the command line sets it for
// each command it runs, from that command's flags and the environment, so
// that no command, such as one an MCP server runs for a tool call, changes
// the policy of another.
func WithPolicy(ctx context.Context, p Policy) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

// From returns the policy of ctx, or Default.
func From(ctx context.Context) Policy {
	if ctx != nil {
		if p, ok := ctx.Value(contextKey{}).(Policy); ok {
			return p
		}
	}
	return Default()
}

// key returns source's namespace and type in lower case, with or without
// its registry's host.
func key(source string) string {
	parts := strings.Split(strings.ToLower(source), "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

// IsHashiCorp reports whether source, with or without its registry's
// host, is a provider of the hashicorp namespace.
func IsHashiCorp(source string) bool {
	return strings.HasPrefix(key(source), "hashicorp/")
}

// LastGood returns the newest release before the breach of the provider
// at source, if it is a HashiCorp provider arkwarden-import knows and the
// hold is on.
func (p Policy) LastGood(source string) *version.Version {
	if p.Lifted {
		return nil
	}
	return lastGood[key(source)]
}

// TerraformLastGood returns the newest Terraform release before the
// breach while the hold is on, else nil.
func (p Policy) TerraformLastGood() *version.Version {
	if p.Lifted {
		return nil
	}
	return terraformLastGood
}

// Reject says why the release v of the provider at source, published at
// published (zero if unknown), may not be chosen, or returns "".
func (p Policy) Reject(source string, v *version.Version, published time.Time) string {
	if !p.Lifted && IsHashiCorp(source) {
		last := lastGood[key(source)]
		if last != nil && v.GreaterThan(last) {
			return fmt.Sprintf("newer than %s, the last release before %s", last, Incident)
		}
		if last == nil && published.IsZero() {
			return fmt.Sprintf("undated: the registry gives it no publication date, so it can't be shown to predate %s", Incident)
		}
		if !published.IsZero() && !published.Before(HoldFrom) {
			return fmt.Sprintf("published %s, on or after %s", published.UTC().Format("2006-01-02"), Incident)
		}
	}
	if p.MinAge > 0 && !published.IsZero() {
		now := time.Now()
		if p.Now != nil {
			now = p.Now()
		}
		if age := now.Sub(published); age < p.MinAge {
			return fmt.Sprintf("published %d days ago; waiting %d days before using a new provider release", int(age/(24*time.Hour)), int(p.MinAge/(24*time.Hour)))
		}
	}
	return ""
}

// NeedsDates reports whether a release of the provider at source can be
// shown to predate the breach only by its publication date: a HashiCorp
// provider the last good table lacks, while the hold is on. Without the
// dates, no release of it may be chosen.
func (p Policy) NeedsDates(source string) bool {
	return !p.Lifted && IsHashiCorp(source) && lastGood[key(source)] == nil
}

// ExistingBound returns the release a constraint written for an existing
// root must not admit anything newer than, for the provider at source whose
// lock file records locked: the newer of the last good release and locked,
// so that terraform init accepts the lock but can't install a held release.
// It is nil when the hold is lifted and for a provider that isn't
// HashiCorp's.
func (p Policy) ExistingBound(source string, locked *version.Version) *version.Version {
	if p.Lifted || !IsHashiCorp(source) {
		return nil
	}
	if last := lastGood[key(source)]; last != nil && (locked == nil || last.GreaterThan(locked)) {
		return last
	}
	return locked
}

// Bounded returns constraint with "<= bound" added, so that a provider held
// at its last release before a breach is not upgraded past it by a later
// terraform init. It is added whatever the constraint says, as no check of
// what the constraint admits finds every range that reaches past bound; one
// that already ends with exactly that bound stays as it is. A nil bound
// leaves constraint as it is.
func Bounded(constraint string, bound *version.Version) string {
	if bound == nil {
		return constraint
	}
	upper := "<=" + bound.String()
	if compact := strings.ReplaceAll(constraint, " ", ""); compact == upper || strings.HasSuffix(compact, ","+upper) {
		return constraint
	}
	return constraint + ", <= " + bound.String()
}
