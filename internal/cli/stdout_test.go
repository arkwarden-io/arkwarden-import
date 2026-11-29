// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// stdoutAllowed are the files of the program that name os.Stdout: root.go
// hands it to the commands as their output (see Execute), pick.go asks
// whether it is a terminal, and engine_run.go prints --format json there.
// Every other line the program prints goes through a command's writer
// (cmd.OutOrStdout), which is stdout, or through the logger, which main
// sets up on stderr.
var stdoutAllowed = []string{"internal/cli/root.go", "internal/cli/pick.go", "internal/importer/engine_run.go"}

// TestStdoutCarriesDataOnly checks the promise that stdout holds what a
// command outputs and nothing else, so that a program can read it as data
// (see docs/reference/stability.md): no production code prints with fmt's
// Print functions or the print builtins, which write to stdout and stderr
// beside the logger, and none writes to os.Stdout, but the files that hand
// it to the commands. The logger writes to stderr (see main).
func TestStdoutCarriesDataOnly(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			// The programs under cmd/ are development tools that print
			// their results; e2e and the fixtures are tests.
			if d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata" || d.Name() == "cmd" || rel == "e2e" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "os" && n.Sel.Name == "Stdout" && !slices.Contains(stdoutAllowed, rel) {
					t.Errorf("%s: writes to os.Stdout: print through the command's writer, or log", fset.Position(n.Pos()))
				}
			case *ast.CallExpr:
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					if pkg, ok := fn.X.(*ast.Ident); ok && pkg.Name == "fmt" && strings.HasPrefix(fn.Sel.Name, "Print") {
						t.Errorf("%s: fmt.%s writes to stdout: print through the command's writer, or log", fset.Position(n.Pos()), fn.Sel.Name)
					}
				case *ast.Ident:
					if fn.Name == "print" || fn.Name == "println" {
						t.Errorf("%s: %s writes to stderr beside the logger", fset.Position(n.Pos()), fn.Name)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
