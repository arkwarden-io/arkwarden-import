// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// followNextSteps runs what the "Next steps" of the README of the root dir
// says, as written, in a fresh checkout of the output out as a pull request
// holds it: after them the plan is zero-change.
func followNextSteps(t *testing.T, out, dir, execPath, plugins string) {
	t.Helper()
	checkout := filepath.Join(t.TempDir(), "checkout")
	for _, args := range [][]string{
		{"-C", out, "init", "-q"},
		{"-C", out, "add", "-A"},
		{"-C", out, "-c", "user.name=e2e", "-c", "user.email=e2e@example.invalid", "commit", "-qm", "import"},
		{"clone", "-q", out, checkout},
	} {
		if b, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	rel, err := filepath.Rel(out, dir)
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(checkout, rel)
	readme := readFile(t, filepath.Join(dir, "README.md"))
	commands := readmeCommands(readme)
	if len(commands) < 3 {
		t.Fatalf("README names %d commands, want init, plan, apply at least:\n%s", len(commands), readme)
	}
	t.Logf("README commands: %q", commands)
	terraform := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), execPath, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+plugins)
		// What a person types at apply's question.
		cmd.Stdin = strings.NewReader("yes\n")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("terraform %q failed: %v\n%s", args, err, tail(string(b), 2500))
		}
	}
	for _, c := range commands {
		switch {
		case strings.HasPrefix(c, "terraform "):
			terraform(strings.Fields(c)[1:]...)
		case strings.HasPrefix(c, "Delete imports.tf"):
			if err := os.Remove(filepath.Join(dir, "imports.tf")); err != nil {
				t.Fatal(err)
			}
		}
	}
	// After apply and deleting imports.tf, the plan has no changes.
	terraform("plan", "-detailed-exitcode", "-input=false", "-no-color")
}

// readmeCommands are the commands the "Next steps" of a generated README
// tells the reader to run, in order: each backquoted `terraform ...` in a
// numbered step, and "Delete imports.tf" as its own pseudo-command.
func readmeCommands(readme string) []string {
	section := readme
	if i := strings.Index(readme, "## Next steps"); i >= 0 {
		section = readme[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	var cmds []string
	code := regexp.MustCompile("`([^`]+)`")
	for _, line := range strings.Split(section, "\n") {
		if !regexp.MustCompile(`^\d+\.`).MatchString(line) {
			continue
		}
		if strings.Contains(line, "Delete `imports.tf`") || strings.HasPrefix(strings.TrimLeft(line, "0123456789. "), "Delete imports.tf") {
			cmds = append(cmds, "Delete imports.tf")
			continue
		}
		for _, m := range code.FindAllStringSubmatch(line, -1) {
			if strings.HasPrefix(m[1], "terraform ") {
				cmds = append(cmds, m[1])
			}
		}
	}
	return cmds
}
