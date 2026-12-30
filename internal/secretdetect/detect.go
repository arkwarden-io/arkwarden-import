// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package secretdetect decides whether a name or a value is a secret: the
// detectors the secrets check (G6), the export's tag filter and the drift
// summary share, and pkg/secretscan offers. It is a leaf: it imports none
// of arkwarden-import's packages, nor Terraform or HCL, so that anything can
// use it without bringing the engine in, and its answers are one set, so
// that what an export drops is what the check finds.
package secretdetect

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"
)

// MinSecretLength is the shortest value that can be told apart from other
// text: a shorter one, such as "true", is not looked for in free text (see
// Searchable). A value under a name that says it is a secret is one however
// short it is (see Reason).
const MinSecretLength = 6

// Searchable reports whether value can be looked for in any text, and
// replaced there, without damaging what only looks like it: it is at least
// MinSecretLength long and not a common word such as "default". A secret
// that isn't is redacted by its place alone.
func Searchable(value string) bool {
	return len(value) >= MinSecretLength && !plainWords[strings.ToLower(value)]
}

// PlainValue reports whether value is plainly not a secret: one that holds
// none (see noSecret), a number, or text with spaces.
func PlainValue(value string) bool {
	return plainValue(value)
}

// credentialPatterns are formats of credentials that never belong in
// configuration, sorted by name, so that findings come in the same order
// every run. FileCredentials looks for them in every file the gate reads,
// a README as much as a .tf file, and CredentialFormat in every single
// value. An AWS access key ID on its own isn't a credential; with its secret access key in one value it is (see AWSKeyPair).
var credentialPatterns = []credentialPattern{
	credential("API key", `\bsk-(ant-|proj-)?[A-Za-z0-9_-]{20,}\b`),
	credential("Azure AD client secret", `[A-Za-z0-9_.-]{3}8Q~[A-Za-z0-9_.~-]{30,}`),
	credential("Azure SAS token", `[?&]sig=[A-Za-z0-9%+/=]{20,}`),
	credential("Azure shared access key", `SharedAccessKey=[A-Za-z0-9+/=]{20,}`),
	credential("Azure storage key", `AccountKey=[A-Za-z0-9+/=]{40,}`),
	wholeValueCredential("Discord webhook", `https://(ptb\.|canary\.)?discord(app)?\.com/api/webhooks/[0-9]+/[A-Za-z0-9_-]{20,}`),
	credential("GitHub fine-grained token", `\bgithub_pat_[A-Za-z0-9_]{40,}\b`),
	credential("GitHub token", `\bgh[pousr]_[A-Za-z0-9]{36,}\b`),
	credential("GitLab token", `\bglpat-[A-Za-z0-9_-]{20,}\b`),
	credential("Google API key", `\bAIza[0-9A-Za-z_-]{35}\b`),
	credential("JSON Web Token", `\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	wholeValueCredential("Microsoft Teams webhook", `https://([A-Za-z0-9-]+\.webhook|outlook)\.office(365)?\.com/webhook(b2)?/\S{20,}`),
	credential("SendGrid key", `\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`),
	credential("Slack token", `\bxox[abprs]-[A-Za-z0-9-]{10,}\b`),
	wholeValueCredential("Slack webhook", `https://hooks\.slack\.com/services/[A-Za-z0-9/]{20,}`),
	credential("Stripe restricted key", `\brk_live_[0-9A-Za-z]{20,}\b`),
	credential("Stripe secret key", `\bsk_live_[0-9A-Za-z]{20,}\b`),
	wholeValueCredential("Zapier webhook", `https://hooks\.zapier\.com/hooks/catch/[0-9]+/[A-Za-z0-9]+`),
	credential("npm token", `\bnpm_[A-Za-z0-9]{36}\b`),
	// A password may hold a "/", which only a lenient program takes: what is
	// before it then mustn't be digits alone, which is a port before a path
	// (https://host:8443/a@b), nor a "${...}" or "{...}" template of one.
	// The user name may hold an "@", as user@server and an e-mail address do,
	// but no "?" or "#", which end the host.
	credential("password in a URL", `[a-z][a-z0-9+.-]*://[^/\s:"\[?#]*:(?:[^/\s@"]+|(?:[0-9]*(?:[^0-9/\s@"?#{$\[\]]|\$[^{/\s@"])[^/\s@"?#]*)?/[^\s@"]*)@`),
	valueCredential("password in a connection string", `(?im)(^|;)\s*(password|pwd)\s*=\s*[^;\s]+`),
	valueCredential("password in a connection string", `(?im)(^|[,\s])(password|pwd|pass)=[^\s;,$'"<({][^\s;,]*`),
	credential("private key", `-----BEGIN [A-Z ]*PRIVATE KEY-----`),
}

// credentialPattern is a format of credential in credentialPatterns.
type credentialPattern struct {
	name string
	// inFile matches the credential anywhere in a file; nil for a format
	// that only a single value tells (see valueCredential).
	inFile *regexp.Regexp
	// inValue matches it in a single value.
	inValue *regexp.Regexp
}

// credential is a format found the same way anywhere in a file or a value.
func credential(name, pattern string) credentialPattern {
	re := regexp.MustCompile(pattern)
	return credentialPattern{name: name, inFile: re, inValue: re}
}

// wholeValueCredential is a format, such as a webhook URL, that is the
// whole of a value that holds it, so a value must start with it; a file
// can hold it anywhere.
func wholeValueCredential(name, pattern string) credentialPattern {
	return credentialPattern{name: name, inFile: regexp.MustCompile(pattern), inValue: regexp.MustCompile("^" + pattern)}
}

// valueCredential is a format that only a single value tells: a password
// in a connection string, which in a file would match every password
// argument, such as one set from a variable.
func valueCredential(name, pattern string) credentialPattern {
	return credentialPattern{name: name, inValue: regexp.MustCompile(pattern)}
}

// FileCredentials returns the names of the credential formats content
// holds anywhere, such as "GitHub token", in the order of the formats
// (sorted by name).
func FileCredentials(content string) []string {
	var names []string
	for _, p := range credentialPatterns {
		if p.inFile != nil && p.inFile.MatchString(content) {
			names = append(names, p.name)
		}
	}
	return names
}

// connectionPasswords find the password of a connection string inside
// other text, such as an error message: after or before another of its
// settings, so that a "password = ..." line of a configuration isn't one.
// The first group is the password.
var connectionPasswords = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(?:server|host|data source|database|initial catalog|user id|uid)\s*=[^;"'\n]*;(?:[^;="'\n]*=[^;"'\n]*;)*?\s*(?:password|pwd)\s*=\s*(?:([^;\s"'$<{(,][^;"'\n]*);|([^;\s"'$<{(,][^;\s"',]*))`),
	regexp.MustCompile(`(?i)\b(?:password|pwd)\s*=\s*([^;\s"'$<{(][^;\s"']*);\s*(?:server|host|data source|database|initial catalog|user id|uid)\s*=`),
	regexp.MustCompile(`(?i)\b(?:host|hostaddr|dbname|user)=[^\s;"']+(?:\s+[a-z_]+=[^\s;"']+)*?\s+password=(?:([^;\s"'$<{(,][^;"'\n]*);|([^;\s"'$<{(,][^;\s"',]*))`),
	regexp.MustCompile(`(?i):[0-9]{2,5}(?:,[a-z]+=[^,\s"']*)*,password=(?:([^;\s"'$<{(,][^;"'\n]*);|([^;\s"'$<{(,][^;\s"',]*))`),
}

// connectionPasswordSpans returns the spans of the passwords
// connectionPasswords find in s.
func connectionPasswordSpans(s string) [][2]int {
	var spans [][2]int
	for _, re := range connectionPasswords {
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			for i := 2; i+1 < len(m); i += 2 {
				if m[i] >= 0 {
					spans = append(spans, [2]int{m[i], m[i+1]})
				}
			}
		}
	}
	return spans
}

// Reason says why value, going by key, is a secret, or returns "".
// Credential formats (see CredentialFormat) are secrets anywhere. A value
// whose key names a secret (see IsName), or that looks random
// enough to be one (see highEntropy), is a secret only where freeForm says
// the key is a name someone chose. A value whose key names a secret is one
// unless it is clearly a setting or a reference (see namedSetting): neither
// its length, nor spaces or digits make it plain, as a short password, a
// passphrase or a PIN has them. Any other value must
// also not be plainly something else (see plainValue). An IAM policy
// statement's Sid is its ID, however random it looks, such as the
// AWSLogDeliveryWrite<digits> AWS gives a flow log's bucket (see policySid);
// SESSION_SID and the like are still checked.
func Reason(key, value string, freeForm bool) string {
	if name := CredentialFormat(value); name != "" {
		return "looks like a " + name
	}
	if !freeForm {
		return ""
	}
	if IsName(key) {
		if namedSetting(key, value) {
			return ""
		}
		return "its name says it is a secret"
	}
	if plainValue(value) {
		return ""
	}
	if !hashLikeKey(key) && !policySid(key, value) && highEntropy(value) {
		return "looks like a random key or token"
	}
	return ""
}

// policySid reports whether key and value are an IAM policy statement's
// Sid: the key Sid as policies spell it, and a value IAM takes as one.
func policySid(key, value string) bool {
	return key == "Sid" && sidPattern.MatchString(value)
}

// authorizationPattern matches the value of an Authorization header with
// the Basic or Bearer scheme.
var authorizationPattern = regexp.MustCompile(`^(?i)(basic|bearer)\s+([A-Za-z0-9._~+/-]+=*)$`)

// authorizationHeader reports whether value is an Authorization header's
// credentials, as a scheduler job or an uptime check sends them: Basic with
// the base64 of user:password, or Bearer with a token of 16 or more
// characters that has digits or mixes upper and lower case, which the
// words of a description don't.
func authorizationHeader(value string) bool {
	m := authorizationPattern.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return false
	}
	token := m[2]
	if strings.EqualFold(m[1], "basic") {
		decoded, err := base64.StdEncoding.DecodeString(token)
		return err == nil && strings.Contains(string(decoded), ":")
	}
	return len(token) >= 16 && (strings.ContainsAny(token, "0123456789") ||
		(strings.ContainsAny(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(token, "abcdefghijklmnopqrstuvwxyz")))
}

// CredentialFormat returns the name of the credential format value has,
// such as a private key, or "".
func CredentialFormat(value string) string {
	if authorizationHeader(value) {
		return "credential in an Authorization header"
	}
	for _, p := range credentialPatterns {
		if p.inValue.MatchString(value) {
			return p.name
		}
	}
	if queryCredential(value) {
		return "secret in a URL query"
	}
	if AWSKeyPair(value) {
		return "AWS access key pair"
	}
	if v := strings.TrimSpace(value); urlPattern.MatchString(v) {
		if u, err := url.Parse(v); err == nil && tokenUserinfo(u) {
			return "token in a URL"
		}
	}
	return ""
}

// queryCredential reports whether value is a URL or a connection string
// whose query sets a parameter that names a secret (see IsName), such as
// password, pwd or access_token, to a value that holds one (see
// namedSetting), or a keyParameter, such as code or sig, to a value that
// looks like a key (see queryKey).
func queryCredential(value string) bool {
	scheme, query, ok := strings.Cut(value, "?")
	if !ok || !strings.Contains(scheme, "://") {
		return false
	}
	query, _, _ = strings.Cut(query, "#")
	for _, pair := range strings.Split(query, "&") {
		k, v, _ := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(k)
		if err != nil {
			key = k
		}
		val, err := url.QueryUnescape(v)
		if err != nil {
			val = v
		}
		if IsName(key) && !namedSetting(key, val) {
			return true
		}
		if keyParameter(key) {
			// A "+" of a base64 key stands for itself here, not for a space.
			if val, err = url.PathUnescape(v); err != nil {
				val = v
			}
			if !namedSetting(key, val) && queryKey(val) {
				return true
			}
		}
	}
	return false
}
