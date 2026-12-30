// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"cmp"
	"slices"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
)

// publicCheckLabel is on every resource of an OCSF inventory of a run that
// checked public access (--check-public-access), whether or not its type is
// one the check reads: it tells "not checked" from "nothing to say", and
// versions what the answers mean.
const publicCheckLabel = "public_check:1"

// publicAccess is what the files of exposure.Dir say, by resource.
type publicAccess struct {
	checked bool
	records map[entryKey]exposure.Record
}

// answerRank says which of two answers for one resource stands.
var answerRank = []string{"no", "unknown", "yes"}

// readPublicAccess reads the answers in the output directory out.
func readPublicAccess(out string) (publicAccess, error) {
	files, err := exposure.ReadDir(out)
	if err != nil {
		return publicAccess{}, err
	}
	p := publicAccess{checked: len(files) > 0, records: map[entryKey]exposure.Record{}}
	for _, f := range files {
		for _, r := range f.Records {
			k := entryKey{f.Scope, r.Type, r.ID}
			old, ok := p.records[k]
			if !ok || cmp.Compare(slices.Index(answerRank, r.Public), slices.Index(answerRank, old.Public)) > 0 {
				p.records[k] = r
			}
		}
	}
	return p, nil
}

// labels are what the export says of e's public access.
func (p publicAccess) labels(e *entry) []string {
	if !p.checked {
		return nil
	}
	return append([]string{publicCheckLabel}, p.records[entryKey{e.scope, e.typ, e.id}].Labels()...)
}
