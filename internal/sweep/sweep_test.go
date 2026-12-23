// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package sweep

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// credential is a secret in a known format and the piece of it that must
// not be left anywhere. Made at run time, so that no source file holds one.
type credential struct {
	name, text, piece string
}

func credentials() []credential {
	ghp := "gh" + "p_" + strings.Repeat("a1B2", 9)
	pemBody := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("p", 48)))
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	storageKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 66)))
	sig := "q1W2e3R4t5Y6u7I8o9P0aSdFgHjKlZxCvBnM%3D"
	jwt := "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r"
	slack := "xo" + "xb-1234567890-" + "abcdefghij"
	return []credential{
		{"GitHub token", "token " + ghp + " was rejected", ghp},
		{"JSON Web Token", "bearer " + jwt, jwt},
		{"Slack token", slack, slack},
		{"private key", "-----BEGIN " + "PRIVATE KEY-----\n" + pemBody + "\n-----END " + "PRIVATE KEY-----", pemBody},
		{"AWS access key pair", "AKIA" + "ABCDEFGHIJKLMNOP " + secretKey, secretKey},
		{"Azure storage key", "DefaultEndpointsProtocol=https;AccountName=a;AccountKey=" + storageKey + ";EndpointSuffix=core.windows.net", storageKey},
		{"Azure SAS token", "https://a.blob.core.windows.net/c/b?sv=2022-11-02&sig=" + sig, sig},
		{"password in a URL", "postgres://app:" + "Xk9mPq2LzR8vNw4" + "@db.example.com/app", "Xk9mPq2LzR8vNw4"},
	}
}

