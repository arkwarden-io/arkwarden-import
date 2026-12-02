// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-exec/tfexec"
	tfjson "github.com/hashicorp/terraform-json"
)

var movedBlock = regexp.MustCompile(`from = (\S+)\n  to   = (.+)\n`)

// moveWorld is the copy of a root the moves are made in, as Terraform
// would plan and apply them: it reads the moved blocks the copy has, and
// plans a move for each, but an update for the resources update says of
// each round of plans, and a create for a resource that is no move's in the
// round of plans up to the round it names.
type moveWorld struct {
	*fakeState
	dir    string
	update func(round int, to string) bool
	// unrelated is the round whose plan also creates a resource
	// that is no move's.
	unrelated int

	plans int
	// applied is what each apply moved, by destination.
	applied map[string]string
	// planned is what each plan moved, by round.
	planned []map[string]string
}

func (w *moveWorld) moves(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(w.dir, SnapshotMovesFile))
	if err != nil {
		t.Fatal(err)
	}
	moves := map[string]string{}
	for _, m := range movedBlock.FindAllStringSubmatch(string(data), -1) {
		moves[m[2]] = m[1]
	}
	return moves
}

func (w *moveWorld) showPlan(t *testing.T) *tfjson.Plan {
	t.Helper()
	w.plans++
	moves := w.moves(t)
	w.planned = append(w.planned, moves)
	p := movePlan(moves)
	for _, rc := range p.ResourceChanges {
		if w.update != nil && w.update(w.plans, rc.Address) {
			rc.Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
		}
	}
	if w.plans == w.unrelated {
		p.ResourceChanges = append(p.ResourceChanges, &tfjson.ResourceChange{
			Address: "aws_s3_bucket.new", Mode: tfjson.ManagedResourceMode,
			Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionCreate}},
		})
	}
	return p
}

type plannedWorld struct {
	*moveWorld
	t *testing.T
}

func (w plannedWorld) ShowPlanFile(context.Context, string, ...tfexec.ShowOption) (*tfjson.Plan, error) {
	return w.showPlan(w.t), nil
}

func (w plannedWorld) Apply(ctx context.Context, opts ...tfexec.ApplyOption) error {
	w.applied = w.moves(w.t)
	return w.fakeState.Apply(ctx, opts...)
}

// reconcileWorld reconciles s, from manyMoves, with a copy that is w, as
// reconcile does with copies, and returns what it kept and the root's
// state commands.
func reconcileWorld(t *testing.T, n int, w *moveWorld, batch bool) (map[string]string, *Snapshot, *fakeState, error) {
	t.Helper()
	s, blocks, _ := manyMoves(t, n)
	w.dir = t.TempDir()
	w.fakeState = &fakeState{}
	copied := plannedWorld{w, t}
	var copies MoveCopier
	if batch {
		copies = func(context.Context) (*MoveCopy, error) {
			return &MoveCopy{Dir: w.dir, Plan: copied, Apply: copied, Resources: []string{"aws_s3_bucket.kept"}, Remove: func() {}}, nil
		}
	}
	root := &fakeState{}
	kept, err := s.reconcile(context.Background(), root, blocks, time.Minute, copies)
	return kept, s, root, err
}

// madeBy returns every move made, by destination: those of the apply and
// the root's state mv commands.
func madeBy(w *moveWorld, root *fakeState) map[string]string {
	made := maps.Clone(w.applied)
	if made == nil {
		made = map[string]string{}
	}
	for _, c := range root.commands {
		if f := strings.Fields(c); f[0] == "mv" {
			made[f[2]] = f[1]
		}
	}
	return made
}

