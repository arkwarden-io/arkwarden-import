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
	"sync/atomic"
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

var current atomic.Pointer[Policy]

// Set makes p the policy of every lookup whose context has none of its
// own: the command line sets it once, at start.
func Set(p Policy) { current.Store(&p) }

// Current returns the policy Set made, or Default.
func Current() Policy {
	if p := current.Load(); p != nil {
		return *p
	}
	return Default()
}

type contextKey struct{}

// WithPolicy returns ctx with p as its policy, for tests.
func WithPolicy(ctx context.Context, p Policy) context.Context {
	return context.WithValue(ctx, contextKey{}, p)
}

// From returns the policy of ctx, or Current.
func From(ctx context.Context) Policy {
	if p, ok := ctx.Value(contextKey{}).(Policy); ok {
		return p
	}
	return Current()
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
		if last := lastGood[key(source)]; last != nil && v.GreaterThan(last) {
			return fmt.Sprintf("newer than %s, the last release before %s", last, Incident)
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

// Bounded returns constraint with "<= bound" added when it admits
// a release newer than bound: a provider held at its last release before
// a breach is then not upgraded past it by a later terraform init. A nil
// bound, a constraint that doesn't parse, and one that stops at or below
// bound already, stay as they are.
func Bounded(constraint string, bound *version.Version) string {
	if bound == nil {
		return constraint
	}
	cs, err := version.NewConstraint(constraint)
	if err != nil {
		return constraint
	}
	s := bound.Segments()
	for len(s) < 3 {
		s = append(s, 0)
	}
	for _, newer := range []string{
		fmt.Sprintf("%d.%d.%d", s[0], s[1], s[2]+1),
		fmt.Sprintf("%d.%d.0", s[0], s[1]+1),
		fmt.Sprintf("%d.0.0", s[0]+1),
	} {
		if cs.Check(version.Must(version.NewVersion(newer))) {
			return constraint + ", <= " + bound.String()
		}
	}
	return constraint
}
