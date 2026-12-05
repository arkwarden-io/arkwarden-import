// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// The ways a run starts, as the run document's attribution says.
const (
	EntryCLI          = "cli"
	EntryAction       = "action"
	EntryMCP          = "mcp"
	EntryControlPlane = "control_plane"
)

// EntryPoints are the entry points the run document can name.
var EntryPoints = []string{EntryCLI, EntryAction, EntryMCP, EntryControlPlane}

// AttributionFile is the file the MCP server leaves in the report directory
// for the run it started, so that a later export can say it was started
// over MCP. It names the run it is about (the run_id the run document has),
// and an export of any other run ignores it. The report itself holds
// nothing of who started the run, so that an unchanged estate has the same
// report.
const AttributionFile = "attribution.json"

// The patterns of the values the attribution takes from the environment
// or a flag (see schemas/run-v1.schema.json).
const (
	githubActorPattern = `^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,99}$`
	githubRunPattern   = `^[0-9]{1,20}$`
	githubJobPattern   = `^[A-Za-z_][A-Za-z0-9_-]{0,99}$`
	mcpClientPattern   = `^[A-Za-z0-9][A-Za-z0-9._ :/+@-]{0,127}$`
)

var (
	githubActorRE = regexp.MustCompile(githubActorPattern)
	githubRunRE   = regexp.MustCompile(githubRunPattern)
	githubJobRE   = regexp.MustCompile(githubJobPattern)
	mcpClientRE   = regexp.MustCompile(mcpClientPattern)
)

// GitHubRun is the GitHub Actions run a command ran in: the account that
// started the workflow run (GITHUB_ACTOR), the workflow run's number
// (GITHUB_RUN_ID) and the ID of the job in the workflow file (GITHUB_JOB).
// Never a token.
type GitHubRun struct {
	Actor, RunID, Job string
}

// GitHubFromEnv reads the GitHub Actions run from the environment getenv
// reads, if it is one (GITHUB_ACTIONS is true). A value that doesn't look
// as GitHub writes it is left out rather than copied.
func GitHubFromEnv(getenv func(string) string) GitHubRun {
	if getenv("GITHUB_ACTIONS") != "true" {
		return GitHubRun{}
	}
	var g GitHubRun
	if v := getenv("GITHUB_ACTOR"); githubActorRE.MatchString(v) {
		g.Actor = v
	}
	if v := getenv("GITHUB_RUN_ID"); githubRunRE.MatchString(v) {
		g.RunID = v
	}
	if v := getenv("GITHUB_JOB"); githubJobRE.MatchString(v) {
		g.Job = v
	}
	return g
}

// Attribution says how a run was started and who started it, for the run
// document. The zero value is a run started on the command line.
type Attribution struct {
	// EntryPoint is one of EntryPoints; empty means the sidecar the MCP
	// server left for the run (AttributionFile), else cli.
	EntryPoint string
	// MCPClient is the name the MCP client gave the server, and MCPElicited
	// whether the client's user confirmed the run when asked: both only
	// with the entry point mcp.
	MCPClient   string
	MCPElicited bool
	// GitHub is the GitHub Actions run, if there is one.
	GitHub GitHubRun
}

func (a Attribution) check() error {
	if a.EntryPoint != "" && !slices.Contains(EntryPoints, a.EntryPoint) {
		return fmt.Errorf("unknown entry point %q: want one of %s", a.EntryPoint, strings.Join(EntryPoints, ", "))
	}
	if a.EntryPoint != EntryMCP && (a.MCPClient != "" || a.MCPElicited) {
		return errors.New("an MCP client, and whether it asked the user, go with the entry point mcp only")
	}
	if a.MCPClient != "" && !mcpClientRE.MatchString(a.MCPClient) {
		return fmt.Errorf("the MCP client name %q must be 1 to 128 letters, digits, spaces or . _ : / + @ -, starting with a letter or digit", a.MCPClient)
	}
	for _, c := range []struct {
		name, value string
		re          *regexp.Regexp
	}{
		{"GitHub actor", a.GitHub.Actor, githubActorRE},
		{"GitHub run ID", a.GitHub.RunID, githubRunRE},
		{"GitHub job", a.GitHub.Job, githubJobRE},
	} {
		if c.value != "" && !c.re.MatchString(c.value) {
			return fmt.Errorf("the %s %q isn't what GitHub writes", c.name, c.value)
		}
	}
	return nil
}

