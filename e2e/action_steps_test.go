// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e

package e2e

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

// actionStep is one step of the Action, as action.yml has it.
type actionStep struct {
	Name string `yaml:"name"`
	If   string `yaml:"if"`
	Run  string `yaml:"run"`
}

// stepNamed returns the step of action.yml called name.
func stepNamed(t *testing.T, name string) actionStep {
	t.Helper()
	var action struct {
		Runs struct {
			Steps []actionStep `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join("..", "action.yml"))), &action); err != nil {
		t.Fatal(err)
	}
	for _, s := range action.Runs.Steps {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("action.yml has no step %q", name)
	return actionStep{}
}

// actionJob runs the Action's step scripts as a job does, with the real
// program, in a directory of its own, and keeps everything a reader of the job
// would see.
type actionJob struct {
	dir     string
	temp    string // the runner's files, where they aren't in dir
	env     []string
	console bytes.Buffer
}

func newActionJob(t *testing.T, env ...string) *actionJob {
	t.Helper()
	for _, tool := range []string{"bash", "jq", "curl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s isn't installed", tool)
		}
	}
	actionPath, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	j := &actionJob{dir: t.TempDir()}
	j.env = append(os.Environ(),
		"GITHUB_ACTION_PATH="+actionPath,
		"GITHUB_OUTPUT="+filepath.Join(j.dir, "github-output"),
		"GITHUB_STEP_SUMMARY="+filepath.Join(j.dir, "summary"),
		"RUNNER_TEMP="+j.dir,
		"BINARY="+importerBinary(t),
		"OUT=out",
	)
	j.env = append(j.env, env...)
	return j
}

// run runs script with env on top of the job's, and returns its exit code.
func (j *actionJob) run(t *testing.T, script string, env ...string) int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
	cmd.Dir = j.dir
	cmd.Env = append(append([]string{}, j.env...), env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	code := exitCodeOf(cmd.Run())
	t.Logf("step exit %d\n%s", code, tail(out.String(), 2000))
	j.console.Write(out.Bytes())
	return code
}

// file returns the job's file name, "" if there is none.
func (j *actionJob) file(name string) string {
	content, err := os.ReadFile(filepath.Join(j.dir, name))
	if err != nil {
		return ""
	}
	return string(content)
}

// ingest is a control plane that takes every document and keeps it.
type ingest struct {
	*httptest.Server
	mu     sync.Mutex
	bodies map[string]string
}

const (
	ingestOIDCRequest = "canary-oidc-request-5b1e9c0d7a"
	ingestOIDC        = "canary-oidc-token-8f2a6d41c3"
	ingestRunToken    = "canary-run-token-0c97be15aa"
)

func newIngest(t *testing.T) *ingest {
	t.Helper()
	cp := &ingest{bodies: map[string]string{}}
	cp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oidc" {
			_, _ = io.WriteString(w, `{"value":"`+ingestOIDC+`"}`)
			return
		}
		var body io.Reader = r.Body
		if r.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			body = zr
		}
		content, _ := io.ReadAll(body)
		cp.mu.Lock()
		cp.bodies[r.URL.Path] = string(content)
		cp.mu.Unlock()
		if r.URL.Path == "/api/v1/session" {
			_, _ = io.WriteString(w, `{"token":"`+ingestRunToken+`","expires_at":"2099-01-01T00:00:00Z"}`)
		}
	}))
	t.Cleanup(cp.Close)
	return cp
}

// document returns what was sent to /api/v1/ingest/<name>.
func (cp *ingest) document(name string) string {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	return cp.bodies["/api/v1/ingest/"+name]
}

// all is every body sent, in one text.
func (cp *ingest) all() string {
	cp.mu.Lock()
	defer cp.mu.Unlock()
	var b strings.Builder
	for _, body := range cp.bodies {
		b.WriteString(body + "\n")
	}
	return b.String()
}
