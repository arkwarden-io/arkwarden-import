// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// Redacted is what stands in for a credential Redact removes.
const Redacted = "(sensitive value)"

// redactions are the credential formats Redact replaces in text: the
// formats of credentialPatterns that are a bounded token, which stop at a
// quote or a backslash so that the JSON a credential sits in stays JSON,
// and a private key whole, whatever its body.
var redactions = []*regexp.Regexp{
	// A private key from its header to its footer, or, where the text is
	// cut short, to the end of the string it is in.
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----(?:[^"]*?-----END [A-Z ]*PRIVATE KEY-----|[^"]*)`),
	regexp.MustCompile(`\bsk-(?:ant-|proj-)?[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`[A-Za-z0-9_.-]{3}8Q~[A-Za-z0-9_.~-]{30,}`),
	regexp.MustCompile(`(?:[?&]|\\u0026)sig=[A-Za-z0-9%+/=]{20,}`),
	regexp.MustCompile(`SharedAccessKey=[A-Za-z0-9+/=]{20,}`),
	regexp.MustCompile(`AccountKey=[A-Za-z0-9+/=]{40,}`),
	regexp.MustCompile(`https://(?:ptb\.|canary\.)?discord(?:app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`),
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`https://(?:[A-Za-z0-9-]+\.webhook|outlook)\.office(?:365)?\.com/webhook(?:b2)?/[^\s"\\]{20,}`),
	regexp.MustCompile(`\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`),
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`https://hooks\.slack\.com/services/[A-Za-z0-9/]{20,}`),
	regexp.MustCompile(`\brk_live_[0-9A-Za-z]{20,}\b`),
	regexp.MustCompile(`\bsk_live_[0-9A-Za-z]{20,}\b`),
	regexp.MustCompile(`https://hooks\.zapier\.com/hooks/catch/[0-9]+/[A-Za-z0-9]+`),
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
	regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^/\s:@"\\]*:[^/\s@"\\]+@`),
}

// Redact returns text with every credential of a known format (see
// CredentialFormat) replaced by Redacted, and the secret access key of an
// AWS access key pair, and whether it replaced any. What stays is as it
// was, so that a line, a JSON string or a Markdown table around a
// credential keeps its shape; a replacement never takes a quote or a
// backslash with it.
func Redact(text string) (string, bool) {
	if text == "" {
		return text, false
	}
	out := text
	for _, re := range redactions {
		out = re.ReplaceAllString(out, Redacted)
	}
	if AWSKeyPair(out) {
		out = awsSecretCandidate.ReplaceAllStringFunc(out, func(m string) string {
			sub := awsSecretCandidate.FindStringSubmatch(m)
			s := sub[2]
			if strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(s, "0123456789") {
				return sub[1] + Redacted + sub[3]
			}
			return m
		})
	}
	return out, out != text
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

// RedactJSON is Redact for a JSON document: it reads each string as the
// value it means and writes back only the strings it changes.
func RedactJSON(text string) (string, bool) {
	out := MapJSONStrings(text, Redact)
	return out, out != text
}
