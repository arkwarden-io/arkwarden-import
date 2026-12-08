// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package match

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/go-version"
)

// bounds reads a Terraform version constraint of the forms a root
// requires Terraform with, ">= 1.5", ">= 1.5, < 2.0" or "~> 1.9", as the
// range it allows. upper is nil for a constraint with no upper bound. It
// fails for any other form, such as an exact version or one that excludes
// a release.
func bounds(constraint string) (lower, upper *version.Version, err error) {
	for _, part := range strings.Split(constraint, ",") {
		part = strings.TrimSpace(part)
		op, rest := "", part
		for _, candidate := range []string{">=", "~>", "<="} {
			if strings.HasPrefix(part, candidate) {
				op, rest = candidate, strings.TrimSpace(strings.TrimPrefix(part, candidate))
				break
			}
		}
		if op == "" && strings.HasPrefix(part, "<") {
			op, rest = "<", strings.TrimSpace(strings.TrimPrefix(part, "<"))
		}
		if op == "" || op == "<=" {
			return nil, nil, fmt.Errorf("%q has a part other than >=, ~> or <", constraint)
		}
		v, err := version.NewVersion(rest)
		if err != nil {
			return nil, nil, fmt.Errorf("%q: %w", constraint, err)
		}
		switch op {
		case ">=":
			if lower == nil || v.GreaterThan(lower) {
				lower = v
			}
		case "<":
			if upper == nil || v.LessThan(upper) {
				upper = v
			}
		case "~>":
			segments := strings.Count(rest, ".") + 1
			if segments < 2 {
				return nil, nil, fmt.Errorf("%q: ~> needs a minor version", constraint)
			}
			s := v.Segments()
			next := version.Must(version.NewVersion(fmt.Sprintf("%d.0", s[0]+1)))
			if segments > 2 {
				next = version.Must(version.NewVersion(fmt.Sprintf("%d.%d.0", s[0], s[1]+1)))
			}
			if lower == nil || v.GreaterThan(lower) {
				lower = v
			}
			if upper == nil || next.LessThan(upper) {
				upper = next
			}
		}
	}
	if lower == nil {
		return nil, nil, errors.New("it has no lower bound")
	}
	return lower, upper, nil
}

// short writes v as major.minor, with the patch only if it isn't 0.
func short(v *version.Version) string {
	s := v.Segments()
	if s[2] == 0 {
		return fmt.Sprintf("%d.%d", s[0], s[1])
	}
	return fmt.Sprintf("%d.%d.%d", s[0], s[1], s[2])
}

// RequiredVersion returns the range of Terraform releases the repository's
// roots require, as a lower and an upper bound, to write as the
// required_version of the generated roots: the roots' lower bound, which
// the importer raises to what the configuration needs where that is later,
// and the upper bound they have, or, for one that has none, its own, the
// next major release, which the output standard asks for. It matches only
// what the Terraform or OpenTofu binary in use (engine) satisfies, and
// where all the roots that set one agree. minimum is the oldest release the
// importer's configuration works with, ourBound what it would require
// without a match.
func (m *Match) RequiredVersion(engine, minimum *version.Version, ourBound string) (lower, upper *version.Version, ok bool) {
	if m == nil {
		return nil, nil, false
	}
	if len(m.required) == 0 {
		m.record(AspectRequiredVersion, false, "no root of the repository sets required_version; kept %s", ourBound)
		return nil, nil, false
	}
	c, agreed := m.required.majority()
	if !agreed {
		m.record(AspectRequiredVersion, false, "the repository's roots require Terraform at %s: no one constraint; kept %s", m.required.list(), ourBound)
		return nil, nil, false
	}
	lower, upper, err := bounds(c)
	if err != nil {
		m.record(AspectRequiredVersion, false, "the repository's required_version %q isn't one the importer follows (%v); kept %s", c, err, ourBound)
		return nil, nil, false
	}
	if upper == nil {
		upper = version.Must(version.NewVersion(fmt.Sprintf("%d.0", lower.Segments()[0]+1)))
	}
	if !upper.GreaterThan(minimum) {
		m.record(AspectRequiredVersion, false, "the repository's required_version %q allows nothing the generated configuration works with (%s or later); kept %s", c, short(minimum), ourBound)
		return nil, nil, false
	}
	if engine != nil && (engine.LessThan(lower) || !engine.LessThan(upper)) {
		m.record(AspectRequiredVersion, false, "the repository's required_version %q excludes %s, the release in use, which plans the roots; kept %s", c, engine.Original(), ourBound)
		return nil, nil, false
	}
	floor := lower
	if minimum.GreaterThan(lower) {
		floor = minimum
	}
	m.record(AspectRequiredVersion, true, "required_version >= %s, < %s, from the repository's %q; the lower bound rises to the release the configuration needs, where that is later", short(floor), short(upper), c)
	return lower, upper, true
}

