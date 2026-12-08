// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import "testing"

func TestUnifiedDiff(t *testing.T) {
	tests := []struct {
		name, before, after, want string
	}{
		{"same", "a\nb\n", "a\nb\n", ""},
		{"a changed value", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\n3\n4\nX\n6\n7\n8\n9\n",
			"--- a/main.tf\n+++ b/main.tf\n@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+X\n 6\n 7\n 8\n"},
		{"an added line at the end", "a\nb\n", "a\nb\nc\n",
			"--- a/main.tf\n+++ b/main.tf\n@@ -1,2 +1,3 @@\n a\n b\n+c\n"},
		{"a removed line", "a\nb\nc\n", "a\nc\n",
			"--- a/main.tf\n+++ b/main.tf\n@@ -1,3 +1,2 @@\n a\n-b\n c\n"},
		{"a new file", "", "a\n", "--- a/main.tf\n+++ b/main.tf\n@@ -0,0 +1,1 @@\n+a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := unifiedDiff("main.tf", []byte(tt.before), []byte(tt.after)); got != tt.want {
				t.Errorf("unifiedDiff:\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}
