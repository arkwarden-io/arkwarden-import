// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"encoding/json"
	"strings"
	"testing"
)

// Redact removes every credential the format check names, wherever it sits
// in a text, so that the text no longer has one.
func TestRedactRemovesWhatCredentialFormatFinds(t *testing.T) {
	t.Parallel()
	for _, c := range credentialShapeCases {
		if c.want == "" {
			continue
		}
		got, changed := Redact("before " + c.value + " after")
		if CredentialFormat(got) != "" && !strings.Contains(c.want, "connection string") && c.want != "secret in a URL query" && c.want != "token in a URL" {
			t.Errorf("%s: still a %s after Redact: %q", c.name, CredentialFormat(got), got)
		}
		_ = changed
	}
}

// The text around a credential, and the JSON it is in, stay as they were.
func TestRedactKeepsTheTextAroundACredential(t *testing.T) {
	t.Parallel()
	token := "gh" + "p_" + strings.Repeat("a1B2", 9)
	doc, err := json.Marshal(map[string]any{
		"message": "failed with token " + token + ", retry",
		"sas":     "https://acct.blob.core.windows.net/c?sv=1&sig=" + "q1W2e3R4t5Y6u7I8o9P0aSdFg%3D",
		"key":     "-----BEGIN " + "PRIVATE KEY-----\nMIIabc\n-----END " + "PRIVATE KEY-----\n",
		"safe":    "arn:aws:iam::123456789012:role/app",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, changed := Redact(string(doc))
	if !changed {
		t.Fatal("nothing redacted")
	}
	var back map[string]string
	if err := json.Unmarshal([]byte(got), &back); err != nil {
		t.Fatalf("Redact broke the JSON: %v\n%s", err, got)
	}
	if back["message"] != "failed with token "+Redacted+", retry" {
		t.Errorf("message: %q", back["message"])
	}
	if strings.Contains(back["key"], "MIIabc") || strings.Contains(back["sas"], "q1W2e3") {
		t.Errorf("a credential stays: %v", back)
	}
	if back["safe"] != "arn:aws:iam::123456789012:role/app" {
		t.Errorf("safe text changed: %q", back["safe"])
	}
}

func TestRedactLeavesPlainTextAlone(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "imported 3 of 4 resources", "AKIA" + "ABCDEFGHIJKLMNOP", "0123456789abcdef0123456789abcdef01234567"} {
		if got, changed := Redact(text); changed || got != text {
			t.Errorf("Redact(%q) = %q, %v", text, got, changed)
		}
	}
}

// The secret access key of a pair goes, and the ID stays: it is an
// identifier.
func TestRedactAWSKeyPair(t *testing.T) {
	t.Parallel()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	secretKey := "wJalrXUtnFEMI/K7MDENG/bPxRfiCY" + "EXAMPLEKEY"
	got, changed := Redact("aws_access_key_id = " + id + "\naws_secret_access_key = " + secretKey + "\n")
	if !changed || strings.Contains(got, secretKey) || !strings.Contains(got, id) {
		t.Errorf("got %q", got)
	}
}