func write(t *testing.T, base, rel, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(base, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// jsonOf is a document with the credential in the message of a failure, as
// a cloud's error quotes a value.
func jsonOf(t *testing.T, c credential) string {
	t.Helper()
	b, err := json.MarshalIndent(map[string]any{
		"failures": []string{"service lambda: " + c.text},
		"totals":   map[string]int{"imported": 1},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// Every artefact an import writes is swept: the report, the checkpoints,
// the selection file, the drift report, a root's README. A credential in one
// is replaced, the file keeps its format and its mode, and the next sweep
// finds nothing.
func TestSweepScrubsEveryArtefactAnImportWrites(t *testing.T) {
	for _, c := range credentials() {
		t.Run(c.name, func(t *testing.T) {
			out := t.TempDir()
			artefacts := map[string]string{
				"_reports/report.json":                     jsonOf(t, c),
				"_reports/drift.json":                      jsonOf(t, c),
				".arkwarden-import/checkpoints/aws/a.json": jsonOf(t, c),
				".arkwarden-import/merge/aws/a.json":       jsonOf(t, c),
				"_reports/report.md":                       "# Report\n\n| failure |\n|---|\n| " + strings.ReplaceAll(c.text, "\n", " ") + " |\n",
				"_reports/drift.md":                        "drift: " + strings.ReplaceAll(c.text, "\n", " ") + "\n",
				"_reports/drift.rejected.diff":             "# edit refused\n-old\n+new " + strings.ReplaceAll(c.text, "\n", " ") + "\n",
				"selection.yaml":                           "resources:\n  - id: " + strings.ReplaceAll(c.text, "\n", " ") + "\n",
				"aws/app/README.md":                        "# app\n\n" + strings.ReplaceAll(c.text, "\n", " ") + "\n",
				"aws/app/rejected.hcl":                     "# " + strings.ReplaceAll(c.text, "\n", " ") + "\n",
			}
			for rel, content := range artefacts {
				write(t, out, rel, content, 0o640)
			}

			findings, err := Paths(out, []string{out}, nil)
			if err != nil {
				t.Fatal(err)
			}

			if len(findings) != len(artefacts) {
				t.Fatalf("%d files swept clean, want all %d to hold the credential: %+v", len(artefacts)-len(findings), len(artefacts), findings)
			}
			for _, f := range findings {
				if !f.Scrubbed || len(f.Formats) == 0 {
					t.Errorf("%s: %+v", f.File, f)
				}
				if strings.Contains(f.String(), c.piece) {
					t.Errorf("the finding shows the value: %s", f)
				}
			}
			for rel := range artefacts {
				path := filepath.Join(out, filepath.FromSlash(rel))
				content := read(t, path)
				if strings.Contains(content, c.piece) {
					t.Errorf("%s still holds the credential:\n%s", rel, content)
				}
				if names := secretdetect.FileCredentials(content); len(names) > 0 {
					t.Errorf("%s still holds %v:\n%s", rel, names, content)
				}
				if strings.HasSuffix(rel, ".json") {
					var v any
					if err := json.Unmarshal([]byte(content), &v); err != nil {
						t.Errorf("%s is no longer JSON: %v\n%s", rel, err, content)
					}
				}
				if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o640 {
					t.Errorf("%s: mode %v, %v; want 0640", rel, info.Mode().Perm(), err)
				}
			}
			again, err := Paths(out, []string{out}, nil)
			if err != nil || len(again) != 0 {
				t.Errorf("a second sweep found %+v, %v", again, err)
			}
		})
	}
}

// A value the run knows is a secret goes from the report, whatever it looks
// like, and a JSON document stays valid.
func TestSweepScrubsKnownValues(t *testing.T) {
	out := t.TempDir()
	value := "correct horse battery staple"
	report := write(t, out, "_reports/report.json", `{"failures": ["rejected `+value+`"]}`+"\n", 0o644)
	write(t, out, "_reports/report.md", "failed: "+value+"\n", 0o644)

	findings, err := Paths(out, []string{filepath.Join(out, "_reports")}, []string{value})
	if err != nil {
		t.Fatal(err)
	}

	if len(findings) != 2 {
		t.Fatalf("got %+v", findings)
	}
	for _, rel := range []string{"_reports/report.json", "_reports/report.md"} {
		if got := read(t, filepath.Join(out, filepath.FromSlash(rel))); strings.Contains(got, value) || !strings.Contains(got, secretdetect.Redacted) {
			t.Errorf("%s: %s", rel, got)
		}
	}
	var v any
	if err := json.Unmarshal([]byte(read(t, report)), &v); err != nil {
		t.Errorf("report.json: %v", err)
	}
}

// A JSON document is read as the strings it holds, so a credential JSON
// escaped (the & of a SAS URL as \u0026) is found, and what isn't a
// credential stays as it was, byte for byte.
func TestSweepJSONKeepsItsLayoutAndEscapes(t *testing.T) {
	out := t.TempDir()
	c := credentials()[6] // SAS token
	doc := "{\n  \"url\": \"https://a.blob.core.windows.net/c/b?sv=1\\u0026sig=" + "q1W2e3R4t5Y6u7I8o9P0aSdFgHjKl" + "\",\n  \"note\": \"a < b & c\",\n  \"n\": 1\n}\n"
	path := write(t, out, "_reports/report.json", doc, 0o644)

	findings, err := Paths(out, []string{out}, nil)
	if err != nil || len(findings) != 1 || !findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	got := read(t, path)
	if strings.Contains(got, "q1W2e3") || strings.Contains(got, c.piece) {
		t.Errorf("still there:\n%s", got)
	}
	if !strings.Contains(got, `"note": "a < b & c"`) || !strings.Contains(got, "\n  \"n\": 1\n}\n") {
		t.Errorf("layout changed:\n%s", got)
	}
}

// Configuration is read but never edited: the gate's secrets check owns
// it. A credential in a local module or a root's file is a finding that
// isn't scrubbed, for the caller to fail on.
func TestSweepReportsConfigurationWithoutEditingIt(t *testing.T) {
	for _, c := range credentials() {
		t.Run(c.name, func(t *testing.T) {
			out := t.TempDir()
			config := "resource \"aws_lambda_function\" \"a\" {\n  description = " + hclQuote(c.text) + "\n}\n"
			files := []string{"aws/app/generated.tf", "modules/vpc/main.tf"}
			for _, rel := range files {
				write(t, out, rel, config, 0o644)
			}

			findings, err := Paths(out, []string{out}, nil)
			if err != nil {
				t.Fatal(err)
			}

			if len(findings) != len(files) {
				t.Fatalf("got %+v, want both files", findings)
			}
			for _, f := range findings {
				if f.Scrubbed {
					t.Errorf("%s was edited", f.File)
				}
				if got := read(t, filepath.Join(out, f.File)); got != config {
					t.Errorf("%s changed", f.File)
				}
			}
		})
	}
}

func hclQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// What Terraform keeps for itself is not read, and a clean tree has no
// findings.
func TestSweepSkipsTerraformFilesAndCleanTrees(t *testing.T) {
	out := t.TempDir()
	c := credentials()[0]
	write(t, out, "aws/app/terraform.tfstate", c.text, 0o600)
	write(t, out, "aws/app/.terraform/modules/x/main.tf", c.text, 0o644)
	write(t, out, "aws/app/.terraform.lock.hcl", c.text, 0o644)
	write(t, out, "_reports/report.json", "{\"failures\": [\"service sqs: access denied\"]}\n", 0o644)
	write(t, out, "aws/app/README.md", "# app\n\narn:aws:iam::123456789012:role/app\n", 0o644)

	findings, err := Paths(out, []string{out, filepath.Join(out, "missing")}, nil)
	if err != nil || len(findings) != 0 {
		t.Errorf("got %+v, %v", findings, err)
	}
}

// A file that is called JSON and isn't, or a string with an escape JSON
// doesn't know, is read as text rather than skipped.
func TestSweepReadsAMalformedJSONFileAsText(t *testing.T) {
	out := t.TempDir()
	c := credentials()[0]
	path := write(t, out, "_reports/report.json", "{\"failures\": [\"bad escape \\x "+c.piece+"\"", 0o644)

	findings, err := Paths(out, []string{out}, nil)

	if err != nil || len(findings) != 1 || !findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	if got := read(t, path); strings.Contains(got, c.piece) {
		t.Errorf("still there: %s", got)
	}
}

// The sweep says a file is scrubbed only when it looked again at what it
// wrote and found nothing: a scrubber that leaves a credential behind is a
// finding that isn't scrubbed, which fails the run.
func TestSweepDoesNotCallAFileScrubbedWhileACredentialStays(t *testing.T) {
	was := redactText
	t.Cleanup(func() { redactText = was })
	redactText = func(text string) (string, bool) { return strings.Replace(text, "a", "b", 1), true }
	out := t.TempDir()
	c := credentials()[0]
	for rel, content := range map[string]string{
		"_reports/report.md":   c.text + "\n",
		"_reports/report.json": jsonOf(t, c),
	} {
		write(t, out, rel, content, 0o644)
	}

	findings, err := Paths(out, []string{out}, nil)
	if err != nil || len(findings) != 2 {
		t.Fatalf("%+v, %v", findings, err)
	}
	for _, f := range findings {
		if f.Scrubbed {
			t.Errorf("%s is called scrubbed, and holds the token: %s", f.File, read(t, filepath.Join(out, f.File)))
		}
	}
}

// A key's ID in one string and its secret in another are one credential.
func TestSweepFindsAnAWSKeyPairInTwoStringsOfADocument(t *testing.T) {
	out := t.TempDir()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	path := write(t, out, "_reports/report.json", `{"warnings": ["key `+id+`"], "failures": ["`+secretKey+`"]}`+"\n", 0o644)

	findings, err := Paths(out, []string{out}, nil)

	if err != nil || len(findings) != 1 || !findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	if got := read(t, path); strings.Contains(got, secretKey) {
		t.Errorf("still there: %s", got)
	}
}

// A key's ID after an escape of a JSON string, and its secret in another
// string, are one credential too.
func TestSweepFindsAnIDAfterAnEscapeInAJSONDocument(t *testing.T) {
	out := t.TempDir()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	path := write(t, out, "_reports/report.json", `{"warnings": ["key\n`+id+`"], "failures": ["`+secretKey+`"]}`+"\n", 0o644)

	findings, err := Paths(out, []string{out}, nil)

	if err != nil || len(findings) != 1 || !findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	if got := read(t, path); strings.Contains(got, secretKey) {
		t.Errorf("still there: %s", got)
	}
}

// A credential after a backslash in a Markdown file is found, and replaced
// whole.
func TestSweepReadsBackslashesOfPlainTextAsTheyAre(t *testing.T) {
	out := t.TempDir()
	token := "npm_" + strings.Repeat("a1B2", 9)
	path := write(t, out, "_reports/report.md", "failed: C:\\tools\\"+token+"\n", 0o644)

	findings, err := Paths(out, []string{out}, nil)

	if err != nil || len(findings) != 1 || !findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	if got := read(t, path); strings.Contains(got, token) || strings.Contains(got, "a1B2") {
		t.Errorf("still there: %s", got)
	}
}

// A *.tfvars.json file is variables, as a *.tfvars file is: it is reported,
// and never rewritten.
func TestSweepNeverEditsATFVarsJSONFile(t *testing.T) {
	out := t.TempDir()
	c := credentials()[0]
	content := jsonOf(t, c)
	path := write(t, out, "aws/app/prod.auto.tfvars.json", content, 0o600)

	findings, err := Paths(out, []string{out}, nil)

	if err != nil || len(findings) != 1 || findings[0].Scrubbed {
		t.Fatalf("%+v, %v", findings, err)
	}
	if got := read(t, path); got != content {
		t.Errorf("the file was edited:\n%s", got)
	}
}
