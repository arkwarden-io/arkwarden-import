// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestEndToEndShards checks that each AWS end-to-end test runs in exactly
// one shard of the Tests workflow. The last shard skips the families the
// others share, so a test of such a family that no shard names never runs.
func TestEndToEndShards(t *testing.T) {
	root := filepath.Join("..", "..")
	workflow, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	type shard struct {
		name      string
		run, skip *regexp.Regexp
	}
	var shards []shard
	entry := regexp.MustCompile(`(?m)^ +- shard: (\S+)\n +run: (.+)\n +skip: (.+)$`)
	for _, m := range entry.FindAllStringSubmatch(string(workflow), -1) {
		s := shard{name: m[1]}
		if m[2] != `""` {
			s.run = regexp.MustCompile(m[2])
		}
		if m[3] != `""` {
			s.skip = regexp.MustCompile(m[3])
		}
		shards = append(shards, s)
	}
	if len(shards) < 2 {
		t.Fatalf("read %d shards from test.yml", len(shards))
	}

	files, err := filepath.Glob(filepath.Join(root, "e2e", "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	test := regexp.MustCompile(`(?m)^func (TestAWS\w*)\(t \*testing\.T\)`)
	found := 0
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range test.FindAllStringSubmatch(string(source), -1) {
			found++
			var in []string
			for _, s := range shards {
				if (s.run == nil || s.run.MatchString(m[1])) && (s.skip == nil || !s.skip.MatchString(m[1])) {
					in = append(in, s.name)
				}
			}
			if len(in) != 1 {
				t.Errorf("%s runs in shards %q, want exactly one", m[1], in)
			}
		}
	}
	if found == 0 {
		t.Fatal("found no TestAWS functions in e2e")
	}
}
