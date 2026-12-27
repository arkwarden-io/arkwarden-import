// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Redacted is what stands in for a credential Redact removes.
const Redacted = "(sensitive value)"

// privateKeyBlock is a private key from its header to its footer, or, where
// the text is cut short, to the end of the string it is in.
var privateKeyBlock = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:[^"]*?-----END [A-Z ]*PRIVATE KEY-----|[^"]*)`)

// redactions are the formats of credentialPatterns that a file holds
// anywhere (the same list FileCredentials looks for, so that what is
// found is what is replaced), with a private key whole.
var redactions = func() []*regexp.Regexp {
	var res []*regexp.Regexp
	for _, p := range credentialPatterns {
		switch {
		case p.inFile == nil:
		case p.name == "private key":
			res = append(res, privateKeyBlock)
		default:
			res = append(res, p.inFile)
		}
	}
	return res
}()

// escapeView returns text with each JSON escape that stands for a character
// replaced by blanks of the same length (a \u escape of an ASCII character
// by blanks and then that character), so that a credential after "\n" or "\"" in
// a JSON string has the boundary it has in the string, and a regular
// expression's spans are those of text.
func escapeView(text string) (string, [][2]int) {
	if !strings.Contains(text, `\`) {
		return text, nil
	}
	var escapes [][2]int
	b := []byte(text)
	for i := 0; i+1 < len(b); {
		if b[i] != '\\' {
			i++
			continue
		}
		switch c := b[i+1]; {
		case strings.IndexByte(`nrtbf"/\`, c) >= 0:
			b[i], b[i+1] = ' ', ' '
			escapes = append(escapes, [2]int{i, i + 2})
			i += 2
		case c == 'u' && i+6 <= len(b):
			if r, err := strconv.ParseUint(string(b[i+2:i+6]), 16, 32); err == nil {
				for j := i; j < i+6; j++ {
					b[j] = ' '
				}
				if r < 0x80 {
					b[i+5] = byte(r)
				}
				escapes = append(escapes, [2]int{i, i + 6})
				i += 6
			} else {
				i += 2
			}
		default:
			i += 2
		}
	}
	return string(b), escapes
}

// snap moves the ends of span out of the escape sequence of escapes it falls
// in, so that a replacement never cuts an escape in two.
func snap(span [2]int, escapes [][2]int) [2]int {
	for _, e := range escapes {
		if e[0] < span[0] && span[0] < e[1] {
			span[0] = e[0]
		}
		if e[0] < span[1] && span[1] < e[1] {
			span[1] = e[1]
		}
	}
	return span
}

