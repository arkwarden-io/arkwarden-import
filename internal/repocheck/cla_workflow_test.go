// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// claHarness runs the CLA workflow's github-script body against a scripted
// GitHub: the pull request, its commits and the signature store come from
// the scenario in argv[2], and what it did (the commit status, the
// signatures it wrote) is printed as JSON.
const claHarness = `
const fs = require('fs');
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const scenario = JSON.parse(process.argv[3]);
const calls = { statuses: [], writes: [], comments: [] };
const github = {
  paginate: async (fn, params) => fn(params),
  rest: {
    pulls: {
      get: async () => ({ data: { head: { sha: 'headsha' }, user: scenario.opener, commits: scenario.reported || scenario.commits.length } }),
      listCommits: async () => scenario.commits,
    },
    repos: {
      getContent: async () => {
        if (!scenario.signed) { const e = new Error('not found'); e.status = 404; throw e; }
        const content = Buffer.from(JSON.stringify({ signedContributors: scenario.signed })).toString('base64');
        return { data: { content, sha: 'storesha' } };
      },
      createOrUpdateFileContents: async (p) => {
        const written = JSON.parse(Buffer.from(p.content, 'base64').toString());
        calls.writes.push(written);
        scenario.signed = written.signedContributors;
        return {};
      },
      createCommitStatus: async (p) => { calls.statuses.push({ state: p.state, sha: p.sha }); return {}; },
    },
    issues: {
      listComments: async () => [],
      createComment: async (p) => { calls.comments.push(p.body); return {}; },
      updateComment: async () => ({}),
    },
  },
};
const context = {
  repo: { owner: 'o', repo: 'r' },
  eventName: scenario.comment ? 'issue_comment' : 'pull_request_target',
  payload: scenario.comment
    ? { issue: { number: 7 }, comment: scenario.comment, repository: { id: 1 } }
    : { pull_request: { number: 7 } },
};
const core = { info() {} };
const script = fs.readFileSync(process.argv[2], 'utf8');
new AsyncFunction('github', 'context', 'core', script)(github, context, core)
  .then(() => console.log(JSON.stringify(calls)))
  .catch((e) => { console.error(e); process.exit(1); });
`

type claCommit struct {
	Author *claUser `json:"author"`
	SHA    string   `json:"sha"`
	Commit struct {
		Author struct {
			Name string `json:"name"`
		} `json:"author"`
	} `json:"commit"`
}

type claUser struct {
	Login string `json:"login"`
	ID    int    `json:"id"`
}

type claComment struct {
	Body      string  `json:"body"`
	ID        int     `json:"id"`
	CreatedAt string  `json:"created_at"`
	User      claUser `json:"user"`
}

type claScenario struct {
	Opener  claUser     `json:"opener"`
	Commits []claCommit `json:"commits"`
	// Reported is the commit count the pull request states, when it is more
	// than the commits the list returns.
	Reported int         `json:"reported,omitempty"`
	Signed   []claSigned `json:"signed,omitempty"`
	Comment  *claComment `json:"comment,omitempty"`
}

type claSigned struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

type claCalls struct {
	Statuses []struct {
		State string `json:"state"`
	} `json:"statuses"`
	Writes   []json.RawMessage `json:"writes"`
	Comments []string          `json:"comments"`
}

func authoredBy(login string, id int) claCommit {
	var c claCommit
	c.SHA = "c-" + login
	c.Author = &claUser{Login: login, ID: id}
	c.Commit.Author.Name = login
	return c
}

// runCLA runs the workflow's script for the scenario.
func runCLA(t *testing.T, s claScenario) claCalls {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("the CLA workflow test needs node")
	}
	doc := readYAML(t, ".github/workflows/cla.yml")
	steps, ok := field(t, doc, "jobs", "cla", "steps").([]any)
	if !ok || len(steps) != 1 {
		t.Fatalf("the cla job must have the one script step, has %v", steps)
	}
	script, ok := field(t, steps[0], "with", "script").(string)
	if !ok {
		t.Fatal("the CLA step has no script")
	}
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "script.js")
	harnessPath := filepath.Join(dir, "harness.js")
	for path, content := range map[string]string{scriptPath: script, harnessPath: claHarness} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	input, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), node, harnessPath, scriptPath, string(input))
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var stderr []byte
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr = exitErr.Stderr
		}
		t.Fatalf("node: %v\n%s", err, stderr)
	}
	var calls claCalls
	if err := json.Unmarshal(out, &calls); err != nil {
		t.Fatalf("harness output %q: %v", out, err)
	}
	return calls
}

