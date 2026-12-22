// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || google)

package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The hold's override file never stays in a root, and verify exits as the
// docs say, when the engine's init is interrupted (SIGINT,
// SIGTERM), killed (SIGKILL) or fails (a registry's 503). A freshly written
// root already has the hold's bound in versions.tf, so init needs no override
// there; the test loosens the requirement to what a person writes (">= 8.0"),
// where the override is needed, and checks it exists during init.
func TestGoogleHoldOverrideHygiene(t *testing.T) {
	e := seedGoogle(t)
	pointAtAssetSearch(t, e)
	if e.engineName != "terraform" {
		t.Skip("the hold applies to Terraform only (docs/versions.md)")
	}
	out := t.TempDir()
	res := runImporter(t, nil, googleArgs(e, e.execPath, out, "--all", "--allow-partial", "--parallel=2")...)
	if res.exit != 0 && res.exit != 3 {
		t.Fatalf("import: exit %d\n%s", res.exit, tail(res.combined(), 2000))
	}
	root := generatedDirs(t, out)[0]
	rel, _ := filepath.Rel(out, root)
	versionsPath := filepath.Join(root, "versions.tf")
	original := readFile(t, versionsPath)
	loosen := func() {
		loose := strings.ReplaceAll(original, `"~> 8.12, <= 8.12.0"`, `">= 8.0"`)
		if loose == original {
			t.Fatalf("versions.tf has no bound to loosen:\n%s", original)
		}
		if err := os.WriteFile(versionsPath, []byte(loose), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	verify := func(engine string, env []string) (*exec.Cmd, func() procResult) {
		cmd, stdout, stderr := startImporter(t, env, "verify", out, "--engine=terraform", "--terraform-path="+engine, "--root="+rel)
		return cmd, func() procResult {
			err := cmd.Wait()
			return procResult{stdout: stdout.String(), stderr: stderr.String(), exit: exitCodeOf(err)}
		}
	}
	override := "zz_arkwarden_hold_override.tf"

	for _, tc := range []struct {
		name string
		sig  syscall.Signal
		exit int
	}{
		{"SIGINT", syscall.SIGINT, 130},
		{"SIGTERM", syscall.SIGTERM, 143},
		{"SIGKILL", syscall.SIGKILL, 137},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loosen()
			wrapper, records := wrapEngine(t, e.execPath, "hang")
			cmd, wait := verify(wrapper, nil)
			waitForFile(t, filepath.Join(records, "init-started"), 5*time.Minute)
			started := readFile(t, filepath.Join(records, "init-started"))
			if !strings.Contains(started, "required_providers") {
				t.Fatalf("the hold wrote no override while init ran, so the test proves nothing:\n%s", started)
			}
			if err := syscall.Kill(cmd.Process.Pid, tc.sig); err != nil {
				t.Fatal(err)
			}
			done := make(chan procResult, 1)
			go func() { done <- wait() }()
			var got procResult
			select {
			case got = <-done:
			case <-time.After(2 * time.Minute):
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				t.Fatalf("verify did not stop after %s", tc.name)
			}
			// The engine the wrapper left behind (after kill -9 nothing waits for it).
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			if got.exit != tc.exit {
				t.Errorf("verify exit %d after %s, want %d\n%s", got.exit, tc.name, tc.exit, tail(got.stderr, 1000))
			}
			left := treeFiles(t, out, override)
			if tc.sig == syscall.SIGKILL {
				// verify works on a private copy of the root, a hidden directory
				// beside it, and a kill -9 leaves the copy, with the override in it.
				// The root itself must be clean, and the next run removes what the
				// killed one left (docs/output.md).
				for _, f := range left {
					if !strings.Contains(f, "arkwarden-import-verify") {
						t.Errorf("kill -9 left the override in a real root: %s", f)
					}
				}
				if len(left) == 0 {
					t.Errorf("kill -9 left no private copy, so the test proves nothing")
				}
				_, next := verify(e.execPath, nil)
				r := next()
				t.Logf("the verify after kill -9: exit %d, copies left before: %v", r.exit, left)
				if after := treeFiles(t, out, override); len(after) > 0 {
					t.Errorf("the next verify left what the killed one left: %s", strings.Join(after, ", "))
				}
				return
			}
			if len(left) > 0 {
				t.Errorf("after %s the override is still in %v", tc.name, left)
			}
		})
	}

	t.Run("init fails with a 503", func(t *testing.T) {
		loosen()
		wrapper, _ := wrapEngine(t, e.execPath, "503")
		_, wait := verify(wrapper, nil)
		r := wait()
		t.Logf("verify exit %d\n%s", r.exit, tail(r.combined(), 1500))
		if left := realRootFiles(t, out, override); len(left) > 0 {
			t.Errorf("the override is left in %v after a failed init", left)
		}
		if r.exit != 2 && r.exit != 1 {
			t.Errorf("exit %d", r.exit)
		}
		if !strings.Contains(r.combined(), "503") {
			t.Errorf("the cause (503) is not in the output:\n%s", tail(r.combined(), 1500))
		}
	})

	t.Run("a root with an override.tf that sets required_providers", func(t *testing.T) {
		if err := os.WriteFile(versionsPath, []byte(original), 0o644); err != nil {
			t.Fatal(err)
		}
		content := "terraform {\n  required_providers {\n    google = {\n      source  = \"hashicorp/google\"\n      version = \">= 5.0\"\n    }\n  }\n}\n"
		if err := os.WriteFile(filepath.Join(root, "override.tf"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(filepath.Join(root, "override.tf"))
		_, wait := verify(e.execPath, nil)
		r := wait()
		t.Logf("verify exit %d\n%s", r.exit, tail(r.combined(), 1200))
		if r.exit == 0 {
			t.Errorf("verify passed a root with an override.tf that sets required_providers (docs/versions.md: it stops the import)")
		}
		if !strings.Contains(r.combined(), "override") {
			t.Errorf("the error does not name the override file:\n%s", tail(r.combined(), 1200))
		}
		if left := realRootFiles(t, out, override); len(left) > 0 {
			t.Errorf("the hold's override is left in %v", left)
		}
	})
}

// realRootFiles is treeFiles without the private copies verify makes (see
// TestGoogleHoldOverrideHygiene), which a killed run leaves behind.
func realRootFiles(t *testing.T, root, name string) []string {
	t.Helper()
	var out []string
	for _, f := range treeFiles(t, root, name) {
		if !strings.Contains(f, "arkwarden-import-verify") {
			out = append(out, f)
		}
	}
	return out
}

// treeFiles returns the paths under root of files called name.
func treeFiles(t *testing.T, root, name string) []string {
	t.Helper()
	var found []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == name {
			found = append(found, path)
		}
		return nil
	})
	return found
}

