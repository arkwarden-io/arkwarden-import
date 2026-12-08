// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// readRepoFile returns the content of one of the repository's own files.
func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// codeBlocks returns the fenced blocks of markdown, of the language lang.
func codeBlocks(markdown, lang string) []string {
	var blocks []string
	for _, m := range regexp.MustCompile("(?s)```"+lang+"\n(.*?)```").FindAllStringSubmatch(markdown, -1) {
		blocks = append(blocks, m[1])
	}
	return blocks
}

// actionInputs returns the inputs, as strings, of each step under n that
// uses the action.
func actionInputs(n *yaml.Node) []map[string]string {
	var found []map[string]string
	if n.Kind == yaml.MappingNode {
		var uses string
		var with *yaml.Node
		for i := 0; i+1 < len(n.Content); i += 2 {
			switch n.Content[i].Value {
			case "uses":
				uses = n.Content[i+1].Value
			case "with":
				with = n.Content[i+1]
			}
		}
		if strings.HasPrefix(uses, "arkwarden-io/arkwarden-import/action@") && with != nil {
			inputs := map[string]string{}
			for i := 0; i+1 < len(with.Content); i += 2 {
				inputs[with.Content[i].Value] = with.Content[i+1].Value
			}
			found = append(found, inputs)
		}
	}
	for _, c := range n.Content {
		found = append(found, actionInputs(c)...)
	}
	return found
}

// The action's README examples that run the drift check have what the
// action's Check step asks for, so that copying one doesn't fail before
// drift runs: the provider, which chooses the build to install, and, for
// accept, rules, as the decisions file of drift-decisions has to exist
// already, which a first run's doesn't.
func TestActionREADMEDriftExamplesRun(t *testing.T) {
	var checked int
	for _, block := range codeBlocks(readRepoFile(t, "action/README.md"), "yaml") {
		if !strings.Contains(block, "arkwarden-import/action@") || !strings.Contains(block, "drift:") {
			continue
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(block), &doc); err != nil {
			t.Fatalf("an example doesn't parse: %v\n%s", err, block)
		}
		for _, with := range actionInputs(&doc) {
			checked++
			if with["provider"] == "" {
				t.Errorf("an example with drift has no provider:\n%s", block)
			}
			if with["version"] == "" && with["binary"] == "" {
				t.Errorf("an example with drift has neither version nor binary:\n%s", block)
			}
			if with["drift"] == "accept" && strings.TrimSpace(with["drift-accept"]) == "" {
				t.Errorf("an example with drift: accept has no drift-accept rules, so its first run needs a decisions file that doesn't exist:\n%s", block)
			}
		}
	}
	if checked < 2 {
		t.Errorf("found %d drift examples in the README, want the daily check and the matrix", checked)
	}
}

// The action's verify step passes environment on, and the Check step takes
// it with verify, so that a job with the credentials of some environments
// checks only those.
func TestActionVerifyTakesEnvironment(t *testing.T) {
	action := readRepoFile(t, "action/action.yml")
	_, step, _ := strings.Cut(action, "- name: Verify\n")
	step, _, _ = strings.Cut(step, "- name: Sign the evidence")
	for _, want := range []string{"ENVIRONMENT: ${{ inputs.environment }}", `args+=("--environment=$ENVIRONMENT")`} {
		if !strings.Contains(step, want) {
			t.Errorf("the verify step lacks %s", want)
		}
	}
	if !strings.Contains(action, `"$DRIFT" == off && "$VERIFY" != true`) {
		t.Error("the Check step refuses environment with verify")
	}
}
