// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdbound

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/go-version"
)

// constraintVersions returns constraint parsed, and the versions it names.
func constraintVersions(constraint string) (version.Constraints, []*version.Version, error) {
	parsed, err := version.NewConstraint(constraint)
	if err != nil {
		return nil, nil, err
	}
	var named []*version.Version
	for _, part := range strings.Split(constraint, ",") {
		v, err := version.NewVersion(strings.TrimLeft(strings.TrimSpace(part), "=!<>~ "))
		if err != nil {
			return nil, nil, err
		}
		named = append(named, v)
	}
	return parsed, named, nil
}

// justAbove returns a version that is above v and below every release that
// is: v with a patch of its own too far below to be one.
func justAbove(v *version.Version) *version.Version {
	parts := []string{}
	for _, s := range v.Segments64() {
		parts = append(parts, strconv.FormatInt(s, 10))
	}
	return version.Must(version.NewVersion(strings.Join(parts, ".") + ".0.1"))
}

// admits reports whether any of the versions named, just above them, and
// the extremes admits: a range with an end has one inside it that is a
// version it names or just above one, and one without an end is admitted
// by an extreme. keep says which of them count.
func admits(c version.Constraints, named []*version.Version, keep func(*version.Version) bool) bool {
	candidates := []*version.Version{version.Must(version.NewVersion("0.0.0")), version.Must(version.NewVersion("999999.0.0"))}
	for _, v := range slices.Concat(named, candidates[:1]) {
		candidates = append(candidates, v, justAbove(v))
	}
	return slices.ContainsFunc(candidates, func(v *version.Version) bool { return keep(v) && c.Check(v) })
}

// tighten returns constraint, a HashiCorp provider's, held at bound: as it
// is where it admits no release above bound, such as an exact pin at or
// below it, else with the cap added (see holdlist.Bounded). It fails where
// the result admits no version at all, as an exact pin above bound does.
func tighten(constraint string, bound *version.Version, with func(string, *version.Version) string) (string, error) {
	c, named, err := constraintVersions(constraint)
	if err != nil {
		return "", fmt.Errorf("can't be read as a version constraint: %w", err)
	}
	if !admits(c, append(named, bound), func(v *version.Version) bool { return v.GreaterThan(bound) }) {
		return constraint, nil
	}
	held := with(constraint, bound)
	c, named, err = constraintVersions(held)
	if err != nil {
		return "", err
	}
	if !admits(c, named, func(*version.Version) bool { return true }) {
		return "", fmt.Errorf("admits no release up to %s", bound)
	}
	return held, nil
}