func TestReconcileMovesTheRestAtOnce(t *testing.T) {
	t.Parallel()
	const n = moveAllFrom + 2
	_, _, moves := manyMoves(t, n)
	destinations := slices.Sorted(maps.Keys(moves))
	updates := func(tos ...string) func(int, string) bool {
		return func(_ int, to string) bool { return slices.Contains(tos, to) }
	}

	for name, tc := range map[string]struct {
		world *moveWorld
		// plans and applies are the copy's; commands are the root's state
		// mv commands.
		plans, applies, commands int
	}{
		"nothing but moves": {world: &moveWorld{}, plans: 1, applies: 1},
		"two resources update": {
			world: &moveWorld{update: updates(destinations[3], destinations[7])},
			plans: 2, applies: 1, commands: 2,
		},
		"too many update for a batch": {
			world: &moveWorld{update: updates(destinations[:3]...)},
			plans: 1, commands: n,
		},
		"another resource changes": {
			world: &moveWorld{unrelated: 1},
			plans: 1, commands: n,
		},
		"another resource changes after some leave": {
			world: &moveWorld{update: updates(destinations[0]), unrelated: 2},
			plans: 2, commands: n,
		},
		"a resource that updates in each plan": {
			world: &moveWorld{update: func(round int, to string) bool { return to == destinations[round] }},
			plans: maxMoveRounds, commands: n,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := tc.world
			kept, s, root, err := reconcileWorld(t, n, w, true)
			if err != nil {
				t.Fatal(err)
			}
			if w.plans != tc.plans || w.applies != tc.applies {
				t.Errorf("%d plans and %d applies, want %d and %d", w.plans, w.applies, tc.plans, tc.applies)
			}
			var mvs int
			for _, c := range root.commands {
				if strings.HasPrefix(c, "mv ") {
					mvs++
				}
			}
			if mvs != tc.commands {
				t.Errorf("%d state mv commands %v, want %d", mvs, root.commands, tc.commands)
			}
			// Whatever the way, every resource ends where one at a time
			// puts it, and the snapshot is the same.
			plain := &moveWorld{}
			wantKept, wantSnapshot, wantRoot, err := reconcileWorld(t, n, plain, false)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(kept, wantKept) || !maps.Equal(s.ids, wantSnapshot.ids) {
				t.Errorf("kept %v, snapshot %v; one at a time: %v, %v", kept, s.ids, wantKept, wantSnapshot.ids)
			}
			if got, want := madeBy(w, root), madeBy(plain, wantRoot); !maps.Equal(got, want) || len(got) != n {
				t.Errorf("moved %v, one at a time %v", got, want)
			}
			if !slices.Contains(root.commands, "rm aws_s3_bucket.gone") {
				t.Errorf("the bucket that goes isn't removed: %v", root.commands)
			}
			if w.applies == 0 {
				return
			}
			// The apply makes only what the last plan checked.
			last := w.planned[len(w.planned)-1]
			if !maps.Equal(w.applied, last) {
				t.Errorf("applied %d moves, planned %d", len(w.applied), len(last))
			}
			for _, to := range slices.Sorted(maps.Keys(w.applied)) {
				if w.update != nil && w.update(len(w.planned), to) {
					t.Errorf("%s: moved in the apply, though its plan updates it", to)
				}
			}
		})
	}
}

func TestReconcileBatchSameAsOneAtATime(t *testing.T) {
	t.Parallel()
	const n = 3 * moveAllFrom
	plain := &moveWorld{}
	wantKept, wantSnapshot, wantRoot, err := reconcileWorld(t, n, plain, false)
	if err != nil {
		t.Fatal(err)
	}
	batch := &moveWorld{}
	kept, s, root, err := reconcileWorld(t, n, batch, true)
	if err != nil {
		t.Fatal(err)
	}
	if batch.applies != 1 || len(root.commands) != 1 {
		t.Fatalf("%d applies, root commands %v: want one apply, and the removal", batch.applies, root.commands)
	}
	if !maps.Equal(kept, wantKept) || !maps.Equal(s.ids, wantSnapshot.ids) {
		t.Errorf("the batch kept %v, the one at a time %v", kept, wantKept)
	}
	if got, want := madeBy(batch, root), madeBy(plain, wantRoot); !maps.Equal(got, want) {
		t.Errorf("the batch made %v, the one at a time %v", got, want)
	}
	if len(wantRoot.commands) != n+1 {
		t.Errorf("one at a time: %d commands, want %d", len(wantRoot.commands), n+1)
	}
}

