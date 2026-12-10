// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Credential-shaped strings, built so that no scanner of the repository
// takes the source for one.
var (
	testGitHubToken = "ghp_" + strings.Repeat("a1B2", 9)
	testStripeKey   = "sk_live_" + strings.Repeat("Z9", 12)
)

func TestRedactSecrets(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		in, want string
	}{
		"plain":      {"Bucket has logging disabled", "Bucket has logging disabled"},
		"empty":      {"", ""},
		"a token":    {"token " + testGitHubToken + " found", "token (sensitive value) found"},
		"quoted":     {`default is "` + testGitHubToken + `".`, `default is "(sensitive value)".`},
		"key=value":  {"set api_key=" + testStripeKey + " in main.tf", "set api_key=(sensitive value) in main.tf"},
		"url secret": {"endpoint https://user:hunter2pw@example.com/x is public", "endpoint (sensitive value) is public"},
		"spans words": {
			"Server=db; Password = hunter2pw; Port=1",
			"(withheld: looks like a password in a connection string)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := redactSecrets(tc.in)
			if got != tc.want {
				t.Errorf("redactSecrets(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A credential in what a scanner says never reaches the check's details
// or the findings it keeps for the report.
func TestRunScannersRedactsCredentials(t *testing.T) {
	t.Parallel()
	leaky := Finding{Rule: "CKV_SECRET_6", Severity: "HIGH", Location: "main.tf:3", Message: "Base64 secret " + testGitHubToken + " in resource"}
	failing := Scanner{Name: "tflint", Run: func(context.Context, string) ([]Finding, error) {
		return nil, errors.New("exit status 1: bad token " + testStripeKey)
	}}
	check := runScanners(context.Background(), t.TempDir(), []Scanner{scanner("checkov", false, leaky), failing}, nil)
	var all []string
	all = append(all, check.Details...)
	for _, f := range check.Findings {
		all = append(all, f.String())
	}
	text := strings.Join(all, "\n")
	for _, secret := range []string{testGitHubToken, testStripeKey} {
		if strings.Contains(text, secret) {
			t.Errorf("%q reached the check: %s", secret, text)
		}
	}
	if !strings.Contains(text, "Base64 secret (sensitive value) in resource") {
		t.Errorf("the rest of the message was lost: %s", text)
	}
}

// A credential that spans lines, or words, is not left in the text: the lines
// and the semicolons around it are what the formats need.
func TestRedactSecretsSpanningLinesAndWords(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"password on a line of its own": "connection string:\nServer=db\nPassword=hunter2pw\nPort=1",
		"connection string with ;":      "Data Source=db;Initial Catalog=x;Password=hunter2pw;Encrypt=true",
		"a private key's header":        "found\n-----BEGIN RSA PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC",
	} {
		got := redactSecrets(text)
		if got == text || strings.Contains(got, "hunter2pw") || strings.Contains(got, "MIIE") {
			t.Errorf("%s: redactSecrets(%q) = %q", name, text, got)
		}
	}
	// Words are replaced where they stand: the lines around them stay.
	if got, want := redactSecrets("first line\nkey "+testGitHubToken+"\nlast"), "first line\nkey (sensitive value)\nlast"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Every text of a finding is redacted, not only its message, and so is
// every line the check renders.
func TestRunScannersRedactsEveryField(t *testing.T) {
	t.Parallel()
	leaky := Finding{Rule: "r-" + testGitHubToken, Severity: "s-" + testGitHubToken, Location: "main.tf:" + testGitHubToken, Message: "m", Resource: "aws_s3_bucket." + testGitHubToken}
	check := runScanners(context.Background(), t.TempDir(), []Scanner{scanner("trivy", false, leaky)}, nil)
	text := strings.Join(check.Details, "\n")
	for _, f := range check.Findings {
		text += "\n" + f.Rule + f.Severity + f.Location + f.Message + f.Resource + f.Scanner + f.String()
	}
	if strings.Contains(text, testGitHubToken) {
		t.Errorf("a credential reached the check: %s", text)
	}
}
