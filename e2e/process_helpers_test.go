// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e

package e2e

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// These helpers run the real binary, as a user's shell or the Action does:
// signals, exit codes, standard output and standard error are only what a
// process shows, and the in-process tests can't see them.

var (
	binaryOnce sync.Once
	binaryPath string
	binaryErr  error
)

// importerBinary builds the program once per test process, in a directory
// that outlives the test that asked (the tests share it).
func importerBinary(t *testing.T) string {
	t.Helper()
	binaryOnce.Do(func() {
		dir, err := os.MkdirTemp("", "arkwarden-import-e2e-bin")
		if err != nil {
			binaryErr = err
			return
		}
		binaryPath = filepath.Join(dir, "arkwarden-import")
		cmd := exec.CommandContext(t.Context(), "go", "build", "-o", binaryPath, ".")
		cmd.Dir = ".."
		if out, err := cmd.CombinedOutput(); err != nil {
			binaryErr = errors.New("go build: " + err.Error() + "\n" + string(out))
		}
	})
	if binaryErr != nil {
		t.Fatal(binaryErr)
	}
	return binaryPath
}

// procResult is what a finished process showed.
type procResult struct {
	stdout, stderr string
	// exit is the exit code, or 128 plus the signal that ended the process,
	// as a shell reports it.
	exit int
}

func (r procResult) combined() string { return r.stdout + r.stderr }

// exitCodeOf is the code a shell would report for err.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	return -1
}

// startImporter starts the program with args, in the environment of the test
// plus env, and returns the command and the buffers it writes to.
func startImporter(t *testing.T, env []string, args ...string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), importerBinary(t), args...)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A process group of its own, so that the test can end what the
	// importer left behind (an orphaned engine after a kill -9).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
	})
	return cmd, &stdout, &stderr
}

// runImporter runs the program to its end.
func runImporter(t *testing.T, env []string, args ...string) procResult {
	t.Helper()
	cmd, stdout, stderr := startImporter(t, env, args...)
	err := cmd.Wait()
	return procResult{stdout: stdout.String(), stderr: stderr.String(), exit: exitCodeOf(err)}
}

// waitForFile waits for path to exist, and fails after limit.
func waitForFile(t *testing.T, path string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("%s did not appear within %s", path, limit)
}

// wrapEngine writes a program that stands in for the engine at real:
// every command runs the real one, but `init`, which behaves as mode says:
//
//	"hang"   writes <dir>/init-started (with what the directory held, and the
//	         hold override if there was one), then waits to be killed
//	"503"    fails as a registry that answers 503 does, after the same record
//	"offline" fails as an engine with no network does
//
// It returns the path to give --terraform-path and the directory the
// records are in.
func wrapEngine(t *testing.T, engine, mode string) (path, records string) {
	t.Helper()
	records = t.TempDir()
	path = filepath.Join(records, "engine")
	script := `#!/bin/bash
if [ "$1" = "init" ]; then
  {
    echo "cwd=$PWD"
    ls -a "$PWD"
    echo "--- override"
    cat "$PWD/zz_arkwarden_hold_override.tf" 2>/dev/null
  } > "` + records + `/init-started.tmp"
  mv "` + records + `/init-started.tmp" "` + records + `/init-started"
  case "` + mode + `" in
    hang) exec sleep 600 ;;
    503) echo "Error: Failed to install provider" >&2
         echo "Error while installing hashicorp/google v8.12.0: could not query provider registry for registry.terraform.io/hashicorp/google: 503 Service Unavailable" >&2
         exit 1 ;;
    offline) echo "Error: Failed to query available provider packages" >&2
         echo "Could not retrieve the list of available versions for provider hashicorp/google: could not connect to registry.terraform.io: Failed to request discovery document: no such host" >&2
         exit 1 ;;
  esac
fi
exec "` + engine + `" "$@"
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, records
}

// treeHits returns the files under root (every directory, hidden ones too,
// but a provider's own binaries) that hold any of needles.
func treeHits(t *testing.T, root string, needles ...string) []string {
	t.Helper()
	var hits []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a directory the run removed meanwhile
		}
		if d.IsDir() {
			if d.Name() == "providers" && filepath.Base(filepath.Dir(path)) == ".terraform" {
				return filepath.SkipDir
			}
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil //nolint:nilerr // removed meanwhile, as above
		}
		for _, n := range needles {
			if n != "" && bytes.Contains(content, []byte(n)) {
				rel, _ := filepath.Rel(root, path)
				hits = append(hits, rel)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hits
}

var (
	templateOnlyInterpolation = regexp.MustCompile(`^"\$\{[^}]+\}"$`)
	computedOnly              = map[string]bool{"arn": true, "id": true, "tags_all": true, "owner_id": true, "unique_id": true, "self_link": true, "terraform_labels": true, "effective_labels": true}
)

// handWrittenProblems returns what in the .tf files of the root in dir does
// not read as hand-written Terraform (the properties a text
// check can see): a computed-only argument, a null, "", [] or {} argument,
// a "${x}" wrapper, an unformatted file. imports.tf is skipped (its blocks
// are machine-written by design).
func handWrittenProblems(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	for _, p := range paths {
		if filepath.Base(p) == "imports.tf" {
			continue
		}
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		file, diags := hclsyntax.ParseConfig(src, p, hcl.InitialPos)
		if diags.HasErrors() {
			problems = append(problems, filepath.Base(p)+": does not parse: "+diags.Error())
			continue
		}
		body := file.Body.(*hclsyntax.Body)
		for _, b := range body.Blocks {
			if b.Type != "resource" || len(b.Labels) != 2 {
				continue
			}
			where := filepath.Base(p) + ": " + b.Labels[0] + "." + b.Labels[1]
			var walk func(body *hclsyntax.Body, path string)
			walk = func(body *hclsyntax.Body, path string) {
				for name, attr := range body.Attributes {
					if path == "" && computedOnly[name] {
						problems = append(problems, where+": sets "+name+", which the provider computes")
					}
					text := strings.TrimSpace(string(attr.Expr.Range().SliceBytes(src)))
					switch {
					case text == "null", text == `""`, text == "[]", text == "{}":
						problems = append(problems, where+": "+path+name+" = "+text)
					case templateOnlyInterpolation.MatchString(text):
						problems = append(problems, where+": "+path+name+" = "+text+" (a wrapper around one expression)")
					}
				}
				for _, nested := range body.Blocks {
					walk(nested.Body, path+nested.Type+".")
				}
			}
			walk(b.Body, "")
		}
	}
	return problems
}

// engineFmtCheck runs `fmt -check -diff` on dir and returns what it prints
// if the files aren't formatted.
func engineFmtCheck(t *testing.T, execPath, dir string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), execPath, "fmt", "-check", "-diff", dir).CombinedOutput()
	if err != nil {
		return string(out)
	}
	return ""
}

// tail is the last n bytes of s.
func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

var versionsRequired = regexp.MustCompile(`required_version\s*=\s*"([^"]+)"`)
