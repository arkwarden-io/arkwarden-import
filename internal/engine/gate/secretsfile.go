// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"os"
	"path/filepath"
	"strings"
)

// SecretsFile is the one file of a root that may hold secret values, the one
// the README and the docs tell people to put them in: Terraform reads
// *.auto.tfvars on its own, so a plan fills the secret variables from it.
// The secrets check (G6) leaves it alone where git ignores it, as the
// .gitignore an import writes does for every .tfvars file: it is never
// committed, so no value of it reaches a repository. No other file is
// exempt, nor is a copy of it in a subdirectory or a module.
const SecretsFile = "secrets.auto.tfvars"

// holdsSecretsFile reports whether dir has SecretsFile and git ignores it,
// so that the secrets check doesn't read it (see scanSecrets), and the
// scanners, which are other people's code, don't either (see
// Policy.scannersCheck).
func holdsSecretsFile(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, SecretsFile))
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return gitIgnores(dir, SecretsFile)
}

// gitIgnores reports whether a .gitignore, in dir or a directory above it
// up to the repository's root, ignores the file called name in dir: its
// closest .gitignore with a pattern for it decides, by its last matching
// pattern, as git's does. Only the patterns that name files are read: one
// without a slash (matched anywhere below its .gitignore), one starting
// with a slash (anchored there), and a leading **/. What it can't read
// ignores nothing, so the file is checked.
func gitIgnores(dir, name string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	for d := abs; ; d = filepath.Dir(d) {
		if content, err := os.ReadFile(filepath.Join(d, ".gitignore")); err == nil {
			if ignored, decided := decidedBy(string(content), d == abs, name); decided {
				return ignored
			}
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil || filepath.Dir(d) == d {
			return false
		}
	}
}

// decidedBy reports whether the .gitignore content ignores name, and
// whether any of its patterns matched it. atDir says the file is in the
// .gitignore's own directory, where an anchored pattern applies.
func decidedBy(content string, atDir bool, name string) (ignored, decided bool) {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimRight(strings.TrimSuffix(line, "\r"), " ")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		negated := strings.HasPrefix(line, "!")
		pattern := strings.TrimPrefix(line, "!")
		pattern = strings.TrimPrefix(pattern, "**/")
		if anchored := strings.HasPrefix(pattern, "/"); anchored {
			if !atDir {
				continue
			}
			pattern = pattern[1:]
		}
		if pattern == "" || strings.ContainsAny(pattern, "/\\") {
			continue
		}
		if ok, err := filepath.Match(pattern, name); err == nil && ok {
			ignored, decided = !negated, true
		}
	}
	return ignored, decided
}