// Provider returns the version constraint the repository's roots require
// the provider at source with, to write in place of ours, where it is one
// the output standard allows (pinned with ~>), admits the release the
// roots are generated for (chosen), and the importer holds nothing back
// from it (held: by a cap, or by a module that accepts only older
// releases, which a wider constraint would let the first terraform init
// pass). The release in the dependency lock file stays the one
// generated for.
func (m *Match) Provider(source string, chosen *version.Version, held bool, ours string) (string, bool) {
	if m == nil {
		return "", false
	}
	source = normaliseSource(source)
	have, ok := m.providers[source]
	if !ok {
		m.record(AspectProvider, false, "no root of the repository requires %s at a version; kept %s", source, ours)
		return "", false
	}
	c, agreed := have.majority()
	switch {
	case !agreed:
		m.record(AspectProvider, false, "the repository's roots require %s at %s: no one constraint; kept %s", source, have.list(), ours)
		return "", false
	case held:
		m.record(AspectProvider, false, "the repository requires %s at %q; kept %s, as the importer holds the provider below its newest release and the constraint would let the first terraform init install it (see the report's provider note)", source, c, ours)
		return "", false
	case !strings.HasPrefix(c, "~>"):
		m.record(AspectProvider, false, "the repository requires %s at %q; generated roots pin a provider with ~> (the output standard), so kept %s", source, c, ours)
		return "", false
	}
	cs, err := version.NewConstraint(c)
	if err != nil {
		m.record(AspectProvider, false, "the repository requires %s at %q, which isn't a constraint the importer reads; kept %s", source, c, ours)
		return "", false
	}
	if !cs.Check(chosen) {
		m.record(AspectProvider, false, "the repository requires %s at %q, which excludes %s, the release the roots are generated for; kept %s", source, c, chosen.Original(), ours)
		return "", false
	}
	m.record(AspectProvider, true, "%s at %q, as the repository requires it (the roots are generated for %s, which the dependency lock file pins; the importer would write %s)", source, c, chosen.Original(), ours)
	return c, true
}

// Module returns the version of the registry module at source to call, an
// exact release from releases (newest first) within the constraint the
// repository's roots call it with, where that isn't the tested version
// the importer would call, which is kept when it is within it. A version
// the adapter isn't tested with runs in the plan, so it is called only
// where the command allows untested modules (untested: --modules
// latest-untested); otherwise the finding says so. It returns false to
// leave the tested one.
func (m *Match) Module(source, tested string, releases []*version.Version, untested bool) (string, bool) {
	if m == nil {
		return "", false
	}
	have, ok := m.modules[source]
	if !ok {
		return "", false
	}
	c, agreed := have.majority()
	switch {
	case !agreed:
		m.record(AspectModule, false, "the repository calls %s at %s: no one version; kept %s, the version the module's adapter is tested with", source, have.list(), tested)
		return "", false
	case c == "":
		m.record(AspectModule, false, "the repository's call of %s sets no version; kept %s, the version the module's adapter is tested with", source, tested)
		return "", false
	}
	cs, err := version.NewConstraint(c)
	if err != nil {
		m.record(AspectModule, false, "the repository calls %s at %q, which isn't a version constraint the importer reads; kept %s", source, c, tested)
		return "", false
	}
	if t, err := version.NewVersion(tested); err == nil && cs.Check(t) {
		m.record(AspectModule, true, "%s at %s, within the repository's %q", source, tested, c)
		return "", false
	}
	for _, r := range releases {
		if r.Prerelease() == "" && cs.Check(r) {
			if !untested {
				m.record(AspectModule, false, "not matched: untested module version, needs --modules latest-untested: the repository calls %s at %q, and the newest release within it is %s, which the module's adapter isn't tested with; kept %s", source, c, r.Original(), tested)
				return "", false
			}
			m.record(AspectModule, true, "%s at %s, the newest release within the repository's %q, instead of %s, the version its adapter is tested with: the plan decides whether the call stays", source, r.Original(), c, tested)
			return r.Original(), true
		}
	}
	m.record(AspectModule, false, "no release of %s is within the repository's %q; kept %s, the version the module's adapter is tested with", source, c, tested)
	return "", false
}
