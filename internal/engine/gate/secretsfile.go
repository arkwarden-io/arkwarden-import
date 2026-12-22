// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// SecretsFile is the one file of a root that may hold secret values, the one
// the README and the docs tell people to put them in: Terraform reads
// *.auto.tfvars on its own, so a plan fills the secret variables from it.
// The secrets check (G6) leaves it alone only where git says it can't reach
// a repository: the file is ignored and isn't tracked, which git is asked
// about the user's own root, not the private copy verify checks (see
// DecideSecretsFile). No other file is exempt, nor is a copy of it in a
// subdirectory or a module.
const SecretsFile = "secrets.auto.tfvars"

// secretsFileDecision is the file in a private copy, written by
// VerifyCopy and by nothing else (a root's own is never copied), that
// says whether the copy's SecretsFile is left alone by the secrets check,
// and if not, why.
const secretsFileDecision = ".arkwarden-import-secrets-file" //nolint:gosec // G101: a file's name, not a credential

// SecretsFileVerdict is what DecideSecretsFile found.
type SecretsFileVerdict struct {
	// Exempt: the file is a regular one that git ignores and doesn't track.
	Exempt bool `json:"exempt"`
	// Why says, for a file that isn't exempt, why and what to do. It
	// never holds a value.
	Why string `json:"why,omitempty"`
}

// DecideSecretsFile says whether the secrets check leaves alone the
// SecretsFile of the root in dir, asking git about the root itself: it is
// exempt only if it is a regular file, it isn't tracked (`git ls-files --error-unmatch`:
// a tracked file stays tracked whatever .gitignore says) and git ignores
// it (`git check-ignore`, which reads every .gitignore, the repository's
// excludes and the global ones). Where git can't say, because dir
// isn't in a repository, git isn't installed or it fails, it isn't. A root
// without the file has no verdict.
func DecideSecretsFile(ctx context.Context, dir string) (SecretsFileVerdict, bool) {
	info, err := os.Lstat(filepath.Join(dir, SecretsFile))
	if err != nil {
		return SecretsFileVerdict{}, false
	}
	if !info.Mode().IsRegular() {
		return SecretsFileVerdict{Why: SecretsFile + " isn't a regular file (a link, say): make it a regular file, or set the values with TF_VAR_ environment variables"}, true
	}
	const unknown = "git can't say whether " + SecretsFile + " is ignored (the directory isn't in a git repository, or git isn't installed): put the root in a repository whose .gitignore lists it, or set the values with TF_VAR_ environment variables"
	// Tracked first: `git check-ignore` doesn't call a tracked file ignored.
	tracked, ok := gitAnswer(ctx, dir, "ls-files", "--error-unmatch")
	switch {
	case !ok:
		return SecretsFileVerdict{Why: unknown}, true
	case tracked:
		return SecretsFileVerdict{Why: SecretsFile + " is committed, whatever .gitignore says: remove it from git (git rm --cached) and rotate the values it held"}, true
	}
	ignored, ok := gitAnswer(ctx, dir, "check-ignore", "-q")
	switch {
	case !ok:
		return SecretsFileVerdict{Why: unknown}, true
	case !ignored:
		return SecretsFileVerdict{Why: "git doesn't ignore " + SecretsFile + ": add it to .gitignore"}, true
	}
	return SecretsFileVerdict{Exempt: true}, true
}

// gitAnswer runs `git <command> <flag> -- SecretsFile` in dir, with an
// argument list and no shell, and returns whether it answered yes (exit
// 0) and whether it answered at all (exit 0 or 1; check-ignore says
// 128 for an error, as ls-files does for a directory outside a repository).
// Git runs without the settings a repository can use to run programs.
func gitAnswer(ctx context.Context, dir, command, flag string) (yes, answered bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=", "-C", dir, command, flag, "--", SecretsFile)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	err := cmd.Run()
	if err == nil {
		return true, true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, true
	}
	return false, false
}

// writeSecretsFileDecision records, in the private copy copied of the root
// in dir, whether the secrets check leaves the copy's SecretsFile alone.
func writeSecretsFileDecision(ctx context.Context, dir, copied string) error {
	verdict, ok := DecideSecretsFile(ctx, dir)
	if !ok {
		return nil
	}
	content, err := json.Marshal(verdict)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(copied, secretsFileDecision), content, 0o600)
}

// readSecretsFileDecision returns what VerifyCopy decided about the
// SecretsFile of the copy in dir, and false where it decided nothing, as
// for a directory that isn't a copy. Not exempt then.
func readSecretsFileDecision(dir string) (SecretsFileVerdict, bool) {
	content, err := os.ReadFile(filepath.Join(dir, secretsFileDecision))
	if err != nil {
		return SecretsFileVerdict{}, false
	}
	var verdict SecretsFileVerdict
	if json.Unmarshal(content, &verdict) != nil {
		return SecretsFileVerdict{}, false
	}
	return verdict, true
}

// holdsSecretsFile reports whether the copy in dir has a SecretsFile the
// secrets check leaves alone (see scanSecrets), which the scanners, other
// people's code, are kept from (see Policy.scannersCheck).
func holdsSecretsFile(dir string) bool {
	verdict, ok := readSecretsFileDecision(dir)
	if !ok || !verdict.Exempt {
		return false
	}
	info, err := os.Lstat(filepath.Join(dir, SecretsFile))
	return err == nil && info.Mode().IsRegular()
}
