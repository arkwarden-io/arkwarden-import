// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package version

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	for _, tc := range []struct{ set, recorded, want string }{
		{devVersion, "v1.2.3", "v1.2.3"},           // go install
		{devVersion, "(devel)", devVersion},        // go test
		{devVersion, "", devVersion},               // no build info
		{"v1.2.4", "v0.0.0-2026-abcdef", "v1.2.4"}, // release build
	} {
		if got := buildVersion(tc.set, tc.recorded); got != tc.want {
			t.Errorf("buildVersion(%q, %q) = %q, want %q", tc.set, tc.recorded, got, tc.want)
		}
	}
}

func TestCommitOf(t *testing.T) {
	for _, tc := range []struct {
		settings []debug.BuildSetting
		want     string
	}{
		{[]debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: "abc123"}}, "abc123"},
		{[]debug.BuildSetting{{Key: "vcs.revision", Value: ""}}, unknownCommit},
		{[]debug.BuildSetting{{Key: "-trimpath", Value: "true"}}, unknownCommit},
		{nil, unknownCommit},
	} {
		if got := commitOf(tc.settings); got != tc.want {
			t.Errorf("commitOf(%v) = %q, want %q", tc.settings, got, tc.want)
		}
	}
}

func TestContractIsSet(t *testing.T) {
	if Contract < 1 {
		t.Errorf("Contract = %d, want 1 or more", Contract)
	}
}
