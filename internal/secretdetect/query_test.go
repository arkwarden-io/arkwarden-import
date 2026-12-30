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
		{"CALLBACK_URL", "https://x.example/cb?secret_name=prod-db&token=0", false},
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

// code, key, sig and subscription-key hold the key of an Azure Function, a
// webhook or an API under a name that says nothing, and a setting under the same names stays clean.
func TestReasonURLQueryKeyParameters(t *testing.T) {
	t.Parallel()
	function := "Xk9mPq2Lz" + "R8vNw4_aB3cD5eF7gH-1jK" + "AzFuMarker0=="
	webhook := "k3j9x2m7q4w8e1r6" + "t5y0u9i2o7p3a8s4"
	tests := []struct {
		key, value string
		secret     bool
	}{
		{"FUNCTION_URL", "https://f.azurewebsites.example/api/x?code=" + function, true},
		{"FUNCTION_URL", "https://f.azurewebsites.example/api/x?a=1&Code=" + function, true},
		{"WEBHOOK_URL", "https://chat.example/v1/spaces/A/messages?key=" + webhook, true},
		{"WEBHOOK_URL", "https://hooks.example/in?sig=" + "Xk9mPq2Lz+R8vNw4+aB3cD5e", true},
		{"API_URL", "https://apim.example/orders?subscription-key=" + webhook, true},
		{"API_URL", "https://apim.example/orders?subscription-key=none", false},
		{"SITE_URL", "https://x.example/?code=en", false},
		{"SITE_URL", "https://x.example/?key=name&sig=none", false},
		{"SITE_URL", "https://x.example/?key=user-profile-settings-page", false},
		{"SITE_URL", "https://x.example/?key=reports/2026/summary.csv", false},
		{"SITE_URL", "https://x.example/?code={{resolve:secretsmanager:fn:SecretString:key}}", false},
	}
	for _, tt := range tests {
		if got := Reason(tt.key, tt.value, true); (got != "") != tt.secret {
			t.Errorf("Reason(%q, %q) = %q, want a secret: %v", tt.key, tt.value, got, tt.secret)
		}
	}
}
