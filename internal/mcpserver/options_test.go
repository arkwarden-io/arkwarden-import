// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// remove_gone deletes blocks from the roots, so it is for an incremental
// import, whose roots are checked and whose user is asked: the user is
// told it removes what is gone, and the command gets --remove-gone.
func TestImportRemoveGone(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	out := generatedOut(t, dir)
	writeTree(t, out, generatedRoot)
	runner := &fakeRunner{}
	var asked string
	session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = req.Params.Message
		return &mcp.ElicitResult{Action: "accept"}, nil
	})
	args := importArgs(selection, out)
	args["incremental"] = true
	args["remove_gone"] = true

	if res, text := call(t, session, "import", args); res.IsError {
		t.Fatalf("result: %s", text)
	}

	if !strings.Contains(asked, "removes from those roots") || !strings.Contains(asked, "destroy = false") {
		t.Errorf("confirmation %q doesn't say the import removes what is gone from the roots", asked)
	}
	if len(runner.runs) != 1 || !slices.Contains(runner.runs[0], "--remove-gone") || !slices.Contains(runner.runs[0], "--incremental") {
		t.Errorf("runs: %v, want --incremental and --remove-gone", runner.runs)
	}
}

// An incremental import that doesn't remove what is gone doesn't tell the
// user it does.
func TestImportIncrementalWithoutRemoveGone(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	out := generatedOut(t, dir)
	writeTree(t, out, generatedRoot)
	runner := &fakeRunner{}
	var asked string
	session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = req.Params.Message
		return &mcp.ElicitResult{Action: "accept"}, nil
	})
	args := importArgs(selection, out)
	args["incremental"] = true

	if res, text := call(t, session, "import", args); res.IsError {
		t.Fatalf("result: %s", text)
	}

	if strings.Contains(asked, "removes from those roots") || slices.Contains(runner.runs[0], "--remove-gone") {
		t.Errorf("asked %q, ran %v: want no removal", asked, runner.runs)
	}
}

// remove_gone without incremental is refused before the user is asked and
// before anything runs, whether the import generates fresh roots, from
// scratch again, or adds to none.
func TestImportRemoveGoneNeedsIncremental(t *testing.T) {
	needProviders(t, "aws")
	for name, extra := range map[string]map[string]any{
		"alone":      nil,
		"regenerate": {"regenerate": true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			selection := filepath.Join(dir, "selection.yaml")
			if err := writeSelection(selection); err != nil {
				t.Fatal(err)
			}
			runner := &fakeRunner{}
			asked := false
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				asked = true
				return &mcp.ElicitResult{Action: "accept"}, nil
			})
			args := importArgs(selection, generatedOut(t, dir))
			args["remove_gone"] = true
			for k, v := range extra {
				args[k] = v
			}

			res, text := call(t, session, "import", args)

			if !res.IsError || !strings.Contains(text, "remove_gone is for incremental") {
				t.Errorf("got %s, want remove_gone refused without incremental", text)
			}
			if asked || len(runner.runs) != 0 || len(runner.checked) != 0 {
				t.Errorf("asked %v, ran %v, checked %v: want none", asked, runner.runs, runner.checked)
			}
		})
	}
}

// A client that can't ask the user, and a user who declines, don't have
// the roots edited: the client gets the command, with --remove-gone, to
// run themselves.
func TestImportRemoveGoneNeedsTheUser(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	out := generatedOut(t, dir)
	writeTree(t, out, generatedRoot)
	args := importArgs(selection, out)
	args["incremental"] = true
	args["remove_gone"] = true
	for name, elicit := range map[string]func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error){
		"a client that can't ask": nil,
		"a user who declines": func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			runner := &fakeRunner{}
			session := connect(t, runner, dir, elicit)

			res, text := call(t, session, "import", args)

			if !res.IsError {
				t.Errorf("got %s, want the import not run", text)
			}
			if elicit == nil && !strings.Contains(text, "--remove-gone") {
				t.Errorf("got %s, want the command to run with --remove-gone", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v, want nothing", runner.runs)
			}
		})
	}
}

// owner_keys is read by discover, whose selection file's rules can select
// by owner, and by import, whose report names the owners: both pass it on
// as one --owner-keys, in order, and need nothing more to do so.
func TestOwnerKeys(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	for tool, args := range map[string]map[string]any{
		"discover": {"provider": "aws", "regions": []string{"eu-west-2"}, "selection": filepath.Join(dir, "discovered.yaml")},
		"import":   importArgs(selection, generatedOut(t, dir)),
	} {
		t.Run(tool, func(t *testing.T) {
			runner := &fakeRunner{}
			session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
				return &mcp.ElicitResult{Action: "accept"}, nil
			})
			args["owner_keys"] = []string{"CostCenter", "team"}

			if res, text := call(t, session, tool, args); res.IsError {
				t.Fatalf("result: %s", text)
			}

			if len(runner.runs) != 1 || !slices.Contains(runner.runs[0], "--owner-keys=CostCenter,team") {
				t.Errorf("runs: %v, want --owner-keys=CostCenter,team", runner.runs)
			}
		})
	}
}

// An owner key with a comma, which the command would take for two, or an
// empty one is refused before anything runs.
func TestOwnerKeysRejected(t *testing.T) {
	needProviders(t, "aws")
	for name, keys := range map[string][]string{
		"a comma": {"team,owner"},
		"empty":   {""},
		"a flag":  {"x\n--out=/elsewhere"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			runner := &fakeRunner{}
			session := connect(t, runner, dir, nil)

			res, text := call(t, session, "discover", map[string]any{"provider": "aws", "regions": []string{"eu-west-2"}, "selection": filepath.Join(dir, "selection.yaml"), "owner_keys": keys})

			if !res.IsError || !strings.Contains(text, "owner_keys") {
				t.Errorf("got %s, want owner_keys refused", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v, want nothing", runner.runs)
			}
		})
	}
}

