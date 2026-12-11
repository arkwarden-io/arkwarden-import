// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"errors"
	"testing"
)

// A role's MFA code isn't asked for on standard input while it is reserved
// for the stop request: the role fails with an error that says why.
func TestMFATokenProviderWithoutStdin(t *testing.T) {
	t.Parallel()
	code, err := mfaTokenProvider(true)()
	if code != "" || !errors.Is(err, errMFAWithoutStdin) {
		t.Errorf("got %q, %v; want no code and %v", code, err, errMFAWithoutStdin)
	}
}
