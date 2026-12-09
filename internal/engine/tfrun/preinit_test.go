// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
)

// rootInit is an Initer in a directory that records whether the pre-init
// step ran before its init.
type rootInit struct {
	dir   string
	calls *[]string
}

func (r rootInit) WorkingDir() string { return r.dir }

func (r rootInit) Init(context.Context, ...tfexec.InitOption) error {
	*r.calls = append(*r.calls, "init")
	return nil
}

// withPreInit registers fn as the pre-init step for a test, which can't
// run in parallel.
func withPreInit(t *testing.T, fn func(ctx context.Context, dir string) (func(), error)) {
	t.Helper()
	old := preInit
	t.Cleanup(func() { preInit = old })
	preInit = fn
}

// Every init runs the pre-init step, which bounds the HashiCorp provider
// requirements of the root for the init, first, under the hold, and releases
// them after it: an init that
// can't be bounded doesn't run, and no step registered is no init.
func TestInitBoundsBeforeInit(t *testing.T) {
	boom := errors.New("can't be bounded")
	for name, tc := range map[string]struct {
		dir     string
		policy  holdlist.Policy
		step    func(*[]string) func(context.Context, string) (func(), error) // nil: none registered
		want    []string
		wantErr string
	}{
		"before init": {"/root", holdlist.Default(), func(c *[]string) func(context.Context, string) (func(), error) {
			return func(_ context.Context, dir string) (func(), error) {
				*c = append(*c, "bound "+dir)
				return func() { *c = append(*c, "released") }, nil
			}
		}, []string{"bound /root", "init", "released"}, ""},
		"it fails": {"/root", holdlist.Default(), func(*[]string) func(context.Context, string) (func(), error) {
			return func(context.Context, string) (func(), error) { return nil, boom }
		}, nil, "can't be bounded"},
		"hold lifted": {"/root", holdlist.Policy{Lifted: true}, func(c *[]string) func(context.Context, string) (func(), error) {
			return func(_ context.Context, dir string) (func(), error) {
				*c = append(*c, "bound "+dir)
				return func() { *c = append(*c, "released") }, nil
			}
		}, []string{"init"}, ""},
		"no directory": {"", holdlist.Default(), func(c *[]string) func(context.Context, string) (func(), error) {
			return func(_ context.Context, dir string) (func(), error) {
				*c = append(*c, "bound "+dir)
				return func() { *c = append(*c, "released") }, nil
			}
		}, []string{"init"}, ""},
		"no step registered": {"/root", holdlist.Default(), nil, nil, "no step is registered"},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			var step func(context.Context, string) (func(), error)
			if tc.step != nil {
				step = tc.step(&calls)
			}
			withPreInit(t, step)
			err := Init(holdlist.WithPolicy(t.Context(), tc.policy), rootInit{tc.dir, &calls})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want one with %q", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if strings.Join(calls, ",") != strings.Join(tc.want, ",") {
				t.Errorf("calls %v, want %v", calls, tc.want)
			}
		})
	}
}

// Init is the one way a terraform or tofu init runs: no code of the
// engine or the importer calls a Terraform's Init except through it, but
// in the wrappers' own Init methods, which pass one on. A new call that
// skipped it would skip the bound too.
func TestNoInitButThroughInit(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Name.Name == "Init" {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Init" {
					return true
				}
				// A provider's Init (harvest.Provider) is not a Terraform's.
				if pkg, ok := sel.X.(*ast.Ident); ok && (pkg.Name == "tfrun" || pkg.Name == "provider") {
					return true
				}
				t.Errorf("%s: %s calls Init directly, not through tfrun.Init", fset.Position(call.Pos()), fn.Name.Name)
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