// The status is decided by who sent the pull request as well as by the
// authors the commits name: an author is the email its maker chose.
func TestCLAStatusRequiresTheOpenerToSign(t *testing.T) {
	signed := []claSigned{{Name: "alice", ID: 1}}
	for _, tt := range []struct {
		name string
		s    claScenario
		want string
	}{
		{
			"commit by an exempt bot's email, opened by an unsigned user",
			claScenario{Opener: claUser{"mallory", 9}, Commits: []claCommit{authoredBy("github-actions[bot]", 41898282)}, Signed: signed},
			"failure",
		},
		{
			"commit by a signed contributor's email, opened by an unsigned user",
			claScenario{Opener: claUser{"mallory", 9}, Commits: []claCommit{authoredBy("alice", 1)}, Signed: signed},
			"failure",
		},
		{
			"opened by a signed user with a signed author",
			claScenario{Opener: claUser{"alice", 1}, Commits: []claCommit{authoredBy("alice", 1)}, Signed: signed},
			"success",
		},
		{
			"opened by a signed user, with a bot's commit added",
			claScenario{Opener: claUser{"alice", 1}, Commits: []claCommit{authoredBy("alice", 1), authoredBy("coderabbitai[bot]", 2)}, Signed: signed},
			"success",
		},
		{
			"opened by a signed user with an unsigned author",
			claScenario{Opener: claUser{"alice", 1}, Commits: []claCommit{authoredBy("alice", 1), authoredBy("bob", 3)}, Signed: signed},
			"failure",
		},
		{
			"opened by an exempt bot, with its own commit",
			claScenario{Opener: claUser{"dependabot[bot]", 49699333}, Commits: []claCommit{authoredBy("dependabot[bot]", 49699333)}, Signed: signed},
			"success",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := runCLA(t, tt.s)
			if len(calls.Statuses) != 1 || calls.Statuses[0].State != tt.want {
				t.Errorf("statuses = %+v, want one %s", calls.Statuses, tt.want)
			}
			if tt.want == "failure" && len(calls.Comments) == 0 {
				t.Error("a failing status must come with the comment that says who hasn't signed")
			}
		})
	}
}

func TestCLAOpenerNamedInTheComment(t *testing.T) {
	calls := runCLA(t, claScenario{
		Opener:  claUser{"mallory", 9},
		Commits: []claCommit{authoredBy("github-actions[bot]", 41898282)},
	})
	if len(calls.Comments) != 1 || !strings.Contains(calls.Comments[0], "@mallory") {
		t.Errorf("the comment must name the opener: %q", calls.Comments)
	}
}

// An opener who authored none of the commits can sign, and so can be
// recorded; someone with no part in the pull request can't.
func TestCLASigningByTheOpener(t *testing.T) {
	comment := func(login string, id int) *claComment {
		return &claComment{Body: "I have read the CLA Document and I hereby sign the CLA", ID: 5, CreatedAt: "2026-01-01T00:00:00Z", User: claUser{login, id}}
	}
	commits := []claCommit{authoredBy("github-actions[bot]", 41898282)}

	calls := runCLA(t, claScenario{Opener: claUser{"mallory", 9}, Commits: commits, Comment: comment("mallory", 9)})
	if len(calls.Writes) != 1 || len(calls.Statuses) != 1 || calls.Statuses[0].State != "success" {
		t.Errorf("the opener's signature must be recorded: writes %d, statuses %+v", len(calls.Writes), calls.Statuses)
	}

	calls = runCLA(t, claScenario{Opener: claUser{"mallory", 9}, Commits: commits, Comment: comment("eve", 11)})
	if len(calls.Writes) != 0 || len(calls.Statuses) != 1 || calls.Statuses[0].State != "failure" {
		t.Errorf("a stranger's signature must not be recorded: writes %d, statuses %+v", len(calls.Writes), calls.Statuses)
	}
}

// GitHub lists at most 250 commits, so a pull request stating more than
// the list returned is judged red, not on the commits that came back.
func TestCLAStatusFailsWhenCommitsAreNotAllListed(t *testing.T) {
	calls := runCLA(t, claScenario{
		Opener:   claUser{"alice", 1},
		Commits:  []claCommit{authoredBy("alice", 1)},
		Signed:   []claSigned{{"alice", 1}},
		Reported: 251,
	})
	if len(calls.Statuses) != 1 || calls.Statuses[0].State != "failure" {
		t.Errorf("statuses = %+v, want one failure", calls.Statuses)
	}
}
