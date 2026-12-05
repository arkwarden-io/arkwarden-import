// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// recordingTerraform returns a stand-in for the Terraform binary that
// writes the TF_DATA_DIR and the CLI configuration it runs with into
// files of record, one per command.
func recordingTerraform(t *testing.T) (bin, record string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Terraform")
	}
	record = t.TempDir()
	bin = filepath.Join(t.TempDir(), "terraform")
	script := "#!/bin/sh\nprintf '%s' \"$TF_DATA_DIR\" > '" + record + "/data'\ncat \"$TF_CLI_CONFIG_FILE\" > '" + record + "/rc' 2>/dev/null\necho '{\"terraform_version\":\"1.9.0\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, record
}

// Terraform runs on the roots an incremental import adds to, which may
// come from someone else, as it does for drift on untrusted roots: with
// a TF_DATA_DIR of its own for each root, rather than the root's
// .terraform, and a CLI configuration that installs only the compiled
// providers, in the plan of each command too, where the provider's
// environment is fresh before each plan.
func TestUntrustedRootsRunTerraformIsolated(t *testing.T) {
	bin, record := recordingTerraform(t)
	private := t.TempDir()
	isolation, err := newIsolation(private, []string{"hashicorp/aws"})
	if err != nil {
		t.Fatal(err)
	}
	want := "provider_installation {\n  direct {\n    include = [\"registry.terraform.io/hashicorp/aws\", \"registry.opentofu.org/hashicorp/aws\"]\n  }\n}\n"
	read := func(name string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(record, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	root := t.TempDir()
	var dataDirs []string
	for name, tr := range map[string]terraformRun{
		"fixed env": {execPath: bin, pluginCacheDir: t.TempDir(), schemas: &tfrun.SchemaCache{}, env: map[string]string{"TF_DATA_DIR": filepath.Join(root, "elsewhere")}, untrusted: isolation},
		"fresh env": {execPath: bin, pluginCacheDir: t.TempDir(), schemas: &tfrun.SchemaCache{}, untrusted: isolation, freshEnv: func(context.Context) (map[string]string, error) {
			return map[string]string{"AWS_PROFILE": "prod"}, nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, dir := range []string{filepath.Join(root, "a"), filepath.Join(root, "b")} {
				tf, err := tr.in(dir)
				if err != nil {
					t.Fatal(err)
				}
				if tr.freshEnv != nil {
					_, _ = tf.PlanJSON(context.Background(), io.Discard)
				} else {
					_, _ = tf.Validate(context.Background())
				}

				data := read("data")
				if filepath.Dir(filepath.Dir(data)) != filepath.Join(private, "roots") || filepath.Base(data) != ".terraform" {
					t.Errorf("TF_DATA_DIR of %s is %s, want a .terraform of its own under %s", dir, data, private)
				}
				if strings.HasPrefix(data, root) {
					t.Errorf("TF_DATA_DIR %s is in the roots", data)
				}
				if got := read("rc"); got != want {
					t.Errorf("CLI configuration of %s is %q, want %q", dir, got, want)
				}
				dataDirs = append(dataDirs, data)
			}
			if dataDirs[len(dataDirs)-1] == dataDirs[len(dataDirs)-2] {
				t.Errorf("the roots share TF_DATA_DIR %s", dataDirs[len(dataDirs)-1])
			}
		})
	}
}

// Without untrusted roots, Terraform keeps the .terraform of each root
// and its own CLI configuration.
func TestTrustedRootsKeepTheirWorkingFiles(t *testing.T) {
	bin, record := recordingTerraform(t)
	t.Setenv("TF_DATA_DIR", "")
	tr := terraformRun{execPath: bin, pluginCacheDir: t.TempDir(), schemas: &tfrun.SchemaCache{}}
	tf, err := tr.in(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tf.Validate(context.Background())
	if data, _ := os.ReadFile(filepath.Join(record, "data")); len(data) != 0 {
		t.Errorf("TF_DATA_DIR is %s, want none", data)
	}
}

// A run isolates its roots only when its options say they may come from
// someone else, with one directory for all its calls, which it removes
// when it finishes.
func TestRunIsolatesOnlyUntrustedRoots(t *testing.T) {
	s := &shared{}
	if got, err := s.isolationOf(Options{}); got != nil || err != nil {
		t.Fatalf("trusted roots: got %v, %v", got, err)
	}

	options := Options{UntrustedRoots: true, ProviderSources: []string{"hashicorp/aws"}}
	first, err := s.isolationOf(options)
	if err != nil || first == nil {
		t.Fatalf("got %v, %v", first, err)
	}
	if again, _ := s.isolationOf(options); again != first {
		t.Errorf("a second call got another isolation")
	}
	if _, err := os.Stat(first.private); err != nil {
		t.Fatal(err)
	}

	s.removeIsolation()

	if _, err := os.Stat(first.private); !os.IsNotExist(err) {
		t.Errorf("%s stays after the run: %v", first.private, err)
	}
}

// Roots that may come from someone else get none of the process's TF_VAR_
// values, as drift's get none: a secret there reaches only roots of the
// user's own.
func TestUntrustedRootsGetNoEnvVars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a shell script stands in for Terraform")
	}
	t.Setenv("TF_VAR_secret", "hunter2")
	t.Setenv("tf_var_lower", "hunter3")
	record := filepath.Join(t.TempDir(), "env")
	bin := filepath.Join(t.TempDir(), "terraform")
	script := "#!/bin/sh\nenv > '" + record + "'\necho '{\"terraform_version\":\"1.9.0\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	isolation, err := newIsolation(t.TempDir(), []string{"hashicorp/aws"})
	if err != nil {
		t.Fatal(err)
	}
	tr := terraformRun{execPath: bin, pluginCacheDir: t.TempDir(), schemas: &tfrun.SchemaCache{}, untrusted: isolation}
	tf, err := tr.in(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tf.Validate(context.Background())
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "TF_DATA_DIR=") {
		t.Fatalf("the stand-in did not run with the isolation:\n%s", got)
	}
	for _, line := range strings.Split(string(got), "\n") {
		if strings.HasPrefix(strings.ToUpper(line), "TF_VAR_") {
			t.Errorf("the child's environment has %s", strings.SplitN(line, "=", 2)[0])
		}
	}
}
