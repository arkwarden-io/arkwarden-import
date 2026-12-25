// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	awsprovider "github.com/arkwarden-io/arkwarden-import/internal/providers/aws"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/azure"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/google"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const (
	devSubscription  = "00000000-0000-0000-0000-000000000001"
	prodSubscription = "00000000-0000-0000-0000-00000000000A"
	devClient        = "22222222-2222-2222-2222-222222222222"
)

func identityProvider(name string) harvest.Provider {
	switch name {
	case "aws":
		return &awsprovider.Provider{}
	case "azure":
		return &azure.Provider{}
	case "google":
		return &google.Provider{}
	}
	return nil
}

func writeFiles(t *testing.T, out string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(out, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// identityOutput writes an Azure root in each of three subscriptions, a
// Google root environments share, and the environments that name them.
func identityOutput(t *testing.T) (string, config.Environments) {
	t.Helper()
	out := t.TempDir()
	azureRoot := func(subscription string) string {
		return "provider \"azurerm\" {\n  features {}\n  subscription_id = \"" + subscription + "\"\n}\n"
	}
	writeFiles(t, out, map[string]string{
		"envs/dev/azure/a/providers.tf":                  azureRoot(devSubscription),
		"envs/prod/azure/b/providers.tf":                 azureRoot(strings.ToLower(prodSubscription)),
		"azure/c/providers.tf":                           azureRoot("00000000-0000-0000-0000-000000000003"),
		"google/europe-west2/providers.tf":               "provider \"google\" {\n  project = var.project\n}\n",
		"google/europe-west2/variables.tf":               "variable \"project\" {\n  default = \"shop-dev\"\n}\n",
		"google/europe-west2/vars/dev/terraform.tfvars":  "",
		"google/europe-west2/vars/prod/terraform.tfvars": "project = \"shop-prod\"\n",
	})
	scopes := func(key, id string) map[string]config.Section { return map[string]config.Section{key: {"ids": {id}}} }
	both := func(subscription, project string, azureID, googleID config.Identity) config.Environment {
		s := scopes("azure", subscription)
		maps.Copy(s, scopes("google", project))
		ids := map[string]config.Identity{"google": googleID}
		if azureID != nil {
			ids["azure"] = azureID
		}
		return config.Environment{Sections: s, Identities: ids}
	}
	sa := func(project string) config.Identity {
		return config.Identity{"impersonate_service_account": "reader@" + project + ".iam.gserviceaccount.com"}
	}
	return out, config.Environments{
		"dev":  both(devSubscription, "shop-dev", config.Identity{"client_id": devClient}, sa("shop-dev")),
		"prod": both(prodSubscription, "shop-prod", nil, sa("shop-prod")),
	}
}

// drift reads each root's cloud with the identity of its environment, and
// roots of several environments need no --environment where each has one.
func TestDriftReadsEachRootWithItsEnvironmentsIdentity(t *testing.T) {
	t.Parallel()
	out, envs := identityOutput(t)
	var mu sync.Mutex
	got := map[string]map[string]string{}
	options := DriftOptions{Out: out, Engine: EngineTerraform, Format: FormatText, Parallel: 2, Identities: envs, Provider: identityProvider, Names: []string{"aws", "azure", "google"}}
	options.check = func(_ context.Context, dir, _ string, opts drift.Options) (*drift.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		got[report.DriftRoot{Path: relativePath(out, dir), Environment: opts.Environment}.Name()] = opts.CloudEnv
		return &drift.Result{Backend: "s3", Resources: 1}, nil
	}
	if err := Drift(context.Background(), options, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	impersonate := func(project string) map[string]string {
		return map[string]string{"GOOGLE_IMPERSONATE_SERVICE_ACCOUNT": "reader@" + project + ".iam.gserviceaccount.com"}
	}
	want := map[string]map[string]string{
		"envs/dev/azure/a":           {"ARM_CLIENT_ID": devClient},
		"envs/prod/azure/b":          nil,
		"azure/c":                    nil,
		"google/europe-west2 (dev)":  impersonate("shop-dev"),
		"google/europe-west2 (prod)": impersonate("shop-prod"),
	}
	if !maps.EqualFunc(got, want, maps.Equal[map[string]string, map[string]string]) {
		t.Errorf("read with %v, want %v", got, want)
	}

	// Without identities, the run's credentials are one environment's.
	options.Identities = nil
	if err := Drift(context.Background(), options, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "--environment") {
		t.Errorf("no identities, no --environment: %v, want an error", err)
	}
}

// A root whose environment's credentials fail is reported by name as not
// read, by drift and verify, never as without drift, and nothing reads it
// with the run's own.
func TestCredentialsThatFailAreReportedByEnvironment(t *testing.T) {
	sts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>no</Message></Error></ErrorResponse>`, http.StatusForbidden)
	}))
	t.Cleanup(sts.Close)
	dir := t.TempDir()
	for name, value := range map[string]string{
		"AWS_ENDPOINT_URL_STS": sts.URL, "AWS_ACCESS_KEY_ID": "own-key", "AWS_SECRET_ACCESS_KEY": "own-secret", "AWS_SESSION_TOKEN": "",
		"AWS_PROFILE": "", "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_CONFIG_FILE": filepath.Join(dir, "none"), "AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "none"),
	} {
		t.Setenv(name, value)
	}
	out := t.TempDir()
	writeFiles(t, out, map[string]string{
		"envs/prod/aws/a/providers.tf": "provider \"aws\" {\n  region = \"eu-west-2\"\n  allowed_account_ids = [\"222222222222\"]\n}\n",
	})
	envs := config.Environments{"prod": {
		Sections:   map[string]config.Section{"aws": {"accounts": {"222222222222"}}},
		Identities: map[string]config.Identity{"aws": {"assume_role": "reader"}},
	}}
	options := DriftOptions{Out: out, Engine: EngineTerraform, Format: FormatText, Parallel: 1, Identities: envs, Provider: identityProvider, Names: []string{"aws"}}
	options.check = func(context.Context, string, string, drift.Options) (*drift.Result, error) {
		t.Error("the root was read")
		return nil, errors.New("read")
	}
	var w bytes.Buffer
	var exit *ExitError
	if err := Drift(context.Background(), options, &w); !errors.As(err, &exit) || exit.Code != report.ExitCouldNotRun {
		t.Fatalf("got %v, want exit %d", err, report.ExitCouldNotRun)
	}
	if s := w.String(); !strings.Contains(s, "not checked: environment prod's identity") || strings.Contains(s, "no drift") || strings.Contains(s, "own-secret") {
		t.Errorf("summary: %s", s)
	}

	c := &verifyChecker{options: VerifyOptions{Identities: envs, Provider: identityProvider, Names: []string{"aws"}}, run: out}
	root := c.check(context.Background(), verifyTarget{dir: filepath.Join(out, "envs", "prod", "aws", "a"), path: "envs/prod/aws/a"})
	if !strings.Contains(root.Error, "environment prod's identity") {
		t.Errorf("verify: %q", root.Error)
	}
}

// The state is read with the run's own credentials, and the cloud with the
// environment's identity.
func TestDriftKeepsTheRunsCredentialsForTheState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake Terraform is a shell script")
	}
	record := filepath.Join(t.TempDir(), "record")
	binary := filepath.Join(t.TempDir(), "terraform")
	script := `#!/bin/sh
case "$1" in
version) echo '{"terraform_version":"1.9.0"}'; exit 0 ;;
esac
echo "$1 ${ARM_CLIENT_ID:-own}" >> '` + record + `'
case "$1" in
state) echo '{"version":4,"resources":[{"mode":"managed","type":"azurerm_resource_group","name":"a","instances":[{}]}]}' ;;
show) exit 1 ;;
esac
`
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARM_CLIENT_ID", "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	out := t.TempDir()
	writeFiles(t, out, map[string]string{
		"azure/a/providers.tf": "provider \"azurerm\" {\n  subscription_id = \"" + devSubscription + "\"\n}\n",
	})
	envs := config.Environments{"dev": {
		Sections:   map[string]config.Section{"azure": {"subscriptions": {devSubscription}}},
		Identities: map[string]config.Identity{"azure": {"client_id": devClient}},
	}}
	options := DriftOptions{Out: out, Engine: EngineTerraform, TerraformPath: binary, Format: FormatText, Parallel: 1, Identities: envs, Provider: identityProvider, Names: []string{"azure"}}
	var w bytes.Buffer
	if err := Drift(context.Background(), options, &w); err == nil {
		t.Fatalf("a plan that failed: no error\n%s", w.String())
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(got); !strings.Contains(s, "state own\n") || !strings.Contains(s, "show "+devClient) || strings.Contains(s, "state "+devClient) || strings.Contains(s, "show own") {
		t.Errorf("Terraform ran as:\n%s\n%s", s, w.String())
	}
	if !strings.Contains(w.String(), "read with environment dev's identity") {
		t.Errorf("summary doesn't say whose identity failed: %s", w.String())
	}
}
