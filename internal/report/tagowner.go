// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

// DefaultOwnerKeys are the tag keys, tried in order, that say who owns a
// resource when --owner-keys names none: Google Cloud labels are
// lowercase, so only the lowercase keys can match there.
var DefaultOwnerKeys = []string{"owner", "Owner", "team", "Team"}

// TagOwner returns who owns a resource, as the first of keys it has a
// non-empty tag (or label) for says, or "" if none does; keys default to
// DefaultOwnerKeys. It reads only the tags the listing returned, so it
// costs no request. It is not what manages the resource (see OwnerOf).
func TagOwner(tags map[string]string, keys []string) string {
	if len(keys) == 0 {
		keys = DefaultOwnerKeys
	}
	for _, key := range keys {
		if value := tags[key]; value != "" {
			return value
		}
	}
	return ""
}