// with_dependencies only widens the selection from what the listing says,
// so it needs nothing beyond what import has: it is passed on as
// --with-dependencies, and the user is told the import takes in more than
// the selection file includes.
func TestImportWithDependencies(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	var asked string
	session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = req.Params.Message
		return &mcp.ElicitResult{Action: "accept"}, nil
	})
	args := importArgs(selection, generatedOut(t, dir))
	args["with_dependencies"] = true

	if res, text := call(t, session, "import", args); res.IsError {
		t.Fatalf("result: %s", text)
	}

	if len(runner.runs) != 1 || !slices.Contains(runner.runs[0], "--with-dependencies") {
		t.Errorf("runs: %v, want --with-dependencies", runner.runs)
	}
	if !strings.Contains(asked, "refer to") {
		t.Errorf("confirmation %q doesn't say the import takes in what the selection's resources refer to", asked)
	}
}

// Without with_dependencies the command gets no --with-dependencies, and
// the user isn't told it takes more than the selection includes.
func TestImportWithoutDependencies(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	selection := filepath.Join(dir, "selection.yaml")
	if err := writeSelection(selection); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	var asked string
	session := connect(t, runner, dir, func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		asked = req.Params.Message
		return &mcp.ElicitResult{Action: "accept"}, nil
	})

	if res, text := call(t, session, "import", importArgs(selection, generatedOut(t, dir))); res.IsError {
		t.Fatalf("result: %s", text)
	}

	if len(runner.runs) != 1 || slices.Contains(runner.runs[0], "--with-dependencies") {
		t.Errorf("runs: %v, want no --with-dependencies", runner.runs)
	}
	if strings.Contains(asked, "refer to") {
		t.Errorf("confirmation %q mentions dependencies the import doesn't take in", asked)
	}
}

// app scopes what discover writes to an application: each seed is its own
// --app, so that a tag value with a comma stays whole, and app_dependents
// is passed on as --app-dependents.
func TestDiscoverApp(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	runner := &fakeRunner{}
	session := connect(t, runner, dir, nil)

	res, text := call(t, session, "discover", map[string]any{
		"provider": "aws", "regions": []string{"eu-west-2"}, "selection": filepath.Join(dir, "selection.yaml"),
		"app": []string{"arn:aws:elasticloadbalancing:eu-west-2:1:loadbalancer/app/web/1", "tag:app=a,b"}, "app_dependents": true,
	})

	if res.IsError {
		t.Fatalf("result: %s", text)
	}
	if len(runner.runs) != 1 {
		t.Fatalf("runs: %v", runner.runs)
	}
	for _, want := range []string{"--app=arn:aws:elasticloadbalancing:eu-west-2:1:loadbalancer/app/web/1", "--app=tag:app=a,b", "--app-dependents"} {
		if !slices.Contains(runner.runs[0], want) {
			t.Errorf("runs: %v, want %s", runner.runs, want)
		}
	}
}

// Without app, the command gets no application.
func TestDiscoverWithoutApp(t *testing.T) {
	needProviders(t, "aws")
	dir := t.TempDir()
	runner := &fakeRunner{}
	session := connect(t, runner, dir, nil)

	if res, text := call(t, session, "discover", map[string]any{"provider": "aws", "regions": []string{"eu-west-2"}, "selection": filepath.Join(dir, "selection.yaml")}); res.IsError {
		t.Fatalf("result: %s", text)
	}

	for _, arg := range runner.runs[0] {
		if strings.HasPrefix(arg, "--app") {
			t.Errorf("runs: %v, want no %s", runner.runs, arg)
		}
	}
}

// A seed that is empty, or has a control character that could change what
// the user is shown, is refused before anything runs, as the other
// parameters' values are; so is app on a tool that has no application to
// scope.
func TestDiscoverAppRejected(t *testing.T) {
	needProviders(t, "aws")
	for name, app := range map[string][]string{
		"empty":           {""},
		"a newline":       {"vpc-1\n--out=/elsewhere"},
		"empty and valid": {"vpc-1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			runner := &fakeRunner{}
			session := connect(t, runner, dir, nil)

			res, text := call(t, session, "discover", map[string]any{"provider": "aws", "regions": []string{"eu-west-2"}, "selection": filepath.Join(dir, "selection.yaml"), "app": app})

			if !res.IsError || !strings.Contains(text, "app") {
				t.Errorf("got %s, want app refused", text)
			}
			if len(runner.runs) != 0 {
				t.Errorf("ran %v, want nothing", runner.runs)
			}
		})
	}
	t.Run("import", func(t *testing.T) {
		dir := t.TempDir()
		selection := filepath.Join(dir, "selection.yaml")
		if err := writeSelection(selection); err != nil {
			t.Fatal(err)
		}
		runner := &fakeRunner{}
		session := connect(t, runner, dir, func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept"}, nil
		})
		args := importArgs(selection, generatedOut(t, dir))
		args["app"] = []string{"vpc-1"}

		if res, text := call(t, session, "import", args); !res.IsError {
			t.Errorf("import took app: %s", text)
		}
		if len(runner.runs) != 0 {
			t.Errorf("ran %v, want nothing", runner.runs)
		}
	})
}
