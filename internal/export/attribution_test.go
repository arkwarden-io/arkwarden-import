// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// attributionOf is the attribution of a run document, as a map.
func attributionOf(t *testing.T, content []byte) map[string]any {
	t.Helper()
	a, ok := decodeRun(t, content)["attribution"].(map[string]any)
	if !ok {
		t.Fatalf("the run document has no attribution:\n%s", content)
	}
	return a
}

func TestAttributionDefaultsToTheCommandLine(t *testing.T) {
	t.Parallel()
	got := attributionOf(t, build(t, Options{Out: writeOut(t), Document: DocRun}))
	if want := map[string]any{"entry_point": "cli"}; !reflect.DeepEqual(got, want) {
		t.Errorf("attribution %v, want %v", got, want)
	}
}

func TestAttributionOfEachEntryPoint(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	for _, entry := range []string{EntryCLI, EntryAction, EntryControlPlane} {
		got := attributionOf(t, build(t, Options{Out: out, Document: DocRun, Attribution: Attribution{EntryPoint: entry}}))
		if want := map[string]any{"entry_point": entry}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: attribution %v, want %v", entry, got, want)
		}
	}
	got := attributionOf(t, build(t, Options{Out: out, Document: DocRun, Attribution: Attribution{EntryPoint: EntryMCP, MCPClient: "Claude Code", MCPElicited: true}}))
	want := map[string]any{"entry_point": "mcp", "mcp": map[string]any{"client": "Claude Code", "elicited": true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mcp: attribution %v, want %v", got, want)
	}
}

func TestAttributionOfAGitHubRun(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_ACTOR": "octo-cat[bot]", "GITHUB_RUN_ID": "1234567890", "GITHUB_JOB": "import",
		// Credentials the job has stay out.
		"GITHUB_TOKEN": "ghs_" + strings.Repeat("a1", 18),
	}
	g := GitHubFromEnv(func(k string) string { return env[k] })
	content := build(t, Options{Out: writeOut(t), Document: DocRun, Attribution: Attribution{EntryPoint: EntryAction, GitHub: g}})
	want := map[string]any{
		"entry_point": "action",
		"github":      map[string]any{"actor": "octo-cat[bot]", "run_id": "1234567890", "job": "import"},
	}
	if got := attributionOf(t, content); !reflect.DeepEqual(got, want) {
		t.Errorf("attribution %v, want %v", got, want)
	}
	if strings.Contains(string(content), "ghs_") {
		t.Errorf("a token is in the run document:\n%s", content)
	}
}

func TestGitHubFromEnvTakesOnlyWhatGitHubWrites(t *testing.T) {
	t.Parallel()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if g := GitHubFromEnv(env(map[string]string{"GITHUB_ACTOR": "someone", "GITHUB_RUN_ID": "1"})); g != (GitHubRun{}) {
		t.Errorf("outside GitHub Actions: %+v", g)
	}
	g := GitHubFromEnv(env(map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_ACTOR": "a b\nc", "GITHUB_RUN_ID": "12x", "GITHUB_JOB": "9job",
	}))
	if g != (GitHubRun{}) {
		t.Errorf("values GitHub doesn't write: %+v", g)
	}
}

func TestAttributionOfADriftRun(t *testing.T) {
	t.Parallel()
	got := attributionOf(t, build(t, Options{Out: writeOutWithDrift(t), Document: DocRun, Command: CommandDrift, Attribution: Attribution{EntryPoint: EntryControlPlane}}))
	if got["entry_point"] != "control_plane" {
		t.Errorf("drift run: attribution %v", got)
	}
}

func TestAttributionOptionsAreChecked(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	for name, opts := range map[string]Options{
		"unknown entry point":        {Document: DocRun, Attribution: Attribution{EntryPoint: "terraform"}},
		"client without mcp":         {Document: DocRun, Attribution: Attribution{EntryPoint: EntryCLI, MCPClient: "x"}},
		"elicited without mcp":       {Document: DocRun, Attribution: Attribution{MCPElicited: true}},
		"client with a new line":     {Document: DocRun, Attribution: Attribution{EntryPoint: EntryMCP, MCPClient: "a\nb"}},
		"client, too long":           {Document: DocRun, Attribution: Attribution{EntryPoint: EntryMCP, MCPClient: strings.Repeat("a", 129)}},
		"actor with a space":         {Document: DocRun, Attribution: Attribution{GitHub: GitHubRun{Actor: "a b"}}},
		"run ID that isn't a number": {Document: DocRun, Attribution: Attribution{GitHub: GitHubRun{RunID: "1a"}}},
		"job with a slash":           {Document: DocRun, Attribution: Attribution{GitHub: GitHubRun{Job: "a/b"}}},
		"entry point of the gate":    {Document: DocGate, Attribution: Attribution{EntryPoint: EntryAction}},
	} {
		opts.Out = out
		if _, err := Build(opts); err == nil {
			t.Errorf("%s: worked", name)
		}
	}
}

func TestRecordMCPIsForItsRunOnly(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	if err := RecordMCP(out, CommandImport, "Visual Studio Code\x1b[31m"); err != nil {
		t.Fatal(err)
	}
	got := attributionOf(t, build(t, Options{Out: out, Document: DocRun}))
	want := map[string]any{"entry_point": "mcp", "mcp": map[string]any{"client": "Visual Studio Code31m", "elicited": true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("attribution %v, want %v", got, want)
	}
	// A flag wins over the note.
	got = attributionOf(t, build(t, Options{Out: out, Document: DocRun, Attribution: Attribution{EntryPoint: EntryCLI}}))
	if got["entry_point"] != "cli" {
		t.Errorf("a flag: attribution %v", got)
	}
	// A report of another run, such as a later import by hand, isn't the
	// MCP server's.
	path := filepath.Join(out, report.Dir, reportFile)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(content, &r); err != nil {
		t.Fatal(err)
	}
	r["warnings"] = []string{"a later run"}
	changed, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(path, changed, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := attributionOf(t, build(t, Options{Out: out, Document: DocRun})); got["entry_point"] != "cli" {
		t.Errorf("another run: attribution %v", got)
	}
}

func TestRecordMCPNotesNothingWithoutAReport(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	if err := RecordMCP(out, CommandImport, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, report.Dir, AttributionFile)); err == nil {
		t.Error("a note for a run that left no report")
	}
}

// What a file anyone can write to the report directory says is held to what
// a flag may say.
func TestAttributionNoteIsChecked(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	if err := RecordMCP(out, CommandImport, "ok"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(out, report.Dir, AttributionFile)
	note, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(note), `"ok"`, `"a\u001bb"`, 1)
	if bad == string(note) {
		t.Fatalf("note: %s", note)
	}
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := attributionOf(t, build(t, Options{Out: out, Document: DocRun})); got["entry_point"] != "cli" {
		t.Errorf("a note with a control character: attribution %v", got)
	}
}

func TestCleanMCPClient(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Claude Code":            "Claude Code",
		"  vscode/1.2.3 ":        "vscode/1.2.3",
		"\x1b[31mred":            "31mred",
		"":                       "",
		"\n\t":                   "",
		strings.Repeat("a", 200): strings.Repeat("a", 128),
	} {
		if got := CleanMCPClient(in); got != want {
			t.Errorf("CleanMCPClient(%q) = %q, want %q", in, got, want)
		}
	}
}
