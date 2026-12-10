// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// trial is a cluster an adapter mapped, written as a module call to try.
type trial struct {
	adapter *adapters.Adapter
	name    string
	cluster adapters.Cluster
	call    *adapters.Call
	// literals are the values of the members' attributes the module has no
	// output for, which references to them become, by reference, as
	// aws_sqs_queue.jobs.name: a module call matters more than they do.
	literals map[string]string
	// rejected is why the plan didn't accept the call.
	rejected string
	// provider, if set, is the provider configuration all the members use,
	// such as aws.without_default_tags, which the call passes the module.
	provider hclwrite.Tokens
}

func (t *trial) members() []string {
	addresses := []string{t.cluster.Anchor.Address()}
	for _, m := range t.cluster.Members {
		addresses = append(addresses, m.Address())
	}
	return addresses
}

// moduleAddress is where a member lands, as Terraform names it in plans.
func (t *trial) moduleAddress(member string) string {
	return "module." + t.name + "." + t.call.Addresses[member]
}

// synthesize is the pass that moves clusters of resources into calls of
// curated modules: for each anchor resource, the first adapter that maps its
// cluster. Its edit writes the calls, installs the modules and plans, and
// its review takes back the calls whose resources would plan differently than
// the baseline has them (see Baseline.Tolerates), until the plan matches; when
// the plan fails in a way it can't pin on a call, it plans half of the calls
// at a time to find the calls that fail. A module may set the arguments the
// baseline's state-only rules name, which import can't (see StateOnly). Calls
// are named other than the names the run takes.
// The imported values, by address, are t.values: references to what a call
// takes and has no output for become the values again (see trial.literals).
// It leaves the clusters it didn't move, with why, in t.declined, and the
// lengths of the list outputs of the calls it kept in t.lists (see
// outputLists); the pass rebases onto the plan with the calls it kept, for the
// passes after to compare with. It returns no edit where the run has no
// adapters or they map no cluster.
func (t *tidying) synthesize() (*tidyEdit, error) {
	opts := t.r.Opts
	if len(opts.Adapters) == 0 {
		return nil, nil
	}
	trials, declined, err := mapClusters(t.ws, opts.Adapters, t.r.Taken, t.values)
	if err != nil || len(trials) == 0 {
		t.declined = declined
		return nil, err
	}
	run := &synthesisRun{t: t, trials: trials, declined: declined}
	return &tidyEdit{edit: run.edit, review: run.review, finish: run.finish}, nil
}

// synthesisRun is the state synthesize's edit, review and finish share.
type synthesisRun struct {
	t *tidying
	// trials are the calls mapped, and declined the clusters that were not.
	trials   []*trial
	declined []ModuleCall
	// written are the calls the root has now. kept are the calls a plan
	// accepted together, and keptPlan is that plan.
	written, kept []*trial
	keptPlan      shownPlan
	// pending are the groups of calls still to plan with kept, in turn. A
	// group whose failure the plan can't pin on one of its calls is halved
	// and its halves are planned in turn, the other held back meanwhile,
	// until only the calls that fail are declined: one plan when the calls
	// plan clean, and a plan or two for each halving for each call that
	// doesn't. Every plan keeps a group, declines a call or halves a group,
	// so the rounds end.
	pending         []*callGroup
	passed, current *callGroup
	// tried are the calls the current plan has.
	tried []*trial
}

// write writes the calls ts to the root.
func (s *synthesisRun) write(ts []*trial) error {
	opts := s.t.r.Opts
	return writeCalls(s.t.ctx, s.t.ws, ts, opts.ModuleProviders, opts.DefaultTags)
}

// split halves a group whose calls fail for reason, or declines its call.
func (s *synthesisRun) split(g *callGroup, reason string) {
	if len(g.trials) == 1 {
		rejectTrials(reason, g.trials...)
		return
	}
	first := &callGroup{trials: g.trials[:len(g.trials)/2]}
	second := &callGroup{trials: g.trials[len(g.trials)/2:], fails: reason, failsAfter: first}
	s.pending = append([]*callGroup{first, second}, s.pending...)
}

// next returns the calls to plan next: the next group's, with what is
// kept. A group known to fail with what is kept (see callGroup) is
// halved, or declined, without planning it again. It returns none when
// no group is left.
func (s *synthesisRun) next() []*trial {
	for len(s.pending) > 0 {
		g := s.pending[0]
		s.pending = s.pending[1:]
		g.trials = activeTrials(g.trials)
		if len(g.trials) == 0 {
			continue
		}
		if g.failsAfter == nil || g.failsAfter != s.passed {
			s.current = g
			return inOrder(s.trials, s.kept, g.trials)
		}
		s.split(g, g.fails)
	}
	return nil
}

