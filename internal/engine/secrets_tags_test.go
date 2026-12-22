// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// The tag and label leak vector docs/output.md admits ("That is a
// limit"). A value in a credential format never stays, whichever tag holds
// it; a tag named after a secret is a secret; a random value under an
// innocent tag name, or a password under a tag that only mentions one
// (`token_type`), stays in the code. The test pins both halves, so that a
// change to the documented limit shows in a diff.
func TestTagValuesCredentialFormatsAndNames(t *testing.T) {
	jwt := "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r"
	hex40 := "3f9a1c7e5b2d4a8f90c6e1b7d3a5f2c4e8b0a9d1"
	plainPassword := "Tr0ub4dor.3-horse-staple"
	namedPassword := "Zq8!vLm2#pRw9xKs"

	cases := []struct {
		name, tag, value string
		// moved is true when the value must not be written (a variable
		// holds it instead).
		moved bool
		// accepted marks the documented limit: the value stays in the code.
		accepted bool
	}{
		{"jwt under description", "description", jwt, true, false},
		{"jwt under an innocent tag", "note", jwt, true, false},
		{"password under a tag named db_password", "db_password", namedPassword, true, false},
		{"api token tag name", "ApiToken", namedPassword, true, false},
		{"40 hex under note", "note", hex40, false, true},
		{"password under token_type", "token_type", plainPassword, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			secretsTemp := t.TempDir()
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, secretsTemp)
			}
			config := `resource "aws_s3_bucket" "b" {
  bucket = "b"
  tags = {
    ` + c.tag + ` = ` + hclString(c.value) + `
  }
}
`
			tf := &fakeTerraform{dir: dir, secretsTemp: secretsTemp, generated: config}
			result, err := Generate(context.Background(), tf, dir, []rootfile.Import{{Type: "aws_s3_bucket", Name: "b", ID: "b"}}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !result.Gate.Named(gate.CheckSecrets).Passed {
				t.Errorf("G6: %+v", result.Gate.Named(gate.CheckSecrets))
			}
			written := readFile(t, dir, rootfile.GeneratedFileName)
			holds := strings.Contains(written, c.value)
			switch {
			case c.moved && holds:
				t.Errorf("the value stays in the code:\n%s", written)
			case c.moved && len(result.Secrets) == 0:
				t.Errorf("no secret reported for a tag the docs say is a secret:\n%s", written)
			case c.accepted && !holds:
				t.Errorf("the documented limit changed (value no longer written): update docs/output.md and docs/output.md:\n%s", written)
			}
		})
	}
}
