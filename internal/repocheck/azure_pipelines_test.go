// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const azurePipelinesTemplate = "ci/azure-pipelines/arkwarden-import.yml"

// fakeDocker stands in for Docker in the template's verify step: the image
// it pulled has the digest below. It logs everything it is asked, so that
// the test sees which reference cosign checks and which one the next step
// is told to run.
const fakeDocker = `#!/usr/bin/env bash
dir=$(dirname "$0")
echo "docker $*" >> "$dir/log"
case $1 in
  pull)
    echo pulled > "$dir/pulled"
    ;;
  image)
    # inspect: the digest of what pull stored locally
    echo "ghcr.io/arkwarden-io/arkwarden-import@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    ;;
  run)
    ;;
esac
`

// verifyStep returns the script of the template's step that verifies the
// image.
func verifyStep(t *testing.T) string {
	t.Helper()
	script, _ := templateStep(t, "Verify the arkwarden-import image")["bash"].(string)
	return script
}

// templateStep returns the template's step with that display name.
func templateStep(t *testing.T, displayName string) map[string]any {
	t.Helper()
	doc := readYAML(t, azurePipelinesTemplate)
	steps, ok := field(t, doc, "steps").([]any)
	if !ok {
		t.Fatal("the template has no steps")
	}
	for _, step := range steps {
		m, _ := step.(map[string]any)
		if name, _ := m["displayName"].(string); name == displayName {
			return m
		}
	}
	t.Fatalf("no step %q", displayName)
	return nil
}

// fakeGit answers ls-remote as for an annotated tag: the tag object, then
// the commit it names.
const fakeGit = `#!/usr/bin/env bash
echo "git $*" >> "$(dirname "$0")/log"
printf '%s\t%s\n' 1111111111111111111111111111111111111111 refs/tags/v0.1.0
printf '%s\t%s\n' 2222222222222222222222222222222222222222 'refs/tags/v0.1.0^{}'
`

