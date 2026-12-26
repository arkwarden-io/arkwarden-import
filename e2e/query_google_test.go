// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || google)

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/google"
	"github.com/arkwarden-io/arkwarden-import/internal/tfquery"
)

// TestGoogleQuery enables a service in the project of floci-gcp
// (testdata/google-query) and takes it through the query service, which
// lists it through Terraform's list resources (see checkQueryRoundTrip).
// The other services, and the stand-in for Cloud Asset Inventory, have no
// part in the round trip. Then it reports how listers and list resources
// differ (see reportListersAgainstQuery).
func TestGoogleQuery(t *testing.T) {
	endpoint := os.Getenv(google.EndpointEnv)
	if endpoint == "" {
		skipUnconfigured(t, google.EndpointEnv+" is not set; start floci-gcp in e2e/compose.yaml")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("%s=%s: the test creates resources, so it only runs against a local emulator", google.EndpointEnv, endpoint)
	}
	isolateGoogleConfig(t, endpoint)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cache := t.TempDir()
	_, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugins := pluginCacheDir(cache)
	state := seed(ctx, t, "google-query", execPath, plugins)

	checkQueryRoundTrip(ctx, t, queryRoundTrip{
		command:  "google",
		scope:    []string{"--projects=" + googleProject, "--regions=global"},
		typ:      "google_project_service",
		identity: map[string]string{"project": googleProject, "service": "pubsub.googleapis.com"},
		file:     "project.tf",
		plugins:  plugins,
	})

	// cloud_asset searches the stand-in (see assetSearch), so what only the
	// query finds, of its types, is what the search wasn't told of; the
	// list resources read floci-gcp itself.
	queryPath, err := tfquery.Binary().Find(ctx, "", filepath.Join(plugins, "terraform"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(google.EndpointEnv, assetSearch(t, endpoint, state).URL)
	reportListersAgainstQuery(ctx, t, queryPath, plugins, queryComparison{
		emulator: "floci-gcp, with a stand-in for Cloud Asset Inventory",
		types: map[string]string{
			"google_pubsub_topic":    "cloud_asset",
			"google_service_account": "cloud_asset",
			"google_storage_bucket":  "cloud_asset",
		},
		command: "google",
		scope:   []string{"--projects=" + googleProject, "--regions=global"},
		request: tfquery.Request{
			Provider: rootfile.Provider{
				Name: "google", Source: "hashicorp/google", Version: "8.12.0",
				Config: map[string]interface{}{"project": googleProject},
			},
			ProviderName: "google",
		},
	})
}
