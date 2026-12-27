// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !minimal || azure

package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
)

func azureState(workspace string, settings map[string]string) drift.BackendState {
	state := drift.BackendState{Workspace: workspace, Settings: map[string]cty.Value{
		"storage_account_name": cty.StringVal("tfstate"), "container_name": cty.StringVal("state"), "key": cty.StringVal("app.tfstate"),
	}}
	for name, v := range settings {
		if v == "" {
			delete(state.Settings, name)
			continue
		}
		state.Settings[name] = cty.StringVal(v)
	}
	return state
}

// clearAzureEnv unsets every variable the azurerm backend reads.
func clearAzureEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		for _, prefix := range []string{"ARM_", "AZURE_", "ACTIONS_ID_TOKEN_", "SYSTEM_", "MSI_"} {
			if strings.HasPrefix(name, prefix) {
				t.Setenv(name, "")
			}
		}
	}
}

func TestAzureRMHasAStateLookup(t *testing.T) {
	t.Parallel()
	if StateLookups()["azurerm"] == nil {
		t.Error("drift runs Terraform on an azurerm root without looking for its state")
	}
}

func TestAzureStateBlob(t *testing.T) {
	clearAzureEnv(t)
	b, err := azureStateBlob(azureState("default", map[string]string{"access_key": "a2V5"}))
	if err != nil {
		t.Fatal(err)
	}
	if b.Account != "tfstate" || b.Container != "state" || b.Name != "app.tfstate" || b.Suffix != "core.windows.net" || b.Key != "a2V5" || b.Credential != nil {
		t.Errorf("blob %+v", b)
	}

	t.Setenv("ARM_ENVIRONMENT", "usgovernment")
	t.Setenv("ARM_SAS_TOKEN", "sig=x")
	if b, err = azureStateBlob(azureState("blue", nil)); err != nil {
		t.Fatal(err)
	}
	if b.Name != "app.tfstateenv:blue" || b.Suffix != "core.usgovcloudapi.net" || b.SAS != "sig=x" {
		t.Errorf("blob %+v", b)
	}
}

func TestAzureStateCredentials(t *testing.T) {
	secretFile := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secretFile, []byte("s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sp := map[string]string{"ARM_TENANT_ID": "tenant", "ARM_CLIENT_ID": "client"}
	listKeys := map[string]string{"resource_group_name": "rg", "subscription_id": "sub"}
	for name, c := range map[string]struct {
		env      map[string]string
		settings map[string]string
		want     string
	}{
		"azure cli":     {settings: listKeys, want: "*azidentity.AzureCLICredential"},
		"client secret": {env: sp, settings: map[string]string{"use_azuread_auth": "true", "client_secret_file_path": secretFile}, want: "*azidentity.ClientSecretCredential"},
		"github oidc": {
			env: map[string]string{
				"ARM_TENANT_ID": "tenant", "ARM_CLIENT_ID": "client", "ARM_USE_OIDC": "true", "ARM_USE_AZUREAD": "true",
				"ACTIONS_ID_TOKEN_REQUEST_URL": "https://token.example", "ACTIONS_ID_TOKEN_REQUEST_TOKEN": "t",
			},
			want: "*azidentity.ClientAssertionCredential",
		},
		"aks": {
			env:      map[string]string{"AZURE_TENANT_ID": "tenant", "AZURE_CLIENT_ID": "client", "AZURE_FEDERATED_TOKEN_FILE": secretFile},
			settings: map[string]string{"use_azuread_auth": "true", "use_aks_workload_identity": "true"},
			want:     "*azidentity.ClientAssertionCredential",
		},
		"managed identity": {settings: map[string]string{"use_azuread_auth": "true", "use_msi": "true"}, want: "*azidentity.ManagedIdentityCredential"},
	} {
		t.Run(name, func(t *testing.T) {
			clearAzureEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			b, err := azureStateBlob(azureState("default", c.settings))
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%T", b.Credential); got != c.want {
				t.Errorf("credential %s, want %s", got, c.want)
			}
		})
	}
}

func TestAzureStateRefusals(t *testing.T) {
	clearAzureEnv(t)
	for want, settings := range map[string]map[string]string{
		"storage_account_name":             {"storage_account_name": ""},
		"container_name":                   {"container_name": "../x"},
		"key":                              {"key": "/app.tfstate"},
		"metadata_host":                    {"metadata_host": "example.com"},
		"environment":                      {"environment": "stack"},
		"resource_group_name":              {},
		"subscription_id":                  {"resource_group_name": "rg"},
		"lookup_blob_endpoint":             {"access_key": "a2V5", "lookup_blob_endpoint": "true"},
		"use_cli":                          {"use_azuread_auth": "true", "use_cli": "false"},
		"msi_endpoint":                     {"use_azuread_auth": "true", "use_msi": "true", "msi_endpoint": "http://msi.example"},
		"use_azuread_auth":                 {"use_azuread_auth": "maybe"},
		"client_certificate_path":          {"use_azuread_auth": "true", "tenant_id": "t", "client_id": "c", "client_certificate_path": "/nonexistent.pfx"},
		"doesn't know the backend's proxy": {"proxy": "x"},
	} {
		t.Run(want, func(t *testing.T) {
			_, err := azureStateBlob(azureState("default", settings))
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error %v, want one naming %q", err, want)
			}
		})
	}
}

func TestOIDCToken(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer request" || r.URL.Query().Get("audience") != "api://AzureADTokenExchange" || r.URL.Query().Get("v") != "1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"value":"id-token"}`))
	}))
	defer server.Close()
	token, err := oidcToken(context.Background(), server.URL+"?v=1", "request", "api://AzureADTokenExchange")
	if err != nil || token != "id-token" {
		t.Errorf("token %q, %v", token, err)
	}
	if _, err := oidcToken(context.Background(), server.URL, "request", "api://AzureADTokenExchange"); err == nil {
		t.Error("a refused request gave a token")
	}
}
