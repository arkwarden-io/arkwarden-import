// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestPrintable(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"plain":           {"bucket-1 (eu-west-2)\n\tnext", "bucket-1 (eu-west-2)\n\tnext"},
		"unicode":         {"ключ — 日本語", "ключ — 日本語"},
		"an escape":       {"x\x1b[2J\x1b]0;title\x07", `x\x1b[2J\x1b]0;title\x07`},
		"a carriage":      {"ok\rfail", `ok\x0dfail`},
		"a delete":        {"a\x7fb", `a\u007fb`},
		"a C1 control":    {"a\u009bb\u0085", `a\u009bb\u0085`},
		"an invalid byte": {"a\xffb", `a\xffb`},
		"a lone C1 byte":  {"a\x9bb", `a\x9bb`},
		"a null":          {"a\x00b", `a\x00b`},
		"nothing":         {"", ""},
	} {
		if got := Printable(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// The writer reports the length it was given, not the length it wrote, so
// that callers such as the logger see a whole write.
func TestSanitizeReportsTheInputWritten(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	in := []byte("name \x1b[31mred\x1b[0m\n")
	n, err := Sanitize(&out).Write(in)
	if err != nil || n != len(in) {
		t.Fatalf("wrote %d, %v; want %d", n, err, len(in))
	}
	if want := `name \x1b[31mred\x1b[0m` + "\n"; out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

// The characters that reorder displayed text, which could make a name read
// as another, are shown as escapes too.
func TestPrintableEscapesBidirectionalControls(t *testing.T) {
	t.Parallel()
	for _, r := range []rune{0x202a, 0x202e, 0x2066, 0x2069} {
		in := "gpj.exe" + string(r) + "txt"
		want := fmt.Sprintf(`gpj.exe\u%04xtxt`, r)
		if got := Printable(in); got != want {
			t.Errorf("U+%04X: got %q, want %q", r, got, want)
		}
	}
}

// JSON a command prints, such as the report with --format json, goes
// through the same writer: once escaped, it is still JSON, and it decodes
// to the same values.
func TestSanitizeKeepsJSONValid(t *testing.T) {
	t.Parallel()
	in := map[string]string{"name": "a\x7fb\x1b[2J\u009b\u202ec\xff", "id": "plain"}
	encoded, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := Sanitize(&out).Write(encoded); err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("not JSON once escaped: %v\n%s", err, out.String())
	}
	var want map[string]string
	if err := json.Unmarshal(encoded, &want); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A credential a cloud's error or a name holds never reaches a log line or
// the text a command prints; the text around it does.
func TestSanitizeReplacesCredentials(t *testing.T) {
	t.Parallel()
	token := "gh" + "p_" + strings.Repeat("a1B2", 9)
	var b bytes.Buffer
	w := Sanitize(&b)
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
func TestSanitizeReplacesCredentialsInJSONAfterAnEscape(t *testing.T) {
	t.Parallel()
	token := "gh" + "p_" + strings.Repeat("a1B2", 9)
	doc, err := json.Marshal(map[string]string{"failure": "rejected\n" + token})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := Sanitize(&b).Write(doc); err != nil {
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
func TestSanitizeReplacesAWholePasswordWithABackslash(t *testing.T) {
	t.Parallel()
	url := `postgres://app:pa\ss` + `word-1234567@db.example.com/x`
	doc, err := json.Marshal(map[string]string{"dsn": url})
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]string{"json": string(doc), "text": "connect " + url + "\n"} {
		var b bytes.Buffer
		if _, err := Sanitize(&b).Write([]byte(in)); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), "word-1234567") || strings.Contains(b.String(), "ss") && strings.Contains(b.String(), "pa") && strings.Contains(b.String(), "app:pa") {
			t.Errorf("%s: part of the password printed: %s", name, b.String())
		}
	}
}
