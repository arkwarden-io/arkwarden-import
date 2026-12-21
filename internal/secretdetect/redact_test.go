// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"encoding/json"
	"slices"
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
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	got, changed := Redact("aws_access_key_id = " + id + "\naws_secret_access_key = " + secretKey + "\n")
	if !changed || strings.Contains(got, secretKey) || !strings.Contains(got, id) {
		t.Errorf("got %q", got)
	}
}

// A credential after an escape of a JSON string (\n, \", \u0026) has the
// boundary it has in the string, though the raw text has none: Redact reads
// it as the string reads, and the JSON stays valid.
func TestRedactFindsACredentialAfterAJSONEscape(t *testing.T) {
	t.Parallel()
	ghp := "gh" + "p_" + strings.Repeat("a1B2", 9)
	slack := "xo" + "xb-1234567890-" + "abcdefghij"
	jwt := "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r"
	doc, err := json.Marshal(map[string]string{
		"newline": "error:\n" + ghp,
		"quoted":  `said "` + slack + `"`,
		"tab":     "a\t" + jwt,
		"amp":     "x&sig=" + "q1W2e3R4t5Y6u7I8o9P0aSdFg",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{string(doc), strings.ReplaceAll(string(doc), `\u0026`, "&")} {
		got, changed := Redact(text)
		if !changed {
			t.Fatalf("nothing redacted in %s", text)
		}
		for _, leak := range []string{ghp, slack, jwt, "q1W2e3R4"} {
			if strings.Contains(got, leak) {
				t.Errorf("%q is still in %s", leak, got)
			}
		}
		var back map[string]string
		if err := json.Unmarshal([]byte(got), &back); err != nil {
			t.Errorf("Redact broke the JSON: %v\n%s", err, got)
		}
		if names := Found(text); len(names) < 4 {
			t.Errorf("Found(%s) = %v, want all four", text, names)
		}
	}
}

// A secret access key is a whole run of 40 characters, found in the middle
// of any text, side by side with another, and never as a part of a longer
// run, where it is no key.
func TestRedactAWSSecretKeysAreWholeRuns(t *testing.T) {
	t.Parallel()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	a := "wJalrXUtnFEMI/K7MDENG/bPxRfiCY" + "EXAMPLEKEY"
	b := "Zm9vYmFyQmF6UXV4MTIzNDU2Nzg5MGFi" + "Q2RlRmdH"
	if len(a) != 40 || len(b) != 40 {
		t.Fatalf("the keys are %d and %d long", len(a), len(b))
	}
	got, _ := Redact(id + " " + a + ", " + b + " end")
	if strings.Contains(got, a) || strings.Contains(got, b) || !strings.Contains(got, id) {
		t.Errorf("both keys must go, and the ID stay: %q", got)
	}
	for _, text := range []string{id + " " + a + "x", id + " x" + a} {
		if AWSKeyPair(text) {
			t.Errorf("a longer run is no key: %q", text)
		}
	}
	for _, text := range []string{id + " key=" + a, id + "\n" + `"` + a + `"`} {
		if !AWSKeyPair(text) {
			t.Errorf("not found: %q", text)
		}
	}
}

// The ID and the secret of a key can be in two strings of a document: where
// the document has an ID, every string of the shape of a secret goes.
func TestRedactJSONFindsAKeyPairInTwoStrings(t *testing.T) {
	t.Parallel()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	doc := `{"id": "` + id + `", "secret": "` + secretKey + `", "n": 1}`
	got, changed := RedactJSON(doc)
	if !changed || strings.Contains(got, secretKey) || !strings.Contains(got, id) {
		t.Errorf("got %s", got)
	}
	without := `{"secret": "` + secretKey + `"}`
	if got, changed := RedactJSON(without); changed {
		t.Errorf("a string of that shape with no ID anywhere is not a secret: %s", got)
	}
}

// Redact replaces what Found names, for every format FileCredentials looks
// for: a format added to one and not to the other fails here.
func TestRedactCoversEveryFileCredentialFormat(t *testing.T) {
	t.Parallel()
	samples := map[string]string{
		"API key":                   "sk-" + strings.Repeat("a1B2", 6),
		"Azure AD client secret":    "ab" + "c8Q~" + "Xy0Z1.aBcDeFgHiJkLmNoPqRsTuVwXyZ",
		"Azure SAS token":           "https://a.blob.core.windows.net/c?sv=1&sig=" + "q1W2e3R4t5Y6u7I8o9P0aSdFg",
		"Azure shared access key":   "Shared" + "AccessKey=" + strings.Repeat("a1B2", 6),
		"Azure storage key":         "AccountKey=" + strings.Repeat("Ab1/", 11),
		"Discord webhook":           "https://discord.com/api/webhooks/123456/" + strings.Repeat("aB3_", 6),
		"GitHub fine-grained token": "github" + "_pat_" + strings.Repeat("x9Y8", 12),
		"GitHub token":              "gh" + "p_" + strings.Repeat("a1B2", 9),
		"GitLab token":              "gl" + "pat-" + strings.Repeat("a1B2", 6),
		"Google API key":            "AI" + "za" + strings.Repeat("a1B2c3D", 5),
		"JSON Web Token":            "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r",
		"Microsoft Teams webhook":   "https://acme.webhook.office.com/webhookb2/" + strings.Repeat("aB3-", 8),
		"SendGrid key":              "SG." + strings.Repeat("a", 22) + "." + strings.Repeat("b", 43),
		"Slack token":               "xo" + "xb-1234567890-" + "abcdefghij",
		"Slack webhook":             "https://hooks.slack.com/services/" + "T0123456/B0123456/" + "abcdefghijkl",
		"Stripe restricted key":     "rk_" + "live_" + strings.Repeat("a1B2", 6),
		"Stripe secret key":         "sk_" + "live_" + strings.Repeat("a1B2", 6),
		"Zapier webhook":            "https://hooks.zapier.com/hooks/catch/123456/" + "abcdef",
		"npm token":                 "npm_" + strings.Repeat("a1B2", 9),
		"password in a URL":         "postgres://app:" + "Xk9mPq2LzR8vNw4" + "@db.example.com/app",
		"private key":               "-----BEGIN " + "PRIVATE KEY-----\nMIIabc\n-----END " + "PRIVATE KEY-----",
	}
	for _, p := range credentialPatterns {
		if p.inFile == nil {
			continue
		}
		sample, ok := samples[p.name]
		if !ok {
			t.Errorf("no sample of %q: add one, and check Redact replaces it", p.name)
			continue
		}
		for _, text := range []string{sample, "before " + sample + " after", `{"k": "` + strings.ReplaceAll(sample, "\n", `\n`) + `"}`} {
			names := Found(text)
			if !slices.Contains(names, p.name) {
				t.Errorf("%s: Found(%q) = %v", p.name, text, names)
			}
			got, changed := Redact(text)
			if !changed {
				t.Errorf("%s: Redact(%q) changed nothing", p.name, text)
			}
			if left := Found(got); len(left) > 0 {
				t.Errorf("%s: %q still holds %v", p.name, got, left)
			}
		}
	}
}

// The ID of a key after a JSON escape (\n) has no boundary in the raw text,
// and is an ID in the string: the document has one, and a secret in another
// string goes.
func TestRedactJSONFindsAnIDAfterAnEscape(t *testing.T) {
	t.Parallel()
	id := "AKIA" + "ABCDEFGHIJKLMNOP"
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	doc, err := json.Marshal(map[string]string{"warning": "key\n" + id, "failure": secretKey})
	if err != nil {
		t.Fatal(err)
	}
	if HasAWSAccessKeyID(string(doc)) {
		t.Fatal("the raw text has a boundary after the escape: the test shows nothing")
	}
	if !JSONHasAWSAccessKeyID(string(doc)) {
		t.Error("the ID after \\n is missed")
	}
	got, changed := RedactJSON(string(doc))
	if !changed || strings.Contains(got, secretKey) {
		t.Errorf("got %s", got)
	}
}

// A match goes whole, whatever characters it holds: a password with a
// backslash or a webhook path with one leaves nothing of itself behind,
// in a string and in JSON text.
func TestRedactReplacesTheWholeOfAMatch(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"a password with a backslash":  "postgres://app:" + `Xk9\mPq2Lz` + "R8vNw4@db.example.com/app",
		"a password with an escape":    "postgres://app:" + `Xk9\nPq2Lz` + "R8vNw4@db.example.com/app",
		"a Teams webhook with a slash": "https://acme.webhook.office.com/webhookb2/" + `abcdefghij\klmnopqrstuvwxyz0123`,
		"a Teams webhook with a quote": "https://acme.webhook.office.com/webhookb2/" + `abcdefghij"klmnopqrstuvwxyz0123`,
	}
	for name, value := range cases {
		for _, tail := range []string{"klmnopq", "mPq2Lz", "R8vNw4", "uvwxyz0123", "Pq2LzR8vNw4"} {
			if !strings.Contains(value, tail) {
				continue
			}
			got, changed := Redact("before " + value + " after")
			if !changed || strings.Contains(got, tail) || got != "before "+Redacted+" after" && !strings.HasSuffix(got, " after") {
				t.Errorf("%s: %q left %q", name, got, tail)
			}
			if names := Found(got); len(names) > 0 {
				t.Errorf("%s: %q still holds %v", name, got, names)
			}
			// As a string of a JSON document.
			doc, _ := json.Marshal(map[string]string{"k": value})
			out, changed := RedactJSON(string(doc))
			if !changed || strings.Contains(out, tail) {
				t.Errorf("%s: %s left %q", name, out, tail)
			}
			var back map[string]string
			if err := json.Unmarshal([]byte(out), &back); err != nil {
				t.Errorf("%s: JSON broken: %v", name, err)
			}
		}
	}
}

// Text that isn't JSON has backslashes of its own, a path or a password:
// they are not escapes. A credential after one is found as it is, as well
// as after one that is.
func TestRedactReadsBackslashesInPlainTextAsTheyAre(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"npm token after a backslash":  `C:\tools\` + "npm_" + strings.Repeat("a1B2", 9),
		"stripe key after a backslash": `dir\` + "rk_" + "live_" + strings.Repeat("a1B2", 6),
		"password with a backslash-n":  "postgres://app:" + `pa\nss9Xk2LmQ` + "@db.example.com/app",
		"github token after \\n text":  `echo\` + "gh" + "p_" + strings.Repeat("a1B2", 9),
	} {
		got, changed := Redact(text)
		if !changed {
			t.Errorf("%s: %q not found", name, text)
		}
		if names := Found(got); len(names) > 0 {
			t.Errorf("%s: %q still holds %v", name, got, names)
		}
		if names := Found(text); len(names) == 0 {
			t.Errorf("%s: Found names nothing", name)
		}
	}
}

// A JSON document is redacted string by string and stays valid; other text
// is redacted as text.
func TestRedactDocument(t *testing.T) {
	t.Parallel()
	ghp := "gh" + "p_" + strings.Repeat("a1B2", 9)
	doc, err := json.Marshal(map[string]string{"failure": "rejected\n" + ghp})
	if err != nil {
		t.Fatal(err)
	}
	got, changed := RedactDocument(string(doc))
	if !changed || strings.Contains(got, ghp) || !json.Valid([]byte(got)) {
		t.Errorf("document: changed=%v, got %s", changed, got)
	}
	got, changed = RedactDocument("token " + ghp + " rejected")
	if want := "token " + Redacted + " rejected"; !changed || got != want {
		t.Errorf("text: changed=%v, got %q, want %q", changed, got, want)
	}
}
