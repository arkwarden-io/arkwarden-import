// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import "testing"

// The global services are kept in the global scope, and those that only
// work in the home region in that region's, whichever region the call that
// listed them was in: a selection file from discover without --regions
// then matches an import with them.
func TestScopeOfService(t *testing.T) {
	var p Provider
	for name, tc := range map[string]struct{ service, scope, want string }{
		"global, from the profile's region": {"iam", "aws/123456789012/eu-west-2", "aws/123456789012/global"},
		"global, already":                   {"iam", "aws/123456789012/global", "aws/123456789012/global"},
		"east-only, from another region":    {"dx_gateway", "aws/123456789012/eu-west-2", "aws/123456789012/us-east-1"},
		"east-only, from the global call":   {"dx_gateway", "aws/123456789012/global", "aws/123456789012/us-east-1"},
		"regional":                          {"vpc", "aws/123456789012/eu-west-2", "aws/123456789012/eu-west-2"},
		"without a scope":                   {"iam", "", ""},
	} {
		if got := p.ScopeOfService(tc.service, tc.scope); got != tc.want {
			t.Errorf("%s: ScopeOfService(%q, %q) = %q, want %q", name, tc.service, tc.scope, got, tc.want)
		}
	}
}