// CleanMCPClient makes the name an MCP client gave itself fit the run
// document: characters outside the allowed ones are dropped and the rest
// cut to 128. It returns "" for a name nothing is left of.
func CleanMCPClient(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune("._ :/+@-", r) || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), "._ :/+@-")
	if len(name) > 128 {
		name = strings.TrimSpace(name[:128])
	}
	return name
}

type mcpAttribution struct {
	Client   string `json:"client,omitempty"`
	Elicited bool   `json:"elicited"`
}

type githubAttribution struct {
	Actor string `json:"actor,omitempty"`
	RunID string `json:"run_id,omitempty"`
	Job   string `json:"job,omitempty"`
}

// attribution is the run document's attribution block.
type attribution struct {
	EntryPoint string             `json:"entry_point"`
	MCP        *mcpAttribution    `json:"mcp,omitempty"`
	GitHub     *githubAttribution `json:"github,omitempty"`
}

// sidecar is what AttributionFile holds.
type sidecar struct {
	RunID      string          `json:"run_id"`
	EntryPoint string          `json:"entry_point"`
	MCP        *mcpAttribution `json:"mcp,omitempty"`
}

// resolve returns the attribution block of the run runID of the output
// directory out.
func (a Attribution) resolve(out, runID string) *attribution {
	doc := &attribution{EntryPoint: a.EntryPoint}
	if a.EntryPoint == EntryMCP {
		doc.MCP = &mcpAttribution{Client: a.MCPClient, Elicited: a.MCPElicited}
	}
	if a.EntryPoint == "" {
		doc.EntryPoint = EntryCLI
		if s := readSidecar(out, runID); s != nil {
			doc.EntryPoint, doc.MCP = s.EntryPoint, s.MCP
		}
	}
	if g := a.GitHub; g != (GitHubRun{}) {
		doc.GitHub = &githubAttribution{Actor: g.Actor, RunID: g.RunID, Job: g.Job}
	}
	return doc
}

// readSidecar reads the MCP server's note about the run runID, or nil if
// there is none, it is about another run, or it isn't what the server
// writes: a file anyone can write to the directory mustn't put anything in
// the document that a flag couldn't.
func readSidecar(out, runID string) *sidecar {
	content, err := os.ReadFile(filepath.Join(out, report.Dir, AttributionFile))
	if err != nil {
		return nil
	}
	var s sidecar
	if json.Unmarshal(content, &s) != nil || s.RunID != runID || s.EntryPoint != EntryMCP || s.MCP == nil {
		return nil
	}
	if (Attribution{EntryPoint: EntryMCP, MCPClient: s.MCP.Client}).check() != nil {
		return nil
	}
	return &s
}

// RecordMCP leaves AttributionFile in the report directory of out for the
// run of command (import, incremental or drift) that is there now, which
// the MCP server started for client after its user confirmed it. It does
// nothing for a run that left no report.
func RecordMCP(out, command, client string) error {
	var content []byte
	var err error
	switch command {
	case CommandDrift:
		_, content, err = readDrift(out)
	default:
		content, err = os.ReadFile(filepath.Join(out, report.Dir, reportFile))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(sidecar{
		RunID: runID(content), EntryPoint: EntryMCP, MCP: &mcpAttribution{Client: CleanMCPClient(client), Elicited: true},
	}, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFile(filepath.Join(out, report.Dir, AttributionFile), append(data, '\n'), 0o644)
}