// fakeTools puts the scripts in a new directory, which goes first on PATH so
// that a test needs no Docker, network or release tag.
func fakeTools(t *testing.T, docker, git string) string {
	t.Helper()
	bin := t.TempDir()
	for tool, script := range map[string]string{"docker": docker, "git": git} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// A signature verifies only for the commit of the requested release's tag,
// so that another release's image under this tag is refused.
func TestAzurePipelinesBindsTheSignatureToTheReleaseCommit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	for name, c := range map[string]struct {
		git  string
		want string
	}{
		"annotated tag": {fakeGit, "2222222222222222222222222222222222222222"},
		"lightweight tag": {strings.Replace(fakeGit, `printf '%s\t%s\n' 2222222222222222222222222222222222222222 'refs/tags/v0.1.0^{}'`, "", 1),
			"1111111111111111111111111111111111111111"},
		"no such tag": {"#!/usr/bin/env bash\n", ""},
	} {
		bin := fakeTools(t, fakeDocker, c.git)
		cmd := exec.CommandContext(t.Context(), "bash", "-c", verifyStep(t))
		cmd.Dir = t.TempDir()
		cmd.Env = append(os.Environ(),
			"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"ARKWARDEN_IMPORT_VERSION=v0.1.0",
			"ARKWARDEN_IMPORT_PROVIDER=aws",
			"COSIGN_IMAGE=cosign",
		)
		out, err := cmd.CombinedOutput()
		logged, _ := os.ReadFile(filepath.Join(bin, "log"))
		if c.want == "" {
			if err == nil || strings.Contains(string(logged), " verify ") {
				t.Errorf("%s: the step must stop before verifying:\n%s%s", name, out, logged)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: the step failed: %v\n%s", name, err, out)
		}
		if flag := "--certificate-github-workflow-sha " + c.want; !strings.Contains(string(logged), flag) {
			t.Errorf("%s: cosign must get %q:\n%s", name, flag, logged)
		}
	}
}

// The import's output holds text read from the cloud: the agent must find no
// logging command in it, and the exit code must stay the import's.
func TestAzurePipelinesImportOutputIssuesNoCommands(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	step := templateStep(t, "Import with arkwarden-import")
	if target, _ := step["target"].(map[string]any); target["settableVariables"] != "none" {
		t.Errorf("the import step must set no variables, got target %v", step["target"])
	}
	script, _ := step["bash"].(string)
	bin := t.TempDir()
	const docker = `#!/usr/bin/env bash
echo "a ##vso[task.setvariable variable=MARKER]1 b"
echo "##VSO[task.prependpath]marker" >&2
echo "##[error]marker"
exit 7
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(docker), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"BUILD_SOURCESDIRECTORY="+cmd.Dir,
		"ARKWARDEN_IMPORT_IMAGE=image",
		"ARKWARDEN_IMPORT_PROVIDER=aws",
		"ARKWARDEN_IMPORT_ARGS=--all",
		"ARKWARDEN_IMPORT_OUT=infrastructure",
		"ARKWARDEN_IMPORT_MODE=import",
		"ARKWARDEN_IMPORT_ALLOW_PARTIAL=False",
	)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 7 {
		t.Errorf("the step must exit with the import's code 7: %v\n%s", err, out)
	}
	// Only the step's own line may be a command.
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "##vso[task.logissue type=error]arkwarden-import exited with 7") {
			continue
		}
		if lower := strings.ToLower(line); strings.Contains(lower, "##vso[") || strings.Contains(lower, "##[") {
			t.Errorf("a logging command reached the log: %s", line)
		}
	}
	if !strings.Contains(string(out), "task.setvariable variable=MARKER") {
		t.Errorf("the import's output is lost:\n%s", out)
	}
}

// What cosign checks and what the import runs must be the digest of the
// image that was pulled, not the tag, which can point elsewhere by the
// time the check and the run resolve it.
func TestAzurePipelinesVerifiesAndRunsTheDigest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	bin := fakeTools(t, fakeDocker, fakeGit)
	cmd := exec.CommandContext(t.Context(), "bash", "-c", verifyStep(t))
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"ARKWARDEN_IMPORT_VERSION=v0.1.0",
		"ARKWARDEN_IMPORT_PROVIDER=aws",
		"COSIGN_IMAGE=ghcr.io/sigstore/cosign/cosign:v2.4.1@sha256:b03690aa52bfe94054187142fba24dc54137650682810633901767d8a3e15b31",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the step failed: %v\n%s", err, out)
	}
	const digestRef = "ghcr.io/arkwarden-io/arkwarden-import@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if want := "##vso[task.setvariable variable=ARKWARDEN_IMPORT_IMAGE]" + digestRef; !strings.Contains(string(out), want) {
		t.Errorf("the image the next step runs must be the digest %s; output:\n%s", digestRef, out)
	}
	logged, err := os.ReadFile(filepath.Join(bin, "log"))
	if err != nil {
		t.Fatal(err)
	}
	var verified bool
	for _, line := range strings.Split(string(logged), "\n") {
		if strings.HasPrefix(line, "docker run") && strings.Contains(line, " verify ") {
			verified = true
			if !strings.Contains(line, " verify "+digestRef+" ") {
				t.Errorf("cosign must verify the digest, not the tag: %s", line)
			}
		}
	}
	if !verified {
		t.Errorf("cosign never ran:\n%s", logged)
	}
}

// With no digest to name, the step stops: it never falls back to the tag.
func TestAzurePipelinesStopsWithoutADigest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	noDigest := strings.Replace(fakeDocker, `echo "ghcr.io/arkwarden-io/arkwarden-import@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `echo "other.example/image@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, 1)
	bin := fakeTools(t, noDigest, fakeGit)
	cmd := exec.CommandContext(t.Context(), "bash", "-c", verifyStep(t))
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"ARKWARDEN_IMPORT_VERSION=v0.1.0",
		"ARKWARDEN_IMPORT_PROVIDER=aws",
		"COSIGN_IMAGE=ghcr.io/sigstore/cosign/cosign:v2.4.1@sha256:b03690aa52bfe94054187142fba24dc54137650682810633901767d8a3e15b31",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the step must fail without a digest of the repository's image:\n%s", out)
	}
	logged, _ := os.ReadFile(filepath.Join(bin, "log"))
	if strings.Contains(string(logged), " verify ") {
		t.Errorf("nothing may be verified or run by tag:\n%s", logged)
	}
}

// The image that checks the signature is named by digest too: a tag of it
// could be moved to one that approves anything.
func TestAzurePipelinesPinsCosignByDigest(t *testing.T) {
	doc := readYAML(t, azurePipelinesTemplate)
	params, _ := field(t, doc, "parameters").([]any)
	for _, p := range params {
		m, _ := p.(map[string]any)
		if m["name"] != "cosignImage" {
			continue
		}
		def, _ := m["default"].(string)
		if !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(def) {
			t.Errorf("cosignImage must default to an image named by digest, got %q", def)
		}
		return
	}
	t.Fatal("the template has no cosignImage parameter")
}
