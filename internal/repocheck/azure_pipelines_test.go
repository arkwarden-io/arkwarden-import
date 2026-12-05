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
	doc := readYAML(t, azurePipelinesTemplate)
	steps, ok := field(t, doc, "steps").([]any)
	if !ok {
		t.Fatal("the template has no steps")
	}
	for _, step := range steps {
		m, _ := step.(map[string]any)
		if name, _ := m["displayName"].(string); name == "Verify the arkwarden-import image" {
			script, _ := m["bash"].(string)
			return script
		}
	}
	t.Fatal("no verify step")
	return ""
}

// What cosign checks and what the import runs must be the digest of the
// image that was pulled, not the tag, which can point elsewhere by the
// time the check and the run resolve it.
func TestAzurePipelinesVerifiesAndRunsTheDigest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeDocker), 0o755); err != nil {
		t.Fatal(err)
	}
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
	bin := t.TempDir()
	noDigest := strings.Replace(fakeDocker, `echo "ghcr.io/arkwarden-io/arkwarden-import@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `echo "other.example/image@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, 1)
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(noDigest), 0o755); err != nil {
		t.Fatal(err)
	}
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