// replaceSpans returns text with each of spans replaced by Redacted, where
// spans may overlap, and whether it replaced any.
func replaceSpans(text string, spans [][2]int) (string, bool) {
	if len(spans) == 0 {
		return text, false
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	var b strings.Builder
	at := 0
	for _, s := range spans {
		if s[1] <= at {
			continue
		}
		if s[0] > at {
			b.WriteString(text[at:s[0]])
		}
		b.WriteString(Redacted)
		at = s[1]
	}
	b.WriteString(text[at:])
	return b.String(), true
}

// matchSpans returns the spans of s that hold a credential of a known
// format: the whole of each match, and the secret access key of an AWS pair.
func matchSpans(s string) [][2]int {
	var spans [][2]int
	for _, re := range redactions {
		for _, m := range re.FindAllStringIndex(s, -1) {
			spans = append(spans, [2]int{m[0], m[1]})
		}
	}
	if AWSKeyPair(s) {
		spans = append(spans, awsSecretKeys(s)...)
	}
	return append(spans, connectionPasswordSpans(s)...)
}

// allSpans returns the spans of text that hold a credential, read two ways:
// as it is, and with the escapes of a JSON string read as the characters
// they stand for (see escapeView). Text isn't known to be JSON, so each
// reading is tried: a literal backslash before "npm_" or in a URL's password
// is found as it is, and a credential after "\n" in JSON text as the string
// has it. A span of the second reading is moved out of any escape it cuts.
func allSpans(text string) [][2]int {
	spans := matchSpans(text)
	view, escapes := escapeView(text)
	if view != text {
		for _, sp := range matchSpans(view) {
			spans = append(spans, snap(sp, escapes))
		}
	}
	return spans
}

// Redact returns text with every credential of a known format (see
// FileCredentials and CredentialFormat) replaced by Redacted, and the secret
// access key of an AWS access key pair, and whether it replaced any. The
// whole of what matches goes, so that none of a credential stays. What
// doesn't match is as it was. Text is read as it is and with the escapes of
// JSON strings read (a credential after "\n" or "\u0026" has the boundary
// it has in the string); for a JSON document, RedactJSON reads each string,
// and keeps the document valid where a match would reach a quote.
func Redact(text string) (string, bool) {
	if text == "" {
		return text, false
	}
	return replaceSpans(text, allSpans(text))
}

// jsonString matches a JSON string literal.
var jsonString = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// MapJSONStrings returns the JSON document text with each string literal,
// as the string it means (an escaped \u0026 is &), replaced by what fn
// returns for it where fn says it changed it. Only the literals it changes
// are written again, so that the layout of the document stays, and so does
// everything that isn't a string.
func MapJSONStrings(text string, fn func(string) (string, bool)) string {
	return jsonString.ReplaceAllStringFunc(text, func(lit string) string {
		var s string
		if err := json.Unmarshal([]byte(lit), &s); err != nil {
			// A literal JSON can't read, in a file that isn't valid JSON: its
			// text as it is, so that nothing in it is skipped.
			inner := lit[1 : len(lit)-1]
			if changed, ok := fn(inner); ok && changed != inner {
				return `"` + changed + `"`
			}
			return lit
		}
		changed, ok := fn(s)
		if !ok || changed == s {
			return lit
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(changed); err != nil {
			return lit
		}
		return strings.TrimSuffix(b.String(), "\n")
	})
}

// JSONHasAWSAccessKeyID reports whether a JSON document holds the ID of an AWS
// access key in any of its strings, as the strings read (an ID after "\n" has
// no boundary in the raw text), or in its text as it is.
func JSONHasAWSAccessKeyID(text string) bool {
	found := HasAWSAccessKeyID(text)
	MapJSONStrings(text, func(s string) (string, bool) {
		if HasAWSAccessKeyID(s) {
			found = true
		}
		return s, false
	})
	return found
}

// RedactDocument is Redact for what a command prints or logs: RedactJSON where
// text is a JSON document, as the reports it prints are, so that a
// replacement never reaches a quote and the JSON stays valid, Redact
// otherwise.
func RedactDocument(text string) (string, bool) {
	if json.Valid([]byte(text)) {
		return RedactJSON(text)
	}
	return Redact(text)
}

// RedactJSON is Redact for a JSON document: it reads each string as the
// value it means and writes back only the strings it changes. A document
// that holds an AWS access key ID anywhere has every string of the shape of
// a secret access key replaced, as the pair may be in two strings.
func RedactJSON(text string) (string, bool) {
	hasID := JSONHasAWSAccessKeyID(text)
	out := MapJSONStrings(text, func(s string) (string, bool) {
		r, ok := Redact(s)
		if hasID {
			if r2, ok2 := RedactAWSSecretKeys(r); ok2 {
				return r2, true
			}
		}
		return r, ok
	})
	return out, out != text
}

// Found returns the names of the credential formats text holds, sorted,
// read as Redact reads text: what Found names, Redact replaces.
func Found(text string) []string {
	set := map[string]bool{}
	read := func(s string) {
		for _, n := range FileCredentials(s) {
			set[n] = true
		}
		if AWSKeyPair(s) {
			set["AWS access key pair"] = true
		}
		if len(connectionPasswordSpans(s)) > 0 {
			set["password in a connection string"] = true
		}
	}
	read(text)
	if view, _ := escapeView(text); view != text {
		read(view)
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
