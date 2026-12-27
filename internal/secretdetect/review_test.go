// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import "testing"

// A quantity word makes a number a setting only where it says what the
// number is: at the start or the end of the key.
func TestQuantityWordsByPosition(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ key, value string }{
		{"DB_PASSWORD_MAX_PROD", "73"}, {"SECRET_USE_PROD", "48213"}, {"TOKENS_SECRET", "48213"},
		{"MAX_DB_PASSWORD", "84629137"}, {"ADMIN_PASSWORD_MS", "4821"}, {"MIN_SECRET", "918273"},
	} {
		if Reason(c.key, c.value, true) == "" {
			t.Errorf("Reason(%q, %q) = \"\", want a secret", c.key, c.value)
		}
	}
	for _, c := range []struct{ key, value string }{
		{"MAX_TOKENS", "100000"}, {"max_output_tokens", "8192"}, {"MIN_PASSWORD_LEN", "8"}, {"MAX_PASSWORD_AGE", "90"},
		{"PasswordReusePrevention", "5"}, {"token_expiry_ms", "3600000"}, {"NUM_SECRETS", "3"},
	} {
		if got := Reason(c.key, c.value, true); got != "" {
			t.Errorf("Reason(%q, %q) = %q, want none", c.key, c.value, got)
		}
	}
}
