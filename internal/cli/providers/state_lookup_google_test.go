// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !minimal || google

package providers

import (
	"reflect"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate/stores/gcs"
)

func TestGCSStateObject(t *testing.T) {
	for _, name := range []string{
		"GOOGLE_OAUTH_ACCESS_TOKEN", "GOOGLE_BACKEND_CREDENTIALS", "GOOGLE_BACKEND_IMPERSONATE_SERVICE_ACCOUNT",
		"GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT", "GOOGLE_BACKEND_UNIVERSE_DOMAIN", "GOOGLE_UNIVERSE_DOMAIN",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("GOOGLE_CREDENTIALS", "env-credentials.json")
	t.Setenv("GOOGLE_IMPERSONATE_SERVICE_ACCOUNT", "env@example.iam.gserviceaccount.com")
	t.Setenv("GOOGLE_STORAGE_CUSTOM_ENDPOINT", "https://storage.example.com/storage/v1/")
	if StateLookups()["gcs"] == nil {
		t.Fatal("drift has no lookup of the gcs backend's state")
	}
	state := drift.BackendState{Workspace: "blue", Settings: map[string]cty.Value{
		"bucket": cty.StringVal("b"), "prefix": cty.StringVal("/app/"), "encryption_key": cty.StringVal("not-needed-to-list"),
		"impersonate_service_account_delegates": cty.TupleVal([]cty.Value{cty.StringVal("d@example.iam.gserviceaccount.com")}),
	}}
	want := gcs.Object{
		Bucket: "b", Name: "app/blue.tfstate", Credentials: "env-credentials.json",
		ImpersonateServiceAccount: "env@example.iam.gserviceaccount.com", Delegates: []string{"d@example.iam.gserviceaccount.com"},
		Endpoint: "https://storage.example.com/storage/v1/",
	}
	if got, err := gcsStateObject(state); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}

	// An access token comes before any credentials, and the backend's own
	// variable for them before the provider's.
	t.Setenv("GOOGLE_BACKEND_CREDENTIALS", "backend-credentials.json")
	if got, err := gcsStateObject(state); err != nil || got.Credentials != "backend-credentials.json" {
		t.Errorf("%+v, %v", got, err)
	}
	t.Setenv("GOOGLE_OAUTH_ACCESS_TOKEN", "invented-token")
	if got, err := gcsStateObject(state); err != nil || got.AccessToken != "invented-token" || got.Credentials != "" {
		t.Errorf("%+v, %v", got, err)
	}

	for name, settings := range map[string]map[string]cty.Value{
		"no bucket":       {},
		"unknown setting": {"bucket": cty.StringVal("b"), "universe_domain": cty.StringVal("example.com")},
		"not a string":    {"bucket": cty.NumberIntVal(1)},
	} {
		if _, err := gcsStateObject(drift.BackendState{Workspace: "default", Settings: settings}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