// edit writes the calls to plan: all of them in the first round, and
// the next group's with what is kept after.
func (s *synthesisRun) edit(a *tidyAttempt) (edited, error) {
	if a.round > 0 {
		// The files are as the pass began.
		s.written = s.tried
		return edited{other: true}, s.write(s.tried)
	}
	if err := s.write(s.trials); err != nil {
		return edited{}, err
	}
	s.written = s.trials
	if err := tfrun.Init(s.t.ctx, s.t.tf); err != nil {
		// Typically: the registry can't be reached.
		rejectTrials(fmt.Sprintf("terraform init: %v", err), s.trials...)
	}
	s.pending = []*callGroup{{trials: activeTrials(s.trials)}}
	if s.tried = s.next(); s.tried == nil {
		return edited{}, a.restore()
	}
	if !slices.Equal(s.tried, s.written) {
		if err := a.restore(); err != nil {
			return edited{}, err
		}
		s.written = s.tried
		if err := s.write(s.tried); err != nil {
			return edited{}, err
		}
	}
	return edited{other: true}, nil
}

// review keeps the calls the plan accepts, and queues the calls to plan
// next when it doesn't; once none is left, it accepts the plan of the
// calls it kept.
func (s *synthesisRun) review(a *tidyAttempt, r tidyReview) (tidyDecision, error) {
	s.absorb(r)
	if s.tried = s.next(); s.tried != nil {
		return tidyDecision{outcome: tidyRetry}, nil
	}
	if len(s.kept) == 0 {
		return tidyDecision{outcome: tidyReject}, nil
	}
	// The last plan may have tried calls declined since: the root has
	// the calls the plan of kept accepted, which planning again would
	// show.
	if !slices.Equal(s.kept, s.written) {
		if err := a.restore(); err != nil {
			return tidyDecision{}, err
		}
		if err := s.write(s.kept); err != nil {
			return tidyDecision{}, err
		}
	}
	if err := pinModuleProviders(s.t.ctx, s.t.ws, s.t.r.Opts.ModuleProviders); err != nil {
		return tidyDecision{}, err
	}
	return tidyDecision{outcome: tidyAccept, plan: &s.keptPlan}, nil
}

// absorb takes in the plan of the calls tried: it keeps them if it
// accepts them, and otherwise queues the groups to plan next.
func (s *synthesisRun) absorb(r tidyReview) {
	ok, why := judge(s.tried, r.plan, r.diags, r.baseline)
	switch {
	case ok:
		s.kept, s.keptPlan, s.passed = s.tried, r.plan, s.current
	case len(activeTrials(s.tried)) < len(s.tried):
		// The plan took calls back: what is left plans again, with
		// the group if the plan took back one of kept.
		retry := &callGroup{trials: s.current.trials}
		if len(activeTrials(s.kept)) < len(s.kept) {
			retry.trials, s.kept = s.tried, nil
		}
		s.pending = append([]*callGroup{retry}, s.pending...)
	case why == "":
		// Nothing to take back (the plan reported neither errors
		// nor a result): planning again would show the same.
		rejectTrials("the plan reported no result", s.current.trials...)
		for _, held := range s.pending {
			rejectTrials("the plan reported no result", held.trials...)
		}
		s.pending = nil
	default:
		s.split(s.current, why)
	}
}

// finish records the clusters declined and the lengths of the list
// outputs of the calls kept.
func (s *synthesisRun) finish(bool) error {
	s.t.declined = slices.Concat(s.declined, rejections(s.trials))
	if len(s.kept) > 0 {
		s.t.lists = outputLists(s.kept)
	}
	return nil
}

// callGroup is calls synthesize plans together with the calls it kept.
type callGroup struct {
	trials []*trial
	// fails, if set, is why the plan failed with this group and the group
	// failsAfter together, the halves of a group. When the next plan keeps
	// failsAfter whole, what is kept with this group is what failed.
	fails      string
	failsAfter *callGroup
}

// inOrder returns the trials of trials in any of sets, in their order in
// trials, as the root calls them.
func inOrder(trials []*trial, sets ...[]*trial) []*trial {
	in := map[*trial]bool{}
	for _, set := range sets {
		for _, t := range set {
			in[t] = true
		}
	}
	var ordered []*trial
	for _, t := range trials {
		if in[t] {
			ordered = append(ordered, t)
		}
	}
	return ordered
}

