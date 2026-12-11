// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A write target that is, or lies inside, a .git or .github directory
// under the root is refused, whatever its case: a file written there could
// plant a workflow or a hook that runs code. So is one named by a Windows short
// name (GIT~1, GI7F3A~1), with trailing dots or spaces, or with an NTFS
// stream after a colon, on any system.
func TestWriteTargetsRefuseGitAndGithubDirectories(t *testing.T) {
	root := t.TempDir()
	tools := newTools(&fakeRunner{}, root)
	tests := []struct {
		name    string
		path    string
		refused string // the directory named in the error, if refused
	}{
		{"git", ".git", ".git"},
		{"github workflows", ".GitHub/workflows", ".GitHub"},
		{"nested git hooks", "sub/.git/hooks", ".git"},
		{"upper case git", "sub/.GIT/config", ".GIT"},
		{"trailing dot", "sub/.git./hooks", ".git."},
		{"trailing space", "sub/.git /hooks", ".git "},
		{"short name of git", "sub/GIT~1/hooks", "GIT~1"},
		{"lower case short name", "git~1", "git~1"},
		{"short name of github", "GITHUB~1/workflows", "GITHUB~1"},
		{"dotted upper case", ".GIT", ".GIT"},
		{"absolute", filepath.Join(root, ".github", "workflows", "ci.yml"), ".github"},
		{"normal", "generated", ""},
		{"nested normal", "sub/generated/aws", ""},
		{"similar name", ".github-notes", ""},
		{"similar nested", "sub/.gitignore-dir/out", ""},
		{"name inside a file name", "sub/my.git/out", ""},
		{"git without the dot", "git", ""},
		{"another short name", "GIT~2", "GIT~2"},
		{"hashed short name", "sub/GI7F3A~1/hooks", "GI7F3A~1"},
		{"ntfs stream", ".git::$INDEX_ALLOCATION/hooks", ".git::$INDEX_ALLOCATION"},
		{"named stream of github", ".github:x/workflows", ".github:x"},
		{"tilde in another name", "backup~1", ""},
		{"gitignore", ".gitignore", ""},
		{"github pages", ".github-pages", ""},
		{"gitlab", "gitlab", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tools.withinForWrite("out", tt.path)
			if tt.refused == "" {
				if err != nil {
					t.Fatalf("withinForWrite(%q): %v, want it allowed", tt.path, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("withinForWrite(%q) = %q, want it refused", tt.path, got)
			}
			// The error quotes the absolute path, with the system's separators
			// (doubled by the quoting on Windows), so look for its last element.
			for _, want := range []string{"out", filepath.Base(tt.path), tt.refused + " directory"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

// A symbolic link under the root to a .git directory is refused as the
// directory it leads to is.
func TestWriteTargetsRefuseALinkToGit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".git"), filepath.Join(root, "innocent")); err != nil {
		t.Skipf("symbolic links: %v", err)
	}
	tools := newTools(&fakeRunner{}, root)
	if _, err := tools.withinForWrite("out", filepath.Join("innocent", "hooks")); err == nil || !strings.Contains(err.Error(), ".git directory") {
		t.Errorf("a link to .git: got %v, want it refused", err)
	}
}

// The tools that write refuse such a target before running anything.
func TestToolsRefuseGitTargets(t *testing.T) {
	needProviders(t, "aws")
	root := t.TempDir()
	runner := &fakeRunner{}
	tools := newTools(runner, root)
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
	scope := Scope{Provider: "aws", Services: []string{"vpc"}}

	if _, _, err := tools.discover(t.Context(), req, DiscoverInput{Scope: scope, Selection: ".github/workflows/selection.yaml"}); err == nil || !strings.Contains(err.Error(), ".github directory") {
		t.Errorf("discover into .github: got %v, want it refused", err)
	}
	if err := tools.importPaths(&ImportInput{Selection: "selection.yaml", Out: ".git/hooks"}); err == nil || !strings.Contains(err.Error(), ".git directory") {
		t.Errorf("import into .git: got %v, want it refused", err)
	}
	if len(runner.runs) != 0 {
		t.Errorf("ran: %v", runner.runs)
	}
}
