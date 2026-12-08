// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"bytes"
	"fmt"
	"strings"
)

// diffContext is how many unchanged lines a diff shows around an edit.
const diffContext = 3

// unifiedDiff returns the diff from before to after, the contents of the
// file name, in the unified format: one hunk, from the first line they
// differ at to the last, with diffContext lines around it. It is empty
// when they are the same. An edit makes changes close to one another, so
// that one hunk is enough to show it.
func unifiedDiff(name string, before, after []byte) string {
	if bytes.Equal(before, after) {
		return ""
	}
	a, b := splitLines(before), splitLines(after)
	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	start := max(prefix-diffContext, 0)
	endA := min(len(a)-suffix+diffContext, len(a))
	endB := min(len(b)-suffix+diffContext, len(b))
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a/%s\n+++ b/%s\n@@ -%s +%s @@\n", name, name, hunkRange(start, endA-start), hunkRange(start, endB-start))
	for _, l := range a[start:prefix] {
		sb.WriteString(" " + l + "\n")
	}
	for _, l := range a[prefix : len(a)-suffix] {
		sb.WriteString("-" + l + "\n")
	}
	for _, l := range b[prefix : len(b)-suffix] {
		sb.WriteString("+" + l + "\n")
	}
	for _, l := range a[len(a)-suffix : endA] {
		sb.WriteString(" " + l + "\n")
	}
	return sb.String()
}

// hunkRange is a hunk's range, as the format has it: where it starts, from
// 1, and how many lines it has; a hunk without lines starts before the
// line it is at.
func hunkRange(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}

// splitLines is s's lines, without their ends and without an empty one
// after the last end.
func splitLines(s []byte) []string {
	if len(s) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(s), "\n"), "\n")
}
