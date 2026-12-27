// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"strings"
	"testing"
)

// A value under a name that says it is a secret is one, however short or
// common, unless it is clearly a setting or a reference.
func TestNamedSecretsOfAnyLength(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ key, value string }{
		{"ADMIN_PASSWORD", "admin"}, {"DB_PASSWORD", "abc12"}, {"DB_PASSWORD", "default"},
		{"client_secret", "x"}, {"DB_PASSWORD", "4821"}, {"DB_PASSWORD", "nan"},
	} {
		if Reason(c.key, c.value, true) == "" {
			t.Errorf("Reason(%q, %q) = \"\", want a secret", c.key, c.value)
		}
	}
	for _, c := range []struct{ key, value string }{
		{"DB_PASSWORD", ""}, {"DB_PASSWORD", "  "}, {"DB_PASSWORD", "none"},
		{"REQUIRE_PASSWORD", "true"}, {"USE_SECRET", "No"}, {"REQUIRE_PASSWORD", "1"},
		{"MAX_TOKENS", "4096"}, {"maxTokens", "100000"}, {"MIN_PASSWORD_LEN", "8"},
		{"PasswordReusePrevention", "5"}, {"DB_PASSWORD", "arn:aws:ssm:x"},
		{"DB_PASSWORD", "/app/db/password"}, {"DB_SECRET", "projects/p/secrets/s"},
		{"name", "admin"}, {"DB_USER", "admin"},
	} {
		if got := Reason(c.key, c.value, true); got != "" {
			t.Errorf("Reason(%q, %q) = %q, want none", c.key, c.value, got)
		}
	}
}

func TestPasswordWithSlashInURL(t *testing.T) {
	t.Parallel()
	for _, v := range []string{
		"postgres://app:ab/cdEF12@db.example.com/app",
		"redis://:pa/ss+word@cache.example.com:6379/0",
		"amqp://user:/leading@mq.example.com",
		"mongodb+srv://u:12ab/cd@cluster.example.com/db?retryWrites=true",
	} {
		if got := CredentialFormat(v); got != "password in a URL" {
			t.Errorf("CredentialFormat(%q) = %q", v, got)
		}
		if out, _ := Redact("dial " + v + " failed"); strings.Contains(out, "@"+"db.") && strings.Contains(out, "cdEF12") {
			t.Errorf("Redact left the password: %q", out)
		}
	}
	for _, v := range []string{
		"https://example.com/users/a@example.org",
		"https://example.com:8443/users/a@example.org",
		"http://[::1]:8080/@scope/pkg",
		"http://localhost:${PORT}/@scope/pkg",
		"https://example.com/path:a/b@c",
		"https://user@example.com/a:b/c@d",
		"oci://registry.example.com/charts/app:1.0@sha256",
	} {
		if got := CredentialFormat(v); got != "" {
			t.Errorf("CredentialFormat(%q) = %q, want none", v, got)
		}
		if got := FileCredentials("url = \"" + v + "\""); len(got) > 0 {
			t.Errorf("FileCredentials(%q) = %v, want none", v, got)
		}
	}
}

func TestConnectionStringPasswordsInText(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"Error: cannot connect with Server=db.example.com;Database=app;Password=Zx9!inv;Timeout=5",
		"dial failed: Server=tcp:x.example.com,1433;User ID=app;Pwd=Zx9!inv",
		"bad value Password=Zx9!inv;Data Source=db",
		"pq: host=db.example.com user=app password=Zx9!inv sslmode=require",
		"redis cache.example.com:6380,password=Zx9!inv,ssl=True",
	} {
		out, _ := Redact(text)
		if strings.Contains(out, "Zx9!inv") {
			t.Errorf("Redact(%q) = %q", text, out)
		}
		if len(Found(text)) == 0 {
			t.Errorf("Found(%q) = none", text)
		}
	}
	for _, text := range []string{
		"set password = var.db_password before planning",
		"Server=db;Password=${var.db_password};",
		"the argument password=true is not expected",
		"Server=db;Password=(sensitive value);",
		"export PGPASSWORD=$DB_PASSWORD host=db password=$PW",
	} {
		if out, changed := Redact(text); changed {
			t.Errorf("Redact(%q) = %q, want it kept", text, out)
		}
	}
}
