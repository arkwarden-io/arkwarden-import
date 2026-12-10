// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import "github.com/arkwarden-io/arkwarden-import/internal/harvest"

// kindList is one list of a service that lists several kinds of resource:
// what names the kind for the failure, and list adds what it lists to the
// lister's resources.
type kindList struct {
	what string
	list func() error
}

// listKinds runs every list, each on its own, so that a kind whose list
// fails doesn't leave out the kinds that listed: what the failed list had
// added before it failed is kept as well. The failures, each naming its
// kind, join parts' own, which the caller gathered for the parts of the
// resources it listed, and are returned as a partial error (see
// harvest.Partial), so that what was listed is imported and the listing
// reads as incomplete. When every kind fails the listing has listed
// nothing of its own, and returns as the service's failure, with parts'.
// A failure that says nothing is left out, such as a list the endpoint
// doesn't implement (see awsCodes), is no failure.
//
// A kind that can't be told apart without another, as RDS's subnet groups
// without its clusters, or that is wrong when listed in part, as the
// organization's tree, says so in the lister that runs it: dropping it
// would import what it left out as something else, or leave out all that
// is below it.
func listKinds(parts *harvest.Parts, lists ...kindList) error {
	var kinds harvest.Parts
	for _, l := range lists {
		kinds.Add(awsCodes, l.what, l.list())
	}
	err := kinds.ErrOutOf(len(lists))
	if err == nil || harvest.IsPartial(err) {
		parts.Merge(&kinds)
		return parts.Err()
	}
	return parts.Fail(err)
}
