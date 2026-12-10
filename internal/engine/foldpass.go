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
	run := &foldRun{t: t}
	return &tidyEdit{edit: run.edit, review: run.review, finish: run.finish}, nil
}

// foldRun is the state foldForEach's edit, review and finish share: the
// last result of folding, and whether any group was folded in any attempt.
type foldRun struct {
	t     *tidying
	last  *fold.Result
	tried bool
}

// edit folds the configuration's files, leaving out the resources a
// previous attempt's plan changed for, and writes them.
func (f *foldRun) edit(a *tidyAttempt) (edited, error) {
	cfg, err := f.t.ws.ConfigFiles()
	if err != nil {
		return edited{}, err
	}
	files := map[string][]byte{}
	for _, c := range cfg {
		files[filepath.Base(c.Path)] = c.Src
	}
	skip := map[string]string{}
	for address, n := range a.skip {
		if n > 0 {
			skip[address] = "its plan changes when it is folded"
		}
	}
	res, err := fold.Files(files, fold.Options{Partition: f.t.r.Files, NoMoves: true, Skip: skip})
	if err != nil {
		// The configuration is as it was; folding is only a nicety.
		f.last = &fold.Result{Notes: []string{"nothing was folded: " + err.Error()}}
		return edited{}, nil //nolint:nilerr // folding is optional: the files stay as they are, and the warnings say why
	}
	f.last = res
	f.tried = f.tried || len(res.Groups) > 0
	for name, content := range res.Files {
		f.t.ws.Write(name, content)
	}
	made := edited{resources: map[string]bool{}}
	for _, g := range res.Groups {
		for _, k := range g.Keys {
			made.resources[g.Type+"."+k] = true
		}
	}
	return made, nil
}

// review accepts the folding if the plan shows the same changes, and
// otherwise retries without the groups it blames, or rejects it.
func (f *foldRun) review(a *tidyAttempt, r tidyReview) (tidyDecision, error) {
	if f.last == nil || r.verdict.Failed || len(r.verdict.Changed) > 0 {
		return tidyDecision{outcome: tidyReject}, nil
	}
	blamed := f.blamed(r)
	if len(blamed) == 0 {
		if !r.verdict.Totals {
			return tidyDecision{outcome: tidyReject}, nil
		}
		return tidyDecision{outcome: tidyAccept}, nil
	}
	if a.last() {
		return tidyDecision{outcome: tidyReject}, nil
	}
	f.skipBlamed(a, blamed)
	return tidyDecision{outcome: tidyRetry}, nil
}

// blamed returns the resources, by their address before folding, whose
// plan changes at their folded address.
func (f *foldRun) blamed(r tidyReview) map[string]bool {
	blamed := map[string]bool{}
	origin := foldedFrom(f.last.Groups)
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
	return blamed
}

// skipBlamed has the next attempt leave out the groups of the blamed
// resources: what changes with a group folded stays as it is, all of its
// resources.
func (f *foldRun) skipBlamed(a *tidyAttempt, blamed map[string]bool) {
	for from := range blamed {
		typ, _, _ := strings.Cut(from, ".")
		for _, g := range f.last.Groups {
			if g.Type == typ && slices.Contains(g.Keys, strings.TrimPrefix(from, typ+".")) {
				for _, k := range g.Keys {
					a.skip[typ+"."+k]++
				}
			}
		}
	}
}

// finish records the warnings of the folding once the attempts are over.
func (f *foldRun) finish(kept bool) error {
	if f.last == nil {
		return nil
	}
	for _, n := range f.last.Notes {
		f.t.folds.lines = append(f.t.folds.lines, foldMark+n)
	}
	switch {
	case kept:
		for _, l := range f.last.Summary() {
			f.t.folds.lines = append(f.t.folds.lines, foldMark+l)
		}
		f.t.r.Folded = f.last.Groups
	case f.tried:
		f.t.folds.lines = append(f.t.folds.lines, foldMark+"the plan changed with the resources folded, so none was")
	}
	return nil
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
