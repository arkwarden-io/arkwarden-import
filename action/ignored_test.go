// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	ignoredPath = "/api/v1/import/ignored"
	firstPage   = ignoredPath + "?provider=AWS&account=123456789012"
	otherPage   = ignoredPath + "?provider=GCP&account=shop-prod"
)

// accountsBinary stands in for arkwarden-import --print-accounts.
const accountsBinary = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$RUNNER_TEMP/args.log"
if [[ -n "${FAKE_OLD-}" ]]; then echo 'Error: unknown flag: --print-accounts' >&2; exit 1; fi
if [[ -n "${FAKE_EXIT-}" ]]; then exit "$FAKE_EXIT"; fi
printf 'AWS 123456789012\nGCP shop-prod\n'
`

// ignoreStep runs the Ignore list step against cp and returns the list it
// wrote, "" for none, and the arguments it left for the import.
func ignoreStep(t *testing.T, cp *controlPlane, env map[string]string) (list string, args []string, out string, err error) {
	t.Helper()
	if _, lookErr := os.Stat("/usr/bin/curl"); lookErr != nil {
		t.Skip("curl isn't installed")
	}
	all := map[string]string{
		"URL":                                 cp.URL + "/",
		"DISCOVER":                            "false",
		"ACTIONS_ID_TOKEN_REQUEST_URL":        cp.URL + "/oidc?api-version=2.0",
		"ACTIONS_ID_TOKEN_REQUEST_TOKEN":      oidcRequestToken,
		"ARKWARDEN_IMPORT_UPLOAD_RETRY_DELAY": "0",
	}
	for k, v := range env {
		all[k] = v
	}
	dir, out, err := runStep(t, "Ignore list", accountsBinary, nil, all)
	saved := filepath.Join(dir, "arkwarden-import-import-args")
	if all["DISCOVER"] == "true" {
		saved = filepath.Join(dir, "arkwarden-import-discover-args")
	}
	data, readErr := os.ReadFile(saved)
	if readErr != nil {
		t.Fatal(readErr)
	}
	written, _ := os.ReadFile(filepath.Join(dir, "arkwarden-import-ignore.json"))
	for _, name := range []string{"arkwarden-import-ignore.json", "arkwarden-import-accounts"} {
		if info, statErr := os.Stat(filepath.Join(dir, name)); statErr == nil && info.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %o, want 600", name, info.Mode().Perm())
		}
	}
	for _, arg := range strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		args = append(args, strings.Replace(arg, dir, "$TEMP", 1))
	}
	log, _ := os.ReadFile(filepath.Join(dir, "args.log"))
	for _, secret := range []string{runToken, oidcToken, oidcRequestToken} {
		if strings.Contains(string(log), secret) || strings.Contains(string(data), secret) {
			t.Errorf("a token is in the arguments:\n%s\n%s", log, data)
		}
		// The session's token is named to the runner's log mask only.
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, secret) && !strings.HasPrefix(line, "::add-mask::") {
				t.Errorf("a token is in the output: %s", line)
			}
		}
	}
	return string(written), args, out, err
}

func TestIgnoreListStepReadsEveryPage(t *testing.T) {
	cp := newControlPlane(t)
	cp.answers[firstPage] = `{"version":1,"resources":[{"provider":"AWS","account":"123456789012","type":"aws_iam_role","id":"arn:aws:iam::123456789012:role/ci-deploy","alt":"ci-deploy"}],"next":"a+b"}`
	cp.answers[firstPage+"&cursor=a%2Bb"] = `{"version":1,"resources":[{"provider":"AWS","account":"123456789012","type":"aws_s3_bucket","id":"logs"}],"next":null}`
	cp.answers[otherPage] = `{"version":1,"resources":[],"next":null}`
	list, args, out, err := ignoreStep(t, cp, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := `{"version":1,"resources":[{"provider":"AWS","account":"123456789012","type":"aws_iam_role","id":"arn:aws:iam::123456789012:role/ci-deploy","alt":"ci-deploy"},` +
		`{"provider":"AWS","account":"123456789012","type":"aws_s3_bucket","id":"logs"}],"next":null}`
	if strings.TrimSpace(list) != want {
		t.Errorf("list = %s", list)
	}
	if !slices.Equal(args, []string{"import", "--ignore=$TEMP/arkwarden-import-ignore.json"}) {
		t.Errorf("args = %q", args)
	}
}

func TestIgnoreListStepWithoutAList(t *testing.T) {
	cp := newControlPlane(t)
	cp.queue(ignoredPath, 404)
	list, args, out, err := ignoreStep(t, cp, nil)
	if err != nil || list != "" || !slices.Equal(args, []string{"import"}) {
		t.Errorf("err %v, list %q, args %q\n%s", err, list, args, out)
	}
	if !strings.Contains(out, "::warning::control plane: it keeps no ignore list") {
		t.Errorf("no warning:\n%s", out)
	}
}

// A pinned binary from before the list says so, and an import still stops.
func TestIgnoreListStepWithAnOlderBinary(t *testing.T) {
	for _, discover := range []string{"false", "true"} {
		cp := newControlPlane(t)
		list, args, out, err := ignoreStep(t, cp, map[string]string{"FAKE_OLD": "1", "DISCOVER": discover})
		if (err != nil) != (discover == "false") || list != "" || len(args) != 1 || cp.count(ignoredPath) != 0 {
			t.Errorf("err %v, list %q, args %q\n%s", err, list, args, out)
		}
		if !strings.Contains(out, "can't read the ignored list") || !strings.Contains(out, "version input") {
			t.Errorf("discover=%s: doesn't say to update the version:\n%s", discover, out)
		}
	}
}

func TestIgnoreListStepFailures(t *testing.T) {
	good := `{"version":1,"resources":[],"next":null}`
	for name, tc := range map[string]struct {
		status int
		answer string
		env    map[string]string
		want   string
	}{
		"server error":    {status: 500, want: "reading the ignore list of AWS 123456789012 failed"},
		"refused":         {status: 403, want: "HTTP 403"},
		"not a list":      {answer: `{"ok":true}`, want: "isn't one"},
		"another account": {answer: `{"version":1,"resources":[{"provider":"AWS","account":"999999999999","type":"t","id":"i"}],"next":null}`, want: "isn't one"},
		"the same page":   {answer: `{"version":1,"resources":[],"next":"x"}`, want: "same page again"},
		"accounts":        {env: map[string]string{"FAKE_EXIT": "1"}, want: "can't be told"},
	} {
		for _, discover := range []string{"false", "true"} {
			t.Run(name+" discover="+discover, func(t *testing.T) {
				cp := newControlPlane(t)
				cp.answers[otherPage] = good
				cp.answers[ignoredPath] = tc.answer
				if tc.status != 0 {
					cp.queue(ignoredPath, tc.status)
				}
				env := map[string]string{"DISCOVER": discover}
				for k, v := range tc.env {
					env[k] = v
				}
				list, args, out, err := ignoreStep(t, cp, env)
				if (err != nil) != (discover == "false") {
					t.Errorf("err = %v\n%s", err, out)
				}
				if list != "" || len(args) != 1 || !strings.Contains(out, tc.want) {
					t.Errorf("list %q, args %q, want %q in\n%s", list, args, tc.want, out)
				}
			})
		}
	}
}

// The list takes --ignore's place, so a run that names its own is refused.
func TestIgnoreListStepRefusesAnotherList(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(config, []byte("ignore: mine.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cp := newControlPlane(t)
	_, _, out, err := ignoreStep(t, cp, map[string]string{"CONFIG": config})
	if err == nil || !strings.Contains(out, "doesn't go with control-plane-url") || cp.count(ignoredPath) != 0 {
		t.Errorf("err %v\n%s", err, out)
	}
}

// A configuration file named in args is checked as the config input's is.
func TestIgnoreListStepRefusesAListOfAConfigInArgs(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash isn't installed")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "arkwarden.yaml")
	if err := os.WriteFile(config, []byte("settings:\n  ignore: mine.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := "import\x00aws\x00--config=" + config + "\x00"
	if err := os.WriteFile(filepath.Join(dir, "arkwarden-import-import-args"), []byte(saved), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "ignored.sh")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "RUNNER_TEMP=" + dir, "BINARY=false"}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "ignore setting doesn't go with control-plane-url") {
		t.Errorf("err %v\n%s", err, out)
	}
}
