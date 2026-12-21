// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"regexp"
	"strings"
)

// awsAccessKeyID finds the ID of an AWS access key; awsBase64Run a maximal
// run of the characters a secret access key is made of. A run is split at
// "=", the sign of an assignment, which a secret access key (30 bytes in
// base64) has no padding of.
var (
	awsAccessKeyID = regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)
	awsBase64Run   = regexp.MustCompile(`[A-Za-z0-9/+]+`)
)

// secretKeyShape reports whether run is what a secret access key looks like:
// exactly 40 characters of base64 mixing upper and lower case letters and
// digits, which a hex digest such as a commit SHA doesn't.
func secretKeyShape(run string) bool {
	return len(run) == 40 && strings.ContainsAny(run, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") &&
		strings.ContainsAny(run, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(run, "0123456789")
}

// awsSecretKeys returns the spans of text that look like a secret access
// key: whole runs of 40 characters, never a part of a longer one.
func awsSecretKeys(text string) [][2]int {
	var spans [][2]int
	for _, m := range awsBase64Run.FindAllStringIndex(text, -1) {
		if secretKeyShape(text[m[0]:m[1]]) {
			spans = append(spans, [2]int{m[0], m[1]})
		}
	}
	return spans
}

// HasAWSAccessKeyID reports whether text holds the ID of an AWS access key
// (AKIA for a long-term key, ASIA for a temporary one).
func HasAWSAccessKeyID(text string) bool {
	return awsAccessKeyID.MatchString(text)
}

// AWSKeyPair reports whether content holds an AWS access key ID and,
// anywhere in the same text, what looks like a secret access key (see
// secretKeyShape). An ID on its own is an identifier, such as an IAM access
// key's import ID or a tag naming one, and can't sign a request; GitHub's
// secret scanning matches the pair too.
func AWSKeyPair(content string) bool {
	return HasAWSAccessKeyID(content) && len(awsSecretKeys(content)) > 0
}

// RedactAWSSecretKeys returns text with each secret access key shape
// replaced by Redacted, wherever the ID of its key is: for a document that
// holds an ID in another string than the secret.
func RedactAWSSecretKeys(text string) (string, bool) {
	return replaceSpans(text, awsSecretKeys(text))
}

// HasAWSSecretKey reports whether text holds what looks like a secret access
// key (see secretKeyShape), whether or not an ID is beside it.
func HasAWSSecretKey(text string) bool {
	return len(awsSecretKeys(text)) > 0
}
