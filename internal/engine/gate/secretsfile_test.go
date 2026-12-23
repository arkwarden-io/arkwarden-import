// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const canaryValue = "CANARY-5f3a91c2d7e84b06"

// writeTree writes files, by path relative to base.
func writeTree(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// git runs git in dir, as a test of its own, apart from the user's
// configuration.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git isn't installed")
	}
	// The user's own excludes mustn't decide what these tests say.
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
}

const secretValues = `db_password = "` + canaryValue + `"` + "\n"

// secretsRoot makes the root repo/aws/root with a SecretsFile, and, if
// repo is a repository, the .gitignore at its top.
func secretsRoot(t *testing.T, gitignore string, repository bool) (repo, root string) {
	t.Helper()
	repo = t.TempDir()
	root = filepath.Join(repo, "aws", "root")
	writeTree(t, root, map[string]string{"main.tf": "# main\n", SecretsFile: secretValues})
	if gitignore != "" {
		writeTree(t, repo, map[string]string{".gitignore": gitignore})
	}
	if repository {
		git(t, repo, "init", "-q")
	}
	return repo, root
}

// checked makes the private copy of root and runs the secrets check on it,
// as verify does.
func checked(t *testing.T, root string) (copied string, check Check) {
	t.Helper()
	copied, remove, err := VerifyCopy(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remove)
	check, err = scanSecrets(t.Context(), copied, []string{canaryValue})
	if err != nil {
		t.Fatal(err)
	}
	return copied, check
}

// The file the docs tell people to put secret values in doesn't fail the
// secrets check where git ignores it and doesn't track it, asked of the
// user's root; in every other case it fails, with why and what to do, and
// never the values. No other file is spared.
func TestSecretsCheckLeavesAGitIgnoredUntrackedSecretsFileAlone(t *testing.T) {
	needGit(t)
	for _, tc := range []struct {
		name string
		// set up the repository around root; returns nothing
		setup func(t *testing.T, repo, root string)
		// gitignore is the .gitignore at the repository's top
		gitignore  string
		repository bool
		spared     bool
		advice     string
	}{
		{name: "ignored and untracked", gitignore: "*.tfvars\n", repository: true, spared: true},
		{name: "ignored through a parent directory", gitignore: "aws/\n", repository: true, spared: true},
		{name: "ignored by an inner pattern", gitignore: "aws/*/secrets.auto.tfvars\n", repository: true, spared: true},
		{name: "ignored, then negated", gitignore: "*.tfvars\n!secrets.auto.tfvars\n", repository: true, advice: "add it to .gitignore"},
		{name: "not ignored", gitignore: ".terraform/\n", repository: true, advice: "add it to .gitignore"},
		{name: "ignored but tracked", gitignore: "*.tfvars\n", repository: true, advice: "remove it from git",
			setup: func(t *testing.T, repo, _ string) { git(t, repo, "add", "-f", "aws/root/"+SecretsFile) }},
		{name: "not a repository", gitignore: "*.tfvars\n", repository: false, advice: "TF_VAR_"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, root := secretsRoot(t, tc.gitignore, tc.repository)
			if tc.setup != nil {
				tc.setup(t, repo, root)
			}
			_, check := checked(t, root)
			details := strings.Join(check.Details, "\n")
			if check.Passed != tc.spared {
				t.Fatalf("passed %v, details %q, want %v", check.Passed, details, tc.spared)
			}
			if !tc.spared {
				if !strings.Contains(details, SecretsFile) || !strings.Contains(details, tc.advice) {
					t.Errorf("details %q don't name the file and say %q", details, tc.advice)
				}
				if strings.Contains(details, canaryValue) {
					t.Errorf("details hold the value: %q", details)
				}
			}
		})
	}
}

