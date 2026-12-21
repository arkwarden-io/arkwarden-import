// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// A credential a cloud's error or a name holds never reaches a log line or
// the text a command prints; the text around it does.
func TestWiredOutputReplacesCredentials(t *testing.T) {
	t.Parallel()
	token := "gh" + "p_" + strings.Repeat("a1B2", 9)
	var b bytes.Buffer
	w := logging.SanitizeWith(&b, secretdetect.RedactDocument)
	n, err := io.WriteString(w, "2026/12/21 lambda: invalid token "+token+", retrying\n")
	if err != nil || n == 0 {
		t.Fatalf("%d, %v", n, err)
	}
	if got, want := b.String(), "2026/12/21 lambda: invalid token (sensitive value), retrying\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// JSON a command prints (--format json) has its credentials replaced even
// where an escape stands before them.
func TestWiredOutputReplacesCredentialsInJSONAfterAnEscape(t *testing.T) {
	t.Parallel()
	token := "gh" + "p_" + strings.Repeat("a1B2", 9)
	doc, err := json.Marshal(map[string]string{"failure": "rejected\n" + token})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := logging.SanitizeWith(&b, secretdetect.RedactDocument).Write(doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), token) {
		t.Errorf("token printed: %s", b.String())
	}
	var back map[string]string
	if err := json.Unmarshal(b.Bytes(), &back); err != nil {
		t.Errorf("not JSON any more: %v\n%s", err, b.String())
	}
}

// A password with a backslash is replaced whole, in JSON and in text.
func TestWiredOutputReplacesAWholePasswordWithABackslash(t *testing.T) {
	t.Parallel()
	url := `postgres://app:pa\ss` + `word-1234567@db.example.com/x`
	doc, err := json.Marshal(map[string]string{"dsn": url})
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{"json": string(doc), "text": "connect " + url + "\n"} {
		var b bytes.Buffer
		if _, err := logging.SanitizeWith(&b, secretdetect.RedactDocument).Write([]byte(in)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "word-1234567") || strings.Contains(b.String(), "ss") && strings.Contains(b.String(), "pa") && strings.Contains(b.String(), "app:pa") {
			t.Errorf("%s: part of the password printed: %s", name, b.String())
		}
	}
}
