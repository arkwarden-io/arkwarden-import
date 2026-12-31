// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"fmt"
	"strings"
	"testing"
)

const oidcHeader = "X-GitHub-OIDC-Token"

// annotations are the lines of the output that start with the command and hold text.
func annotations(output, command, text string) []string {
	var found []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "::"+command+"::") && strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

func TestUploadWithControlPlaneTokenSendsAFreshOIDCTokenWithEachDocument(t *testing.T) {
	cp := newControlPlane(t)
	cp.freshOIDC = true
	res := upload(t, cp, map[string]string{"TOKEN": runToken})
	if res.err != nil {
		t.Fatalf("upload failed: %v\n%s", res.err, res.output)
	}
	if cp.count(sessionPath) != 0 {
		t.Error("a session was opened")
	}
	if cp.oidcRequests != len(documents) {
		t.Errorf("%d OIDC tokens requested, want %d", cp.oidcRequests, len(documents))
	}
	for i, doc := range documents {
		h := cp.headers["/api/v1/ingest/"+doc]
		token := fmt.Sprintf("%s-%d", oidcToken, i+1)
		if got := h.Get(oidcHeader); got != token {
			t.Errorf("%s: %s is %q, want %q", doc, oidcHeader, got, token)
		}
		if got := h.Get("Authorization"); got != "Bearer "+runToken {
			t.Errorf("%s: Authorization is %q", doc, got)
		}
		// Masked before anything else, and printed nowhere else.
		mask := "::add-mask::" + token + "\n"
		if !strings.Contains(res.output, mask) || strings.Contains(strings.ReplaceAll(res.output, mask, ""), token) {
			t.Errorf("%s: the OIDC token isn't masked, or is printed:\n%s", doc, res.output)
		}
	}
	if want := "arkwarden-import-api:" + cp.URL; cp.audience != want {
		t.Errorf("token audience is %q, want %q", cp.audience, want)
	}
	if strings.Contains(res.output, "::warning::") {
		t.Errorf("unexpected warning:\n%s", res.output)
	}
}

func TestUploadWithControlPlaneTokenSendsTheOIDCTokenToIngestOnly(t *testing.T) {
	cp := newControlPlane(t)
	cp.answers[evidencePath] = evidenceAnswer(cp, "pending")
	cp.answers[completePath] = `{"id":"x","status":"complete","expires_at":"2027-11-28T10:00:00Z"}`
	res := uploadEvidence(t, cp, map[string]string{"TOKEN": runToken})
	if res.err != nil {
		t.Fatalf("upload failed: %v\n%s", res.err, res.output)
	}
	for _, path := range []string{evidencePath, completePath, storagePrefix + "report.json"} {
		if cp.count(path) != 1 {
			t.Fatalf("%s: %d requests, want 1\n%s", path, cp.count(path), res.output)
		}
	}
	for path, h := range cp.headers {
		if got, want := h.Get(oidcHeader) != "", strings.HasPrefix(path, "/api/v1/ingest/"); got != want {
			t.Errorf("%s: %s sent is %t, want %t", path, oidcHeader, got, want)
		}
	}
}

func TestIgnoreListStepWithControlPlaneTokenSendsNoOIDCToken(t *testing.T) {
	cp := newControlPlane(t)
	for _, page := range []string{firstPage, otherPage} {
		cp.answers[page] = `{"version":1,"resources":[],"next":null}`
	}
	if _, _, out, err := ignoreStep(t, cp, map[string]string{"TOKEN": runToken}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(cp.headers) == 0 || cp.oidcRequests != 0 {
		t.Errorf("%d requests, %d OIDC tokens; want some and none", len(cp.headers), cp.oidcRequests)
	}
}

func TestUploadWithControlPlaneTokenGoesOnWithoutAnOIDCToken(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"no id-token permission": {"ACTIONS_ID_TOKEN_REQUEST_URL": "", "ACTIONS_ID_TOKEN_REQUEST_TOKEN": ""},
		"the request is refused": {"ACTIONS_ID_TOKEN_REQUEST_TOKEN": "wrong"},
	} {
		t.Run(name, func(t *testing.T) {
			cp := newControlPlane(t)
			env["TOKEN"] = runToken
			res := upload(t, cp, env)
			if res.err != nil {
				t.Fatalf("upload failed: %v\n%s", res.err, res.output)
			}
			for _, doc := range documents {
				path := "/api/v1/ingest/" + doc
				if cp.count(path) != 1 || cp.headers[path].Get(oidcHeader) != "" {
					t.Errorf("%s: %d requests, header %q", doc, cp.count(path), cp.headers[path].Get(oidcHeader))
				}
			}
			if got := annotations(res.output, "warning", "may not show"); len(got) != 1 {
				t.Errorf("%d warnings, want 1:\n%s", len(got), res.output)
			}
			if strings.Contains(res.output, "::error::") || !strings.Contains(res.output, "id-token: write") {
				t.Errorf("want a warning that names id-token: write:\n%s", res.output)
			}
		})
	}
}