func TestReconcileOverridesTheModules(t *testing.T) {
	t.Parallel()
	const n = moveAllFrom
	w := &moveWorld{}
	s, blocks, _ := manyMoves(t, n)
	w.dir = t.TempDir()
	w.fakeState = &fakeState{}
	module := filepath.Join(w.dir, ".terraform", "modules", "m")
	if err := os.MkdirAll(module, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "main.tf"), []byte("resource \"aws_s3_bucket\" \"main\" {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := `{"Modules":[{"Key":"","Source":"","Dir":"."},{"Key":"m","Source":"x","Dir":".terraform/modules/m"}]}`
	if err := os.WriteFile(filepath.Join(w.dir, ".terraform", "modules", "modules.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	copied := plannedWorld{w, t}
	copies := func(context.Context) (*MoveCopy, error) {
		return &MoveCopy{Dir: w.dir, Plan: copied, Apply: copied, Remove: func() {}}, nil
	}
	if _, err := s.reconcile(context.Background(), &fakeState{}, blocks, time.Minute, copies); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(module, SnapshotOverrideFile))
	if err != nil || !strings.Contains(string(got), "resource \"aws_s3_bucket\" \"main\"") || !strings.Contains(string(got), "ignore_changes = all") {
		t.Errorf("the module's override: %s, %v", got, err)
	}
}

func TestMoreThanMoved(t *testing.T) {
	t.Parallel()
	moves := map[string]string{"m.a.x": "a.x", "m.b.x": "b.x", "m.c.x": "c.x"}
	change := func(address, previous string, action tfjson.Action) *tfjson.ResourceChange {
		return &tfjson.ResourceChange{Address: address, PreviousAddress: previous, Mode: tfjson.ManagedResourceMode, Change: &tfjson.Change{Actions: tfjson.Actions{action}}}
	}
	for name, tc := range map[string]struct {
		edit func(p *tfjson.Plan)
		want []string
	}{
		"only moves": {edit: func(*tfjson.Plan) {}},
		"two updates": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[2].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionDelete, tfjson.ActionCreate}
			},
			want: []string{"m.a.x", "m.c.x"},
		},
		"an import": {
			edit: func(p *tfjson.Plan) { p.ResourceChanges[1].Change.Importing = &tfjson.Importing{ID: "b"} },
			want: []string{"m.b.x"},
		},
		"an update and a create elsewhere": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.ResourceChanges = append(p.ResourceChanges, change("new.x", "", tfjson.ActionCreate))
			},
		},
		"an update and a move no one asked for": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.ResourceChanges = append(p.ResourceChanges, change("y.x", "z.x", tfjson.ActionNoop))
			},
		},
		"an update and a move from elsewhere": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.ResourceChanges[1].PreviousAddress = "z.x"
			},
		},
		"an update and a data source that changes": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.ResourceChanges = append(p.ResourceChanges, &tfjson.ResourceChange{Address: "data.x.y", Mode: tfjson.DataResourceMode, Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionDelete}}})
			},
		},
		"an update and deferred changes": {
			edit: func(p *tfjson.Plan) {
				p.ResourceChanges[0].Change.Actions = tfjson.Actions{tfjson.ActionUpdate}
				p.DeferredChanges = []*tfjson.DeferredResourceChange{{}}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := movePlan(moves)
			tc.edit(p)
			if got := MoreThanMoved(p, moves); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if got := MoreThanMoved(nil, moves); got != nil {
		t.Errorf("no plan: %v", got)
	}
}

func TestOverrideModules(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "root")
	write := func(path, content string) {
		t.Helper()
		path = filepath.Join(parent, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("root/.terraform/modules/modules.json", `{"Modules":[
{"Key":"","Source":"","Dir":"."},
{"Key":"role","Source":"registry","Dir":".terraform/modules/role/modules/iam-role"},
{"Key":"again","Source":"registry","Dir":".terraform/modules/role/modules/iam-role"},
{"Key":"nested","Source":"registry","Dir":".terraform/modules/role/modules/iam-role/modules/inner"},
{"Key":"empty","Source":"registry","Dir":".terraform/modules/empty"},
{"Key":"local","Source":"../shared","Dir":"../shared"},
{"Key":"escape","Source":"x","Dir":".terraform/modules/../../../shared"},
{"Key":"absent","Source":"x","Dir":".terraform/modules/absent"}]}`)
	write("root/main.tf", "resource \"aws_s3_bucket\" \"root\" {}\n")
	write("root/.terraform/modules/role/modules/iam-role/main.tf", "resource \"aws_iam_role\" \"this\" {\n  count = 1\n}\ndata \"aws_caller_identity\" \"current\" {}\nresource \"aws_iam_role_policy\" \"inline\" {}\n")
	write("root/.terraform/modules/role/modules/iam-role/more.tf", "resource \"aws_iam_role\" \"this\" {}\n")
	write("root/.terraform/modules/role/modules/iam-role/broken.tf", "resource \"x\" {\n")
	write("root/.terraform/modules/role/modules/iam-role/modules/inner/main.tf", "resource \"aws_sqs_queue\" \"q\" {}\n")
	write("root/.terraform/modules/empty/main.tf", "variable \"a\" {}\n")
	write("shared/main.tf", "resource \"aws_s3_bucket\" \"shared\" {}\n")

	if err := OverrideModules(dir); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join(parent, path, SnapshotOverrideFile))
		if err != nil {
			return ""
		}
		return string(b)
	}
	if got, want := read("root/.terraform/modules/role/modules/iam-role"), string(SnapshotOverride([]string{"aws_iam_role.this", "aws_iam_role_policy.inline"}, nil)); got != want {
		t.Errorf("the module's override:\n%s\nwant:\n%s", got, want)
	}
	if got, want := read("root/.terraform/modules/role/modules/iam-role/modules/inner"), string(SnapshotOverride([]string{"aws_sqs_queue.q"}, nil)); got != want {
		t.Errorf("the nested module's override:\n%s\nwant:\n%s", got, want)
	}
	for _, untouched := range []string{"root", "root/.terraform/modules/empty", "shared"} {
		if got := read(untouched); got != "" {
			t.Errorf("%s has an override:\n%s", untouched, got)
		}
	}

	// No modules at all is no error, and a manifest that doesn't read is.
	if err := OverrideModules(t.TempDir()); err != nil {
		t.Errorf("no modules: %v", err)
	}
	write("root/.terraform/modules/modules.json", "{")
	if err := OverrideModules(dir); err == nil {
		t.Error("a broken manifest passed")
	}
}
