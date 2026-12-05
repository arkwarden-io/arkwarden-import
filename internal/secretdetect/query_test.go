// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import "testing"

// A secret in the query of a URL or a connection string is one under a key
// that doesn't name a secret, such as DATABASE_URL, and a URL without one
// stays clean.
func TestReasonURLQuerySecret(t *testing.T) {
	t.Parallel()
	tests := []struct {
		key, value string
		secret     bool
	}{
		{"DATABASE_URL", "postgres://db.internal/app?user=app&password=Zx9kQ2mP7", true},
		{"JDBC_URL", "jdbc:mysql://db/app?user=a&password=Zx9kQ2mP7", true},
		{"JDBC_URL", "jdbc:mysql://db/app?user=a&pwd=Zx9kQ2mP7", true},
		{"CALLBACK_URL", "https://x.example/cb?access_token=abcDEF123456", true},
		{"CALLBACK_URL", "https://x.example/cb?a=1&client_secret=abcDEF123456&b=2", true},
		{"CALLBACK_URL", "https://x.example/cb?api%5Fkey=abcDEF123456", true},
		{"DATABASE_URL", "postgres://db.internal/app?user=app&sslmode=require", false},
		{"CALLBACK_URL", "https://x.example/cb?next=https://y.example/home&page=2", false},
		{"CALLBACK_URL", "https://x.example/cb?secret_name=prod-db&token=abc", false},
		{"CALLBACK_URL", "https://x.example/cb?password={{resolve:secretsmanager:db:SecretString:password}}", false},
		{"CALLBACK_URL", "https://x.example/cb?password=", false},
	}
	for _, tt := range tests {
		got := Reason(tt.key, tt.value, true)
		if (got != "") != tt.secret {
			t.Errorf("Reason(%q, %q) = %q, want a secret: %v", tt.key, tt.value, got, tt.secret)
		}
		if got := CredentialFormat(tt.value); (got != "") != tt.secret {
			t.Errorf("CredentialFormat(%q) = %q, want a secret: %v", tt.value, got, tt.secret)
		}
	}
}
