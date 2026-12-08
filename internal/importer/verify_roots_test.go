// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/driftpolicy"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// --root checks the roots whose path, or a directory it is in, matches a
// pattern, and a pattern no root matches is an error.
func TestSelectVerifyRoots(t *testing.T) {
	t.Parallel()
	out := driftOutput(t, "aws/1/eu-west-2", "aws/1/global", "aws/2/eu-west-2")
	for name, tc := range map[string]struct {
		patterns []string
		want     []string
	}{
		"every root":       {nil, []string{"aws/1/eu-west-2", "aws/1/global", "aws/2/eu-west-2"}},
		"a pattern":        {[]string{"aws/*/eu-west-2"}, []string{"aws/1/eu-west-2", "aws/2/eu-west-2"}},
		"a directory":      {[]string{"aws/1"}, []string{"aws/1/eu-west-2", "aws/1/global"}},
		"more than one":    {[]string{"aws/2/*", "aws/1/global"}, []string{"aws/1/global", "aws/2/eu-west-2"}},
		"none, then error": {[]string{"azure/*"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			roots, err := selectVerifyRoots(out, out, tc.patterns)
			if tc.want == nil {
				if err == nil || !strings.Contains(err.Error(), "matches --root azure/*") {
					t.Errorf("got %v, want the pattern no root matches named", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range roots {
				got = append(got, relativePath(out, r))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVerifyRejectsABadRootPattern(t *testing.T) {
	t.Parallel()
	err := Verify(context.Background(), VerifyOptions{Out: driftOutput(t, "aws/1/eu-west-2"), Engine: EngineTerraform, Format: FormatText, Roots: []string{"aws/["}}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--root") {
		t.Errorf("got %v, want a --root error", err)
	}
}

// With RootsDigest, verify checks no root unless the roots still have it
// once the output directory is locked, before it looks for Terraform.
func TestVerifyChecksTheRootsDigest(t *testing.T) {
	t.Parallel()
	out := driftOutput(t, "aws/1/eu-west-2")
	digest, err := driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "aws", "1", "eu-west-2", "x.tf"), []byte("data \"external\" \"x\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	options := VerifyOptions{Out: out, Engine: EngineTerraform, Format: FormatText, RootsDigest: digest, TerraformPath: filepath.Join(t.TempDir(), "no-terraform")}

	err = Verify(context.Background(), options, &bytes.Buffer{})

	if err == nil || !strings.Contains(err.Error(), "changed since they were checked") {
		t.Errorf("got %v, want the roots refused", err)
	}
	// Roots as confirmed go on to look for Terraform.
	options.RootsDigest, err = driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(context.Background(), options, &bytes.Buffer{}); err == nil || strings.Contains(err.Error(), "changed since they were checked") {
		t.Errorf("got %v, want the roots accepted and Terraform not found", err)
	}
}

// The copy verify checks has the files Terraform reads and each README,
// which the output standard wants in every local module, and no state: its
// plans run without one.
func TestConfirmedRootsCopyReadmesForVerify(t *testing.T) {
	t.Parallel()
	out := driftOutput(t, "aws/1/eu-west-2")
	files := map[string]string{
		"modules/queue_a1b2c3/main.tf":      "# module\n",
		"modules/queue_a1b2c3/README.md":    "# queue\n",
		"aws/1/eu-west-2/terraform.tfstate": "{}",
		"aws/1/eu-west-2/notes.txt":         "not read",
	}
	for name, content := range files {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	digest, err := driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}

	confirmed, err := copyConfirmedRoots(out, digest, confirmedCopy{readmes: true})
	if err != nil {
		t.Fatal(err)
	}
	defer confirmed.remove()

	for name, want := range map[string]bool{
		"modules/queue_a1b2c3/main.tf":      true,
		"modules/queue_a1b2c3/README.md":    true,
		"aws/1/eu-west-2/terraform.tfstate": false,
		"aws/1/eu-west-2/notes.txt":         false,
	} {
		_, err := os.Stat(filepath.Join(confirmed.copy, filepath.FromSlash(name)))
		if got := err == nil; got != want {
			t.Errorf("%s in the copy: %v, want %v", name, got, want)
		}
	}
}

// A README is copied as an empty file whatever it holds, and one that is a
// link is not copied: its content, or a file it leads to, never reaches the
// copy.
func TestCopyConfirmedRootsDoesNotReadReadmes(t *testing.T) {
	t.Parallel()
	out := driftOutput(t, "aws/1/eu-west-2")
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("token"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"modules/a/main.tf": "# module\n", "modules/a/README.md": "api_key = hunter2\n", "modules/b/main.tf": "# module\n"} {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(secret, filepath.Join(out, "modules", "b", "README.md")); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	digest, err := driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, err := copyConfirmedRoots(out, digest, confirmedCopy{readmes: true})
	if err != nil {
		t.Fatal(err)
	}
	defer confirmed.remove()
	got, err := os.ReadFile(filepath.Join(confirmed.copy, "modules", "a", "README.md"))
	if err != nil || len(got) != 0 {
		t.Errorf("README of a in the copy: %q (%v), want an empty file", got, err)
	}
	if _, err := os.Lstat(filepath.Join(confirmed.copy, "modules", "b", "README.md")); err == nil {
		t.Error("a README that is a link was copied")
	}
}

// verify.json and --format json list the changes a failing plan has, with
// what it does to each, beside the checks.
func TestVerifiedRootListsThePlanChanges(t *testing.T) {
	t.Parallel()
	_, schema := verifySchemaDoc(t)
	results := []verifiedRoot{{
		Path:   "aws/1/eu-west-2",
		Checks: []report.Check{{Name: gate.CheckPlan, Details: []string{"aws_s3_bucket.logs: update (tags)"}}},
		Changes: []report.VerifyChange{
			{Address: "aws_s3_bucket.logs", Actions: []string{"update"}, Attributes: []string{"tags"}},
			{Address: "aws_sqs_queue.jobs", Actions: []string{"delete", "create"}},
		},
	}}
	content, err := marshalVerified(results)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateVerifyJSON(t, schema, content); err != nil {
		t.Errorf("%v\n%s", err, content)
	}
	var got []struct {
		Changes []report.VerifyChange `json:"changes"`
	}
	if err := json.Unmarshal(content, &got); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Changes, results[0].Changes) {
		t.Errorf("changes %+v (%v), want %+v", got, err, results[0].Changes)
	}
}

// Roots the user confirmed that are gone when verify runs are refused, as
// drift refuses them, never reported as "nothing to check".
func TestVerifyRefusesConfirmedRootsThatAreGone(t *testing.T) {
	out := driftOutput(t, "aws/1/eu-west-2")
	digest, err := driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(out, "aws")); err != nil {
		t.Fatal(err)
	}
	empty, err := driftpolicy.ReadRoots(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]string{"the digest of the roots": digest, "the digest of none": empty} {
		var w bytes.Buffer
		options := VerifyOptions{Out: out, Engine: EngineTerraform, Format: FormatText, RootsDigest: d, TerraformPath: filepath.Join(t.TempDir(), "no-terraform")}
		err := Verify(context.Background(), options, &w)
		if err == nil || strings.Contains(w.String(), "nothing to check") {
			t.Errorf("%s: got %v, %q, want the run refused", name, err, w.String())
		}
	}
}
