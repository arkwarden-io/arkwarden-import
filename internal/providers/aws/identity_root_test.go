// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// verify and drift read a root with its environment's role: assumed once
// for every root of the account, left to the provider block where that
// assumes it, and never replaced by the run's own credentials.
func TestUseIdentity(t *testing.T) {
	useEnvironmentCredentials(t, "test")
	ctx := newRun(t)
	var asked []string
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		role := r.Form.Get("RoleArn")
		asked = append(asked, role+"|"+r.Form.Get("ExternalId"))
		if strings.HasSuffix(role, "/denied") {
			http.Error(w, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>no</Message></Error></ErrorResponse>`, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		fmt.Fprint(w, recordAssumeRole)
	}))
	t.Cleanup(sts.Close)
	t.Setenv("AWS_ENDPOINT_URL_STS", sts.URL)
	const role = "arn:aws:iam::111111111111:role/reader"
	use := func(name, blockRole, region string) (map[string]string, error) {
		return (&Provider{}).UseIdentity(ctx, harvest.RootIdentity{
			Identity: map[string]string{"assume_role": name}, Scope: "111111111111",
			Region: region, RoleARN: blockRole, Settings: map[string]any{"external-id": "ext-1"},
		})
	}

	for _, region := range []string{"eu-west-1", "eu-west-2"} {
		env, err := use("reader", "", region)
		if err != nil || env["AWS_ACCESS_KEY_ID"] != "ASIA" || env["AWS_SESSION_TOKEN"] != "token" {
			t.Errorf("%s: got %v, %v, want the role's credentials", region, env, err)
		}
	}
	if want := []string{role + "|ext-1"}; !slices.Equal(asked, want) {
		t.Errorf("AssumeRole asked %q, want %q, once", asked, want)
	}
	asked = nil
	if env, err := use("reader", role, "eu-west-1"); err != nil || env != nil || len(asked) != 0 {
		t.Errorf("a block that assumes the role: got %v, %v, asked %q, want nothing to add", env, err, asked)
	}
	if env, err := use("reader", "arn:aws:iam::111111111111:role/other", "eu-west-1"); err == nil || env != nil {
		t.Errorf("a block that assumes another role: got %v, %v, want an error", env, err)
	}
	if env, err := use("denied", "", "eu-west-1"); err == nil || env != nil || !strings.Contains(err.Error(), "role/denied") {
		t.Errorf("a role that can't be assumed: got %v, %v, want an error naming it", env, err)
	}
}
