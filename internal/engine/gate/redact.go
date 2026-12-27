// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"regexp"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// redactedText replaces what a scanner's text quotes of a credential.
const redactedText = "(sensitive value)"

// words matches the runs of text between white space, which redactSecrets
// replaces in place, so that the lines and the punctuation around them,
// which some credential formats need, stay as they were.
var words = regexp.MustCompile(`\S+`)

// redactSecrets returns text with each word that is a credential (see
// secretdetect.CredentialFormat), or a name=value or name:value whose
// value is, replaced where it stands. A credential that spans words or
// lines, such as a password in a connection string or a private key's
// header, is looked for in the text as it is, with the words replaced
// (see secretdetect.FileCredentials and CredentialFormat): where one is
// there, all of the text is replaced by a line that names its format.
// Scanners run only once the secrets check has passed, so there is
// nothing to find, but what they print is theirs, quoting a file they
// read or a message a rule makes, and reaches the report, the pull
// request and the job summary, which must never hold a credential.
func redactSecrets(text string) string {
	if text == "" {
		return text
	}
	out := words.ReplaceAllStringFunc(text, redactWord)
	// out keeps every line and delimiter of text, and only what was found
	// in a word is gone from it, so what remains is looked for as it is.
	names := secretdetect.FileCredentials(out)
	if format := secretdetect.CredentialFormat(out); format != "" {
		names = append(names, format)
	}
	if len(names) > 0 {
		return "(withheld: looks like a " + names[0] + ")"
	}
	return out
}

// redactWord returns w, one word of a text, with the credential it is, or
// holds as the value of a name, replaced.
func redactWord(w string) string {
	trimmed := strings.Trim(w, "\"'`,;()[]{}<>.!?")
	if trimmed == "" {
		return w
	}
	if key, value, ok := strings.Cut(trimmed, "="); ok && key != "" && secretdetect.CredentialFormat(value) != "" {
		return strings.Replace(w, trimmed, key+"="+redactedText, 1)
	}
	if key, value, ok := strings.Cut(trimmed, ":"); ok && key != "" && !strings.HasPrefix(value, "//") && secretdetect.CredentialFormat(value) != "" {
		return strings.Replace(w, trimmed, key+":"+redactedText, 1)
	}
	if secretdetect.CredentialFormat(trimmed) != "" {
		return strings.Replace(w, trimmed, redactedText, 1)
	}
	return w
}

// redactFindings redacts every text a scanner gave of findings, in place.
func redactFindings(findings []Finding) {
	for i := range findings {
		f := &findings[i]
		for _, s := range []*string{&f.Rule, &f.Severity, &f.Location, &f.Message, &f.Resource, &f.Scanner} {
			*s = redactSecrets(*s)
		}
	}
}

// HideValues replaces forms, secret values as text quotes them (see
// secret.TextForms), in every text of checks, in place: what a plan or a
// validation says can quote a value a provider rejects.
func HideValues(checks Gate, forms []string) {
	hide := func(texts ...*string) {
		for _, s := range texts {
			*s = secret.RedactText(*s, forms)
		}
	}
	all := func(texts []string) {
		for i := range texts {
			hide(&texts[i])
		}
	}
	for i := range checks {
		c := &checks[i]
		all(c.Details)
		for j := range c.Findings {
			f := &c.Findings[j]
			hide(&f.Rule, &f.Severity, &f.Location, &f.Message, &f.Resource, &f.Scanner)
		}
		for j := range c.Changes {
			p := &c.Changes[j]
			hide(&p.Address)
			all(p.Actions)
			all(p.Attributes)
		}
	}
}
