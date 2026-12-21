// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"regexp"
	"strings"
)

// awsAccessKeyID and awsSecretCandidate find the two halves of an AWS
// access key: the ID, and 40 characters of base64 that could be its secret.
var (
	awsAccessKeyID     = regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)
	awsSecretCandidate = regexp.MustCompile(`(^|[^A-Za-z0-9/+=])([A-Za-z0-9/+]{40})($|[^A-Za-z0-9/+=])`)
)

// AWSKeyPair reports whether content holds an AWS access key ID (AKIA for
// a long-term key, ASIA for a temporary one) and, anywhere in the same text,
// what looks like a secret access key: 40 characters of base64 mixing upper
// and lower case letters and digits, which a hex digest such as a commit
// SHA doesn't. An ID on its own is an identifier, such as an IAM access
// key's import ID or a tag naming one, and can't sign a request; GitHub's
// secret scanning matches the pair too.
func AWSKeyPair(content string) bool {
	if !awsAccessKeyID.MatchString(content) {
		return false
	}
	for _, m := range awsSecretCandidate.FindAllStringSubmatch(content, -1) {
		s := m[2]
		if strings.ContainsAny(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") && strings.ContainsAny(s, "abcdefghijklmnopqrstuvwxyz") && strings.ContainsAny(s, "0123456789") {
			return true
		}
	}
	return false
}