func TestUploadSaysWhichDocumentsAreNotShownAndWhy(t *testing.T) {
	for _, tt := range []struct{ reason, level, want string }{
		{`,"reason":"ref_not_proven"`, "warning", "couldn't confirm the branch; give the job 'id-token: write'"},
		{`,"reason":"ref_not_default_branch"`, "notice", "only the default branch's results are shown"},
		{`,"reason":"default_branch_unknown"`, "warning", "the token names no default branch: create a new token for the repository in the control plane and enter its default branch"},
		{`,"reason":"repository_not_named"`, "warning", "use a token created for this repository"},
		{`,"reason":"new\n::error::x"`, "warning", "(reason: newerrorx)"},
		{`,"reason":7`, "warning", "the control plane gave no reason"},
		{``, "warning", "the control plane gave no reason"},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			// Both flows read the answer.
			for _, token := range []string{"", runToken} {
				cp := newControlPlane(t)
				for _, doc := range []string{"run", "gate"} {
					cp.answers["/api/v1/ingest/"+doc] = `{"projected":false,"authoritative":false` + tt.reason + `}`
				}
				cp.queue("/api/v1/ingest/run", 201)
				res := upload(t, cp, map[string]string{"TOKEN": token})
				if res.err != nil {
					t.Fatalf("upload failed: %v\n%s", res.err, res.output)
				}
				got := annotations(res.output, tt.level, "not shown")
				if len(got) != 1 || !strings.Contains(got[0], "(run, gate)") || !strings.Contains(got[0], tt.want) {
					t.Errorf("want one %s for run and gate with %q:\n%s", tt.level, tt.want, res.output)
				}
				if len(annotations(res.output, "warning", "")) > 1 || strings.Contains(res.output, "\n::error::") {
					t.Errorf("unexpected annotations:\n%s", res.output)
				}
				if tt.level == "notice" && strings.Contains(res.output, "::warning::") {
					t.Errorf("unexpected warning:\n%s", res.output)
				}
			}
		})
	}
}

func TestUploadPutsSeveralReasonsInOneWarning(t *testing.T) {
	cp := newControlPlane(t)
	cp.answers["/api/v1/ingest/run"] = `{"projected":false,"reason":"ref_not_default_branch"}`
	cp.answers["/api/v1/ingest/gate"] = `{"projected":false,"reason":"ref_not_proven"}`
	res := upload(t, cp, map[string]string{"TOKEN": runToken})
	got := annotations(res.output, "warning", "not shown")
	if len(got) != 1 || !strings.Contains(got[0], "(run)") || !strings.Contains(got[0], "(gate)") || len(annotations(res.output, "notice", "not shown")) != 0 {
		t.Errorf("want one warning for both:\n%s", res.output)
	}
}

func TestUploadSaysWhatIsNotShownWhenALaterDocumentFails(t *testing.T) {
	cp := newControlPlane(t)
	cp.answers["/api/v1/ingest/run"] = `{"projected":false,"reason":"ref_not_proven"}`
	cp.queue("/api/v1/ingest/gate", 400)
	res := upload(t, cp, map[string]string{"TOKEN": runToken})
	if res.err == nil || len(annotations(res.output, "warning", "(run)")) != 1 {
		t.Errorf("want a failure and the warning for run: %v\n%s", res.err, res.output)
	}
}

func TestUploadSaysNothingForAShownOrUnreadableAnswer(t *testing.T) {
	for _, answer := range []string{`{"projected":true,"reason":"ref_not_proven"}`, `{"reason":"ref_not_proven"}`, `{"projected":"false"}`, `accepted`, `[false]`, ``} {
		t.Run(answer, func(t *testing.T) {
			cp := newControlPlane(t)
			for _, doc := range documents {
				cp.answers["/api/v1/ingest/"+doc] = answer
			}
			res := upload(t, cp, map[string]string{"TOKEN": runToken})
			if res.err != nil || strings.Contains(res.output, "not shown") || strings.Contains(res.output, "::warning::") {
				t.Errorf("want success and no message: %v\n%s", res.err, res.output)
			}
		})
	}
}