// --lift-hashicorp-hold gives a new root a provider requirement
// without the hold's bound, and --incremental over a root generated under the
// hold keeps the bound it has.
func TestGoogleLiftHashicorpHold(t *testing.T) {
	e := seedGoogle(t)
	pointAtAssetSearch(t, e)
	if e.engineName != "terraform" {
		t.Skip("the hold applies to Terraform only")
	}
	held := t.TempDir()
	res := runImporter(t, nil, googleArgs(e, e.execPath, held, "--all", "--allow-partial")...)
	if res.exit != 0 && res.exit != 3 {
		t.Fatalf("held import: exit %d\n%s", res.exit, tail(res.combined(), 1500))
	}
	boundRE := regexp.MustCompile(`<= \d+\.\d+\.\d+`)
	root := generatedDirs(t, held)[0]
	if !boundRE.MatchString(readFile(t, filepath.Join(root, "versions.tf"))) {
		t.Fatalf("a held root has no bound:\n%s", readFile(t, filepath.Join(root, "versions.tf")))
	}

	lifted := t.TempDir()
	res = runImporter(t, nil, googleArgs(e, e.execPath, lifted, "--all", "--allow-partial", "--lift-hashicorp-hold", "--min-release-age=0")...)
	if res.exit != 0 && res.exit != 3 {
		t.Fatalf("lifted import: exit %d\n%s", res.exit, tail(res.combined(), 1500))
	}
	for _, dir := range generatedDirs(t, lifted) {
		versions := readFile(t, filepath.Join(dir, "versions.tf"))
		if boundRE.MatchString(versions) {
			t.Errorf("a root generated with the hold lifted still has the bound:\n%s", versions)
		}
	}

	// --incremental, still lifted, over the held root: the bound it has stays.
	res = runImporter(t, nil, googleArgs(e, e.execPath, held, "--all", "--allow-partial", "--incremental", "--lift-hashicorp-hold")...)
	t.Logf("incremental over a held root, lifted: exit %d", res.exit)
	if !boundRE.MatchString(readFile(t, filepath.Join(root, "versions.tf"))) {
		t.Errorf("--incremental with the hold lifted dropped the bound of an old root:\n%s", readFile(t, filepath.Join(root, "versions.tf")))
	}
}
