// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeYq stands in for mikefarah's yq: it answers --version, and prints the
// JSON of the resources the test gave it for any other call. brokenYq is a
// yq of another kind.
const (
	fakeYq   = "#!/usr/bin/env bash\nif [[ \"$1\" == --version ]]; then echo 'yq (https://github.com/mikefarah/yq/) version v4.44.1'; exit 0; fi\ncat \"$FAKE_RESOURCES\"\n"
	brokenYq = "#!/usr/bin/env bash\necho 'yq 3.4.1 (kislyuk)'\n"
)

const discoveredResources = `[
  {"type":"aws_vpc","id":"vpc-1","scope":"aws/111111111111/eu-west-2","include":true},
  {"type":"aws_subnet","id":"subnet-1","scope":"aws/111111111111/eu-west-2","include":true,"new":true},
  {"type":"aws_subnet","id":"subnet-2","scope":"aws/111111111111/eu-west-2","include":false,"reason":"default"},
  {"type":"aws_s3_bucket","id":"b","scope":"aws/111111111111/us-east-1","include":true,"new":true},
  {"type":"aws_iam_role","id":"r","scope":"aws/111111111111/global","include":false}
]`

// discoverDetails runs pull-request-details.sh for a discover run in a new
// directory that has the out directory with the inventory discover saved, and
// the selection file, and returns the outputs, the body and the log.
func discoverDetails(t *testing.T, yq string, extra map[string]string, prepare func(dir string)) (dir string, outputs map[string]string, addPaths []string, body, log string, err error) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq isn't installed")
	}
	dir = t.TempDir()
	for file, content := range map[string]string{
		"out/.arkwarden-import/inventory/aws.json": "{}",
		"out/.gitignore": ".arkwarden-import/\n",
		"selection.yaml": "version: 1\n",
		"main.tf":        "",
	} {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	temp := filepath.Join(dir, "tmp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	resources := filepath.Join(dir, "resources.json")
	if err := os.WriteFile(resources, []byte(discoveredResources), 0o644); err != nil {
		t.Fatal(err)
	}
	// The directory of the fake comes first, and shadows a yq the machine has.
	path := bin + string(os.PathListSeparator) + os.Getenv("PATH")
	if yq != "" {
		if err := os.WriteFile(filepath.Join(bin, "yq"), []byte(yq), 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		path = os.Getenv("PATH")
		if _, err := exec.LookPath("yq"); err == nil {
			if err := os.WriteFile(filepath.Join(bin, "yq"), []byte("#!/usr/bin/env bash\nexit 127\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			path = bin + string(os.PathListSeparator) + path
		}
	}
	if prepare != nil {
		prepare(dir)
	}
	script, err := filepath.Abs("pull-request-details.sh")
	if err != nil {
		t.Fatal(err)
	}
	githubOutput := filepath.Join(dir, "github-output")
	cmd := exec.CommandContext(t.Context(), "bash", script)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + path, "RUNNER_TEMP=" + temp, "GITHUB_OUTPUT=" + githubOutput, "FAKE_RESOURCES=" + resources,
		"IMPORT=false", "DRIFT=off", "DISCOVER=true", "OUT=out", "SELECTION=selection.yaml",
	}
	for k, v := range extra {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	data, _ := os.ReadFile(githubOutput)
	outputs = map[string]string{}
	lines := strings.Split(string(data), "\n")
	for i := 0; i < len(lines); i++ {
		name, value, _ := strings.Cut(lines[i], "=")
		if before, delimiter, ok := strings.Cut(lines[i], "<<"); ok {
			for i++; i < len(lines) && lines[i] != delimiter; i++ {
				addPaths = append(addPaths, lines[i])
			}
			outputs[before] = strings.Join(addPaths, "\n")
			continue
		}
		outputs[name] = value
	}
	got, _ := os.ReadFile(filepath.Join(temp, "arkwarden-import-pull-request.md"))
	return dir, outputs, addPaths, string(got), buf.String(), err
}

// A discover run's pull request is the review of the selection file: its own
// title, commit and branch, and it adds the selection file and not the out
// directory, with the inventory discover saved in it.
func TestDiscoverPullRequestCarriesTheSelectionFileOnly(t *testing.T) {
	for _, tc := range []struct {
		name, selection string
	}{
		{"default", ""},
		{"named", "review/discovered.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.selection
			if want == "" {
				want = "selection.yaml"
			}
			env := map[string]string{"SELECTION": tc.selection}
			if tc.selection == "" {
				env["SELECTION"] = ""
			}
			dir, outputs, addPaths, body, log, err := discoverDetails(t, fakeYq, env, func(dir string) {
				if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(want)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, want), []byte("version: 1\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			})
			if err != nil {
				t.Fatalf("failed: %v\n%s", err, log)
			}
			for name, want := range map[string]string{
				"title":          "Review the resources arkwarden-import discovered",
				"commit-message": "chore: record the resources arkwarden-import discovered for review",
				"branch":         "arkwarden-import/discover",
			} {
				if outputs[name] != want {
					t.Errorf("%s is %q, want %q", name, outputs[name], want)
				}
			}
			if len(addPaths) != 1 || addPaths[0] != want {
				t.Errorf("add-paths is %q, want only %q", addPaths, want)
			}
			if !strings.Contains(body, "`"+want+"`") || !strings.Contains(body, "selection: "+want) {
				t.Errorf("the body doesn't name %s:\n%s", want, body)
			}
			if git, err := exec.LookPath("git"); err == nil {
				// What git commits of those paths, as create-pull-request and
				// commit.sh add them: the selection file, no more.
				staged := stagedBy(t, git, dir, addPaths)
				if staged != want {
					t.Errorf("git adds %q, want only %q", staged, want)
				}
			}
		})
	}
}

// stagedBy runs git add on the paths in a repository of dir, which holds the
// out directory and its inventory too, and returns the staged files.
func stagedBy(t *testing.T, git, dir string, paths []string) string {
	t.Helper()
	run := func(args ...string) string {
		cmd := exec.CommandContext(t.Context(), git, args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "--quiet")
	run(append([]string{"add", "--all", "--"}, paths...)...)
	return run("diff", "--cached", "--name-only")
}

// The body counts the entries of each scope, and what is left out of it when
// the tools to count them are missing.
func TestDiscoverPullRequestBody(t *testing.T) {
	t.Run("a table by scope", func(t *testing.T) {
		_, _, _, body, log, err := discoverDetails(t, fakeYq, nil, nil)
		if err != nil {
			t.Fatalf("failed: %v\n%s", err, log)
		}
		if !strings.HasPrefix(body, "> Commits pushed to this branch are overwritten at the next run") {
			t.Errorf("the body doesn't start with the warning:\n%s", body)
		}
		for _, want := range []string{
			"| Scope | Included | Excluded | New |",
			"| aws/111111111111/eu-west-2 | 2 | 1 | 1 |",
			"| aws/111111111111/global | 0 | 1 | 0 |",
			"| aws/111111111111/us-east-1 | 1 | 0 | 1 |",
			"| **Total** | 3 | 2 | 2 |",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the body has no %q:\n%s", want, body)
			}
		}
	})
	for name, yq := range map[string]string{"without yq": "", "with another yq": brokenYq} {
		t.Run(name, func(t *testing.T) {
			_, _, addPaths, body, log, err := discoverDetails(t, yq, nil, nil)
			if err != nil {
				t.Fatalf("failed: %v\n%s", err, log)
			}
			if strings.Contains(body, "| Scope |") || !strings.Contains(body, "`selection.yaml`") {
				t.Errorf("want the text without a table:\n%s", body)
			}
			if !strings.Contains(log, "::warning::") || len(addPaths) != 1 {
				t.Errorf("want a warning and the selection file only (%q):\n%s", addPaths, log)
			}
		})
	}
}

// A selection file the repository links elsewhere, or that discover didn't
// write, isn't opened as a pull request.
func TestDiscoverPullRequestRefusesWhatIsNoSelectionFile(t *testing.T) {
	for name, prepare := range map[string]func(dir string){
		"a link": func(dir string) {
			_ = os.Remove(filepath.Join(dir, "selection.yaml"))
			if err := os.Symlink("/proc/self/environ", filepath.Join(dir, "selection.yaml")); err != nil {
				t.Fatal(err)
			}
		},
		"no file": func(dir string) { _ = os.Remove(filepath.Join(dir, "selection.yaml")) },
	} {
		t.Run(name, func(t *testing.T) {
			_, outputs, _, _, log, err := discoverDetails(t, fakeYq, nil, prepare)
			if err == nil || !strings.Contains(log, "::error::") || outputs["add-paths"] != "" {
				t.Errorf("want a failure with no add-paths: %v, %v\n%s", err, outputs, log)
			}
		})
	}
}

// An import's pull request is as it was: the out directory, and no selection
// file, whatever the selection input is.
func TestImportPullRequestIgnoresTheSelection(t *testing.T) {
	_, outputs, addPaths, _, log, err := discoverDetails(t, fakeYq, map[string]string{"DISCOVER": "false", "IMPORT": "true"}, nil)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, log)
	}
	if outputs["branch"] != "arkwarden-import/import" || len(addPaths) != 1 || addPaths[0] != "out" {
		t.Errorf("branch %q, add-paths %q; want arkwarden-import/import and out", outputs["branch"], addPaths)
	}
}
