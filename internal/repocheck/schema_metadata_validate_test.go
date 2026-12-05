// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const schemaMetadataValidateScript = ".github/scripts/schema-metadata-validate.sh"

// gz returns the gzip of text.
func gz(t *testing.T, text string) string {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// generatorFile is a provider's file as the generator writes it, with the
// release version.
func generatorFile(provider, version string) string {
	return `{"provider":"registry.terraform.io/hashicorp/` + provider + `","version":"` + version + `","resources":{` + "\n" +
		`"` + provider + `_thing":{}` + "\n}}\n"
}

// artifact writes the files of a schema-metadata artifact in a scratch
// directory and returns it: the three providers' files at the given
// releases, and a NOTICE.
func artifact(t *testing.T, releases map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "schema-metadata")
	metadata := filepath.Join(dir, "internal", "catalogue", "schemameta")
	if err := os.MkdirAll(metadata, 0o755); err != nil {
		t.Fatal(err)
	}
	for provider, version := range releases {
		if err := os.WriteFile(filepath.Join(metadata, provider+".json.gz"), []byte(gz(t, generatorFile(provider, version))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "NOTICE"), []byte("notice\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

var cleanReleases = map[string]string{"aws": "6.70.0", "azurerm": "4.1.0", "google": "7.2.3"}

func TestSchemaMetadataValidateAcceptsTheGeneratorsFiles(t *testing.T) {
	repo := newRepositoryFixture(t)
	repo.install(schemaMetadataValidateScript)
	dir := artifact(t, cleanReleases)
	output := repo.runScript(schemaMetadataValidateScript, 0, "aws 6.70.0, azurerm 4.1.0, google 7.2.3\n", dir)
	if output != "aws 6.70.0, azurerm 4.1.0, google 7.2.3\n" {
		t.Errorf("output = %q: it must be the releases and nothing else, for the title", output)
	}
}

// A release that is not three numbers must fail the job, whatever it
// holds: a carriage return in it would split a line of GITHUB_ENV.
func TestSchemaMetadataValidateRejectsAReleaseThatIsNotAVersion(t *testing.T) {
	for _, tt := range []struct{ name, version string }{
		{"carriage return", "1.0.0\rBASH_ENV=/tmp/x"},
		{"line feed", "1.0.0\nBASH_ENV=/tmp/x"},
		{"a suffix", "1.0.0-rc.1"},
		{"a prefix", "v1.0.0"},
		{"two numbers", "1.0"},
		{"empty", ""},
		{"a space", "1.0.0 "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepositoryFixture(t)
			repo.install(schemaMetadataValidateScript)
			releases := map[string]string{"aws": "6.70.0", "azurerm": "4.1.0", "google": tt.version}
			dir := artifact(t, releases)
			repo.runScript(schemaMetadataValidateScript, 1, "::error::the first line of internal/catalogue/schemameta/google.json.gz is not the generator's", dir)
		})
	}
}

func TestSchemaMetadataValidateRejectsAnotherProvidersLine(t *testing.T) {
	repo := newRepositoryFixture(t)
	repo.install(schemaMetadataValidateScript)
	dir := artifact(t, cleanReleases)
	other := filepath.Join(dir, "internal", "catalogue", "schemameta", "aws.json.gz")
	if err := os.WriteFile(other, []byte(gz(t, generatorFile("google", "6.70.0"))), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.runScript(schemaMetadataValidateScript, 1, "aws.json.gz is not the generator's", dir)
}

func TestSchemaMetadataValidateRejectsFilesTheGeneratorNeverWrites(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mutate  func(t *testing.T, dir string)
		message string
	}{
		{"an extra file", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "internal", "catalogue", "schemameta", "evil.json.gz"), gz(t, "x"))
		}, "unexpected file: internal/catalogue/schemameta/evil.json.gz"},
		{"a script", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "env.sh"), "echo hi\n")
		}, "unexpected file: env.sh"},
		{"a directory", func(t *testing.T, dir string) {
			if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "unexpected directory: scripts"},
		{"a link", func(t *testing.T, dir string) {
			if err := os.Symlink("/etc/passwd", filepath.Join(dir, "NOTICE.link")); err != nil {
				t.Skip("no symbolic links here")
			}
		}, "holds a link: NOTICE.link"},
		{"a name that would start a workflow command", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "x\n::set-output name=a::b"), "x")
		}, "unexpected file: $'x\\n::set-output"},
		{"a missing provider", func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "internal", "catalogue", "schemameta", "google.json.gz")); err != nil {
				t.Fatal(err)
			}
		}, "no internal/catalogue/schemameta/google.json.gz"},
		{"a file that is not gzip", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "internal", "catalogue", "schemameta", "aws.json.gz"), generatorFile("aws", "6.70.0"))
		}, "aws.json.gz is not valid gzip"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := newRepositoryFixture(t)
			repo.install(schemaMetadataValidateScript)
			dir := artifact(t, cleanReleases)
			tt.mutate(t, dir)
			output := repo.runScript(schemaMetadataValidateScript, 1, tt.message, dir)
			// Whatever the artifact names, no line of the output may be a
			// workflow command of its own.
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "::") && !strings.HasPrefix(line, "::error::") {
					t.Errorf("output line %q is a workflow command", line)
				}
			}
		})
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The job with the write token must check the artifact before it copies
// anything out of it, and take the title and the NOTICE from the checked
// files, not from the artifact's own text.
func TestSchemaMetadataWorkflowChecksTheArtifactFirst(t *testing.T) {
	doc := readYAML(t, ".github/workflows/schema-metadata.yml")
	steps, ok := field(t, doc, "jobs", "pull-request", "steps").([]any)
	if !ok {
		t.Fatal("the pull-request job has no steps")
	}
	var run string
	for _, step := range steps {
		if name, _ := field(t, step, "name").(string); name == "Commit it" {
			run, _ = field(t, step, "run").(string)
		}
	}
	if run == "" {
		t.Fatal("no Commit it step")
	}
	validate := strings.Index(run, "schema-metadata-validate.sh")
	copyFiles := strings.Index(run, "cp ")
	if validate < 0 || copyFiles < 0 || validate > copyFiles {
		t.Errorf("the step must run schema-metadata-validate.sh before it copies a file out of the artifact:\n%s", run)
	}
	if strings.Contains(run, "schema-metadata/NOTICE") {
		t.Error("the NOTICE must be made from the checked files, not copied from the artifact")
	}
}
