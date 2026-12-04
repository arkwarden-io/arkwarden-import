// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/fold"
)

// foldWarnings are what Options.FoldForEach did and left, as the warnings
// of the root, in order.
type foldWarnings struct {
	lines []string
}

// foldMark starts each of the warnings.
const foldMark = "for_each fold: "

// foldForEach is the pass that folds the resources of one type, in one file,
// whose blocks differ only in literal values into one resource with a
// for_each (see fold.Files). Its import blocks follow the resources to
// their new addresses, and the moved blocks that make a root's state follow
// them are those of a root generated again (see moves). The plan must show the
// same changes, each now at its address with the key: a group a plan
// changes anything for is left out, and edited again without it, and if none
// is left, the root stays as it was.
func (t *tidying) foldForEach() (*tidyEdit, error) {
	if !t.r.Opts.FoldForEach {
		return nil, nil
	}
	var last *fold.Result
	tried := false
	edit := func(a *tidyAttempt) (edited, error) {
		cfg, err := t.ws.ConfigFiles()
		if err != nil {
			return edited{}, err
		}
		files := map[string][]byte{}
		for _, f := range cfg {
			files[filepath.Base(f.Path)] = f.Src
		}
		skip := map[string]string{}
		for address, n := range a.skip {
			if n > 0 {
				skip[address] = "its plan changes when it is folded"
			}
		}
		res, err := fold.Files(files, fold.Options{Partition: t.r.Files, NoMoves: true, Skip: skip})
		if err != nil {
			// The configuration is as it was; folding is only a nicety.
			last = &fold.Result{Notes: []string{"nothing was folded: " + err.Error()}}
			return edited{}, nil //nolint:nilerr // folding is optional: the files stay as they are, and the warnings say why
		}
		last = res
		tried = tried || len(res.Groups) > 0
		for name, content := range res.Files {
			t.ws.Write(name, content)
		}
		made := edited{resources: map[string]bool{}}
		for _, g := range res.Groups {
			for _, k := range g.Keys {
				made.resources[g.Type+"."+k] = true
			}
		}
		return made, nil
	}
	review := func(a *tidyAttempt, r tidyReview) (tidyDecision, error) {
		if last == nil || r.verdict.Failed || len(r.verdict.Changed) > 0 {
			return tidyDecision{outcome: tidyReject}, nil
		}
		blamed := map[string]bool{}
		origin := foldedFrom(last.Groups)
		for _, rc := range r.plan.plan.ResourceChanges {
			if rc.Mode != tfjson.ManagedResourceMode || rc.Change == nil {
				continue
			}
			from, ok := origin[rc.Address]
			if !ok {
				continue
			}
			if tolerated, _ := r.baseline.Tolerates(rc, from, Exact); !tolerated {
				blamed[from] = true
			}
		}
		if len(blamed) == 0 {
			if !r.verdict.Totals {
				return tidyDecision{outcome: tidyReject}, nil
			}
			return tidyDecision{outcome: tidyAccept}, nil
		}
		if a.last() {
			return tidyDecision{outcome: tidyReject}, nil
		}
		// What changes with a group folded stays as it is: all of its
		// resources, which the next edit leaves out.
		for from := range blamed {
			typ, _, _ := strings.Cut(from, ".")
			for _, g := range last.Groups {
				if g.Type == typ && slices.Contains(g.Keys, strings.TrimPrefix(from, typ+".")) {
					for _, k := range g.Keys {
						a.skip[typ+"."+k]++
					}
				}
			}
		}
		return tidyDecision{outcome: tidyRetry}, nil
	}
	return &tidyEdit{edit: edit, review: review, finish: func(kept bool) error {
		if last == nil {
			return nil
		}
		for _, n := range last.Notes {
			t.folds.lines = append(t.folds.lines, foldMark+n)
		}
		switch {
		case kept:
			for _, l := range last.Summary() {
				t.folds.lines = append(t.folds.lines, foldMark+l)
			}
			t.r.Folded = last.Groups
		case tried:
			t.folds.lines = append(t.folds.lines, foldMark+"the plan changed with the resources folded, so none was")
		}
		return nil
	}}, nil
}

// foldedFrom returns the resource each instance of a folded group is, by
// the instance's address in a plan: aws_sqs_queue.queues["a"] is
// aws_sqs_queue.a.
func foldedFrom(groups []fold.Group) map[string]string {
	from := map[string]string{}
	for _, g := range groups {
		for _, k := range g.Keys {
			from[fmt.Sprintf("%s[%q]", g.Address(), k)] = g.Type + "." + k
		}
	}
	return from
}