// A link in the file's place, git missing, another file name, a copy of the
// file in a subdirectory and a value in the configuration too are all
// checked.
func TestSecretsCheckStillChecks(t *testing.T) {
	needGit(t)
	t.Run("a symbolic link", func(t *testing.T) {
		_, root := secretsRoot(t, "*.tfvars\n", true)
		if err := os.Rename(filepath.Join(root, SecretsFile), filepath.Join(root, "elsewhere.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("elsewhere.txt", filepath.Join(root, SecretsFile)); err != nil {
			t.Skipf("no symbolic links here: %v", err)
		}
		copied, check := checked(t, root)
		// The copy leaves links out, so the link is never read as the file: what it
		// leads to is checked as the file it is.
		if _, err := os.Lstat(filepath.Join(copied, SecretsFile)); err == nil {
			t.Errorf("the link was copied")
		}
		if check.Passed || !strings.Contains(strings.Join(check.Details, "\n"), "elsewhere.txt") {
			t.Errorf("passed %v, details %q", check.Passed, check.Details)
		}
	})
	t.Run("git missing", func(t *testing.T) {
		_, root := secretsRoot(t, "*.tfvars\n", true)
		t.Setenv("PATH", t.TempDir())
		if _, check := checked(t, root); check.Passed || !strings.Contains(strings.Join(check.Details, "\n"), "git can't say") {
			t.Errorf("passed %v, details %q", check.Passed, check.Details)
		}
	})
	for name, file := range map[string]string{"another auto.tfvars file": "prod.auto.tfvars", "terraform.tfvars": "terraform.tfvars", "a subdirectory's file": "vars/" + SecretsFile} {
		t.Run(name, func(t *testing.T) {
			_, root := secretsRoot(t, "*.tfvars\n", true)
			writeTree(t, root, map[string]string{file: secretValues})
			if err := os.Remove(filepath.Join(root, SecretsFile)); err != nil {
				t.Fatal(err)
			}
			if _, check := checked(t, root); check.Passed || !strings.Contains(strings.Join(check.Details, "\n"), file) {
				t.Errorf("passed %v, details %q", check.Passed, check.Details)
			}
		})
	}
	t.Run("a value in the configuration too", func(t *testing.T) {
		_, root := secretsRoot(t, "*.tfvars\n", true)
		writeTree(t, root, map[string]string{"main.tf": `locals { p = "` + canaryValue + `" }` + "\n"})
		_, check := checked(t, root)
		details := strings.Join(check.Details, "\n")
		if check.Passed || !strings.Contains(details, "main.tf") || strings.Contains(details, SecretsFile) {
			t.Errorf("passed %v, details %q", check.Passed, details)
		}
	})
	t.Run("a root's own decision file isn't taken", func(t *testing.T) {
		_, root := secretsRoot(t, ".terraform/\n", true)
		writeTree(t, root, map[string]string{".arkwarden-import-secrets-file": `{"exempt":true}`})
		if _, check := checked(t, root); check.Passed {
			t.Errorf("a root that brought its own decision was spared: %q", check.Details)
		}
	})
}

// With the file spared, the scanners run on the copy without it, so the
// other findings of the root are still reported and the values aren't read.
func TestScannersRunWithoutTheSecretsFile(t *testing.T) {
	needGit(t)
	_, root := secretsRoot(t, "*.tfvars\n", true)
	copied, check := checked(t, root)
	if !check.Passed {
		t.Fatalf("the file wasn't spared: %q", check.Details)
	}
	var ran, sawSecrets atomic.Bool
	scanner := Scanner{Name: "fake", Blocking: true, Run: func(_ context.Context, dir string) ([]Finding, error) {
		ran.Store(true)
		if _, err := os.Stat(filepath.Join(dir, SecretsFile)); err == nil {
			sawSecrets.Store(true)
		}
		return []Finding{{Rule: "r1", Message: "bucket has no versioning", Location: "main.tf"}}, nil
	}}
	got := Policy{Scanners: []Scanner{scanner}}.scannersCheck(t.Context(), copied, check, nil)
	if !ran.Load() || sawSecrets.Load() {
		t.Errorf("scanner ran %v, saw the secrets file %v", ran.Load(), sawSecrets.Load())
	}
	if got.Skipped || got.Passed || !strings.Contains(strings.Join(got.Details, "\n"), "versioning") {
		t.Errorf("scanners: skipped %v, passed %v, details %q: another finding was hidden", got.Skipped, got.Passed, got.Details)
	}
	// The root's own file is still there.
	if _, err := os.Stat(filepath.Join(root, SecretsFile)); err != nil {
		t.Errorf("the root's file is gone: %v", err)
	}
}

// A root checked where it is, as import checks it, is asked about git
// itself: a file it brings can't say the secrets file is exempt, and the
// root's own file is never removed.
func TestARootCannotExemptItsOwnSecretsFile(t *testing.T) {
	needGit(t)
	repo, root := secretsRoot(t, "*.tfvars\n", true)
	git(t, repo, "add", "-f", "aws/root/"+SecretsFile)
	writeTree(t, root, map[string]string{".arkwarden-import-secrets-file": `{"exempt":true}`})

	check, err := scanSecrets(t.Context(), root, []string{canaryValue})
	if err != nil {
		t.Fatal(err)
	}
	if check.Passed {
		t.Errorf("a tracked secrets file was spared")
	}
	Policy{}.scannersCheck(t.Context(), root, Check{Passed: true}, nil)
	if !exists(filepath.Join(root, SecretsFile)) {
		t.Errorf("the root's file was removed")
	}
}

// A root checked where it is spares its git-ignored secrets file, and the
// scanners run on a copy without it.
func TestARootCheckedInPlaceKeepsItsSecretsFile(t *testing.T) {
	needGit(t)
	_, root := secretsRoot(t, "*.tfvars\n", true)

	check, err := scanSecrets(t.Context(), root, []string{canaryValue})
	if err != nil || !check.Passed {
		t.Fatalf("%v, details %q", err, check.Details)
	}
	var scanned string
	var sawSecrets, sawMain bool
	scanner := Scanner{Name: "fake", Run: func(_ context.Context, dir string) ([]Finding, error) {
		scanned = dir
		sawSecrets, sawMain = exists(filepath.Join(dir, SecretsFile)), exists(filepath.Join(dir, "main.tf"))
		return nil, nil
	}}
	got := Policy{Scanners: []Scanner{scanner}}.scannersCheck(t.Context(), root, check, nil)
	if got.Skipped || scanned == "" || sawSecrets || !sawMain {
		t.Errorf("skipped %v, scanned %q, saw secrets %v, main %v", got.Skipped, scanned, sawSecrets, sawMain)
	}
	if !exists(filepath.Join(root, SecretsFile)) {
		t.Errorf("the root's file was removed")
	}
	if scanned != root && exists(scanned) {
		t.Errorf("the scanners' copy is left: %s", scanned)
	}
}

// The scanners never get the file, also where git, asked after the secrets
// check spared it, would no longer say it is exempt.
func TestScannersNeverGetTheSecretsFileWhateverGitSaysLater(t *testing.T) {
	needGit(t)
	repo, root := secretsRoot(t, "*.tfvars\n", true)
	check, err := scanSecrets(t.Context(), root, []string{canaryValue})
	if err != nil || !check.Passed {
		t.Fatalf("%v, details %q", err, check.Details)
	}
	git(t, repo, "add", "-f", "aws/root/"+SecretsFile)

	var ran, sawSecrets bool
	scanner := Scanner{Name: "fake", Run: func(_ context.Context, dir string) ([]Finding, error) {
		ran, sawSecrets = true, exists(filepath.Join(dir, SecretsFile))
		return nil, nil
	}}
	Policy{Scanners: []Scanner{scanner}}.scannersCheck(t.Context(), root, check, nil)
	if !ran || sawSecrets {
		t.Errorf("scanner ran %v, saw the secrets file %v", ran, sawSecrets)
	}
	if !exists(filepath.Join(root, SecretsFile)) {
		t.Errorf("the root's file was removed")
	}
}
