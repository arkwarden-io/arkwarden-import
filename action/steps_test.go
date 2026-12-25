// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// failingBinary stands in for arkwarden-import failing before it wrote any
// report; writingBinary for an import that writes its report and succeeds.
const (
	failingBinary = "#!/usr/bin/env bash\necho 'failed before writing a report' >&2\nexit 1\n"
	writingBinary = "#!/usr/bin/env bash\nprintf '{\"fresh\":true}' > out/_reports/report.json\n"
)

// runStep runs the script of the action step called name, as the runner does
// (bash -e), in a new directory that has the output directory out with the
// files of reports in its report directory, written as "stale", and the
// fake binary. It returns the directory, the step's outcome and its output.
func runStep(t *testing.T, name string, binary string, reports map[string]string, env map[string]string) (dir, out string, err error) {
	t.Helper()
	for _, tool := range []string{"bash", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s isn't installed", tool)
		}
	}
	script, _ := stepOf(t, name)
	dir = t.TempDir()
	reportDir := filepath.Join(dir, "out", "_reports")
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, content := range reports {
		if err := os.WriteFile(filepath.Join(reportDir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "bin", "arkwarden-import")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(binary), 0o755); err != nil {
		t.Fatal(err)
	}
	actionPath, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	// What Check the import wrote for the Import step: one argument a line,
	// ended by a NUL.
	for _, command := range []string{"import", "discover"} {
		if err := os.WriteFile(filepath.Join(dir, "arkwarden-import-"+command+"-args"), []byte(command+"\x00"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"GITHUB_ACTION_PATH=" + actionPath,
		"GITHUB_OUTPUT=" + filepath.Join(dir, "github-output"),
		"GITHUB_STEP_SUMMARY=" + filepath.Join(dir, "summary"),
		"RUNNER_TEMP=" + dir,
		"BINARY=" + bin,
		"OUT=out",
	}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	return dir, buf.String(), err
}

// The steps that write a report remove the one an earlier run left, such as
// one a pull request committed, before they run: a step that fails before it
// writes its own leaves none, so that the Control plane step has nothing of
// an older run to send as this one's.
func TestStepsRemoveTheReportOfAnEarlierRun(t *testing.T) {
	for _, tc := range []struct {
		step  string
		files []string
		env   map[string]string
	}{
		{"Import", []string{"report.json", "report.md"}, map[string]string{"ALLOW_PARTIAL": "false"}},
		{"Drift", []string{"drift.json", "drift.md"}, map[string]string{"DRIFT": "report", "ENGINE": "", "CONFIG": "", "DRIFT_DECISIONS": "", "DRIFT_ACCEPT": "", "ENVIRONMENT": ""}},
		{"Verify", []string{"verify.json"}, map[string]string{"ENGINE": "", "CONFIG": "", "VERIFY_ROOT": ""}},
	} {
		t.Run(tc.step, func(t *testing.T) {
			// Other reports, of the steps that didn't run, stay.
			others := map[string]string{"report.json": "stale", "report.md": "stale", "drift.json": "stale", "drift.md": "stale", "verify.json": "stale"}
			dir, out, err := runStep(t, tc.step, failingBinary, others, tc.env)
			if err == nil {
				t.Fatalf("the step passed although arkwarden-import failed:\n%s", out)
			}
			reports := filepath.Join(dir, "out", "_reports")
			for _, file := range tc.files {
				if _, err := os.Stat(filepath.Join(reports, file)); !os.IsNotExist(err) {
					t.Errorf("%s of the earlier run is still there after the step failed: %v", file, err)
				}
			}
			summary, _ := os.ReadFile(filepath.Join(dir, "summary"))
			if strings.Contains(string(summary), "stale") {
				t.Errorf("the job summary has the report of the earlier run: %q", summary)
			}
			for file := range others {
				if slices.Contains(tc.files, file) {
					continue
				}
				if _, err := os.Stat(filepath.Join(reports, file)); err != nil {
					t.Errorf("the %s step removed %s: %v", tc.step, file, err)
				}
			}
		})
	}
}

// What a step that ran writes is kept.
func TestStepsKeepTheReportTheyWrote(t *testing.T) {
	env := map[string]string{"ALLOW_PARTIAL": "false"}
	dir, out, err := runStep(t, "Import", writingBinary, map[string]string{"report.json": "stale"}, env)
	if err != nil {
		t.Fatalf("the step failed: %v\n%s", err, out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "out", "_reports", "report.json"))
	if err != nil || string(got) != `{"fresh":true}` {
		t.Errorf("report.json: %q, %v; want the one the step wrote", got, err)
	}
}

// A report directory the repository links elsewhere is left alone: nothing
// outside the repository is removed, and the Control plane step refuses the
// link as it did.
func TestStepsLeaveALinkedReportDirectoryAlone(t *testing.T) {
	dir := t.TempDir()
	elsewhere := filepath.Join(dir, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(elsewhere, "report.json")
	if err := os.WriteFile(keep, []byte("not the repository's"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "out", "_reports")); err != nil {
		t.Fatal(err)
	}
	script := `source "$GITHUB_ACTION_PATH/action/output.sh"; discard "$OUT/_reports/report.json"`
	actionPath, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GITHUB_ACTION_PATH=" + actionPath, "GITHUB_OUTPUT=" + filepath.Join(dir, "o"), "OUT=out"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("discard failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("discard removed a file through a link: %v", err)
	}
}

// verify-root's patterns, one a line, are passed to verify as --root=pattern,
// each as one argument, and none when it is empty.
func TestVerifyStepPassesTheRoots(t *testing.T) {
	record := "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > args.txt\n"
	for _, tc := range []struct {
		name, roots string
		want        string
	}{
		{"none", "", "verify\nout\n"},
		{"one", "aws/*/eu-west-2", "verify\nout\n--root=aws/*/eu-west-2\n"},
		{"several, with blank lines and spaces", "  aws/*/eu-west-2 \n\n--engine=x\n aws/*/us-east-1", "verify\nout\n--root=aws/*/eu-west-2\n--root=--engine=x\n--root=aws/*/us-east-1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, out, err := runStep(t, "Verify", record, nil, map[string]string{"ENGINE": "", "CONFIG": "", "VERIFY_ROOT": tc.roots})
			if err != nil {
				t.Fatalf("the step failed: %v\n%s", err, out)
			}
			got, err := os.ReadFile(filepath.Join(dir, "args.txt"))
			if err != nil || string(got) != tc.want {
				t.Errorf("verify's arguments: %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// A second use of the action in a job installs again: gh won't overwrite the
// files of the first, so each install has a directory of its own.
func TestInstallStepTwiceInOneJob(t *testing.T) {
	for _, tool := range []string{"bash", "tar", "awk"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s isn't installed", tool)
		}
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("neither sha256sum nor shasum is installed")
		}
	}
	script, _ := stepOf(t, "Install arkwarden-import")
	dir := t.TempDir()

	// A release: an archive with the binary, and the checksum file that lists it.
	release := filepath.Join(dir, "release")
	if err := os.MkdirAll(release, 0o755); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho arkwarden-import\n"
	if err := tw.WriteHeader(&tar.Header{Name: "arkwarden-import", Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	const name = "arkwarden-import_0.1.0_aws_linux_amd64.tar.gz"
	files := map[string][]byte{
		name:                                archive.Bytes(),
		"arkwarden-import_0.1.0_SHA256SUMS": []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(archive.Bytes()), name)),
		"arkwarden-import_0.1.0_SHA256SUMS.sigstore.json": []byte("{}"),
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(release, file), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// gh, which refuses to overwrite a file as the real one does, and cosign.
	tools := filepath.Join(dir, "tools")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	gh := `#!/usr/bin/env bash
if [[ "$1" == api ]]; then echo 0123456789abcdef0123456789abcdef01234567; exit 0; fi
shift 2
dest=
pats=()
while (($#)); do
  case "$1" in
    -D) dest=$2; shift 2 ;;
    -p) pats+=("$2"); shift 2 ;;
    *) shift ;;
  esac
done
for p in "${pats[@]}"; do
  if [[ -e "$dest/$p" ]]; then echo "file exists: $dest/$p" >&2; exit 1; fi
  cp "$RELEASE/$p" "$dest/$p"
done
`
	if err := os.WriteFile(filepath.Join(tools, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "cosign"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	temp := filepath.Join(dir, "temp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	githubPath := filepath.Join(dir, "github-path")
	for use := 1; use <= 2; use++ {
		cmd := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH"),
			"HOME=" + dir,
			"RUNNER_TEMP=" + temp,
			"RUNNER_OS=Linux",
			"RUNNER_ARCH=X64",
			"GITHUB_PATH=" + githubPath,
			"RELEASE=" + release,
			"VERSION=v0.1.0",
			"PROVIDER=aws",
			"GH_TOKEN=x",
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("use %d of the action failed to install: %v\n%s", use, err, out)
		}
	}
	added, err := os.ReadFile(githubPath)
	if err != nil {
		t.Fatal(err)
	}
	dirs := strings.Fields(string(added))
	if len(dirs) != 2 || dirs[0] == dirs[1] {
		t.Fatalf("PATH got %q; want two different directories", dirs)
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "arkwarden-import")); err != nil {
			t.Errorf("no binary in %s: %v", d, err)
		}
	}
}