func activeTrials(trials []*trial) []*trial {
	var active []*trial
	for _, t := range trials {
		if t.rejected == "" {
			active = append(active, t)
		}
	}
	return active
}

// judge rejects the trials the plan shows a problem with, and reports
// whether there was none: the plan has no errors, every member plans as
// it did in the root, or only also updates arguments baseline's state-only
// rules name for its type (see StateOnly), the modules create nothing else,
// and the totals match baseline, with those updates and the imports the
// calls add. A resource outside the modules is judged by the totals alone.
// When the plan fails with nothing to tell the calls apart by, an error
// about none of them or totals that don't match, it also returns why, and
// rejects none for it: the caller plans them apart.
func judge(active []*trial, plan shownPlan, diags []tfjson.Diagnostic, baseline Baseline) (bool, string) {
	p, summary := plan.plan, plan.summary
	if len(diags) > 0 || p == nil {
		unattributed := ""
		for _, d := range diags {
			t := trialOf(active, d)
			if t == nil {
				if unattributed == "" {
					unattributed = "plan error: " + tfrun.DiagnosticMessage(d)
				}
				continue
			}
			if t.rejected == "" {
				t.rejected = "plan error: " + tfrun.DiagnosticMessage(d)
			}
		}
		return false, unattributed
	}
	ok := true
	imports, updates := 0, 0
	for _, t := range active {
		imports += len(t.call.Imports)
	}
	for _, rc := range p.ResourceChanges {
		if rc.Mode != tfjson.ManagedResourceMode || rc.Change == nil {
			continue
		}
		for _, t := range active {
			if !strings.HasPrefix(rc.Address, "module."+t.name+".") {
				continue
			}
			member := ""
			for _, m := range t.members() {
				if t.moduleAddress(m) == rc.Address {
					member = m
				}
			}
			switch member {
			case "":
				if !rc.Change.Actions.NoOp() && !rc.Change.Actions.Read() {
					t.rejected = fmt.Sprintf("the module would also %s %s", strings.Join(tfrun.ActionNames(rc.Change.Actions), " and "), strings.TrimPrefix(rc.Address, "module."+t.name+"."))
					ok = false
				}
			default:
				tolerated, update := baseline.Tolerates(rc, member, StateOnly)
				if !tolerated {
					t.rejected = fmt.Sprintf("%s would plan differently: %s instead of %s", member, describeSignature(tfrun.ChangeSignature(rc)), describeSignature(baseline.Planned(member)))
					ok = false
				}
				if update {
					updates++
				}
			}
		}
	}
	if ok && (summary == nil || *summary != baseline.Expected(imports, updates)) {
		// A change outside the modules: nothing to tell the calls apart by.
		return false, "the plan changed outside the module calls"
	}
	return ok, ""
}

// trialOf returns the trial a diagnostic is about, or nil.
func trialOf(active []*trial, d tfjson.Diagnostic) *trial {
	for _, t := range active {
		prefix := "module." + t.name
		if strings.HasPrefix(d.Address, prefix+".") || d.Address == prefix {
			return t
		}
		if d.Range != nil {
			file := filepath.ToSlash(d.Range.Filename)
			if strings.Contains(file, ".terraform/modules/"+t.name+"/") {
				return t
			}
		}
		if strings.Contains(d.Summary+" "+d.Detail, prefix+".") || strings.Contains(d.Summary+" "+d.Detail, prefix+"\"") {
			return t
		}
	}
	return nil
}

func describeSignature(s string) string {
	actions, attributes, _ := strings.Cut(s, ":")
	if actions == "" {
		return "nothing"
	}
	if attributes == "" {
		return actions
	}
	return actions + " (" + attributes + ")"
}

// rejectTrials declines the calls of ts that aren't declined yet, for reason.
func rejectTrials(reason string, ts ...*trial) {
	for _, t := range ts {
		if t.rejected == "" {
			t.rejected = reason
		}
	}
}

// rejections lists the trials the plan rejected.
func rejections(trials []*trial) []ModuleCall {
	var calls []ModuleCall
	for _, t := range trials {
		if t.rejected == "" {
			continue
		}
		calls = append(calls, ModuleCall{Source: t.adapter.Source, Version: t.adapter.Version, Resources: t.members(), Declined: t.rejected})
	}
	return calls
}
