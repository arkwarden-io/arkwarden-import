// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !minimal || azure

package providers

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate/stores/azblob"
)

var (
	storageAccountName = regexp.MustCompile(`^[0-9a-z]{3,24}$`)
	containerName      = regexp.MustCompile(`^(\$root|[0-9a-z][0-9a-z-]{1,61}[0-9a-z])$`)
)

// azurermStateLookup looks for the state blob of an azurerm backend, only
// reading: Terraform's and OpenTofu's backend writes an empty state where
// it is missing.
func azurermStateLookup(ctx context.Context, state drift.BackendState) (bool, error) {
	blob, err := azureStateBlob(state)
	if err != nil {
		return false, err
	}
	exists, err := azblob.Exists(ctx, blob)
	if err != nil {
		return false, fmt.Errorf("looking for blob %s in container %s of storage account %s, which needs to list the container: %w", blob.Name, blob.Container, blob.Account, err)
	}
	return exists, nil
}

// azureBackend is the settings of an azurerm backend.
type azureBackend struct{ values map[string]string }

// setting is what the backend takes for name: the configuration's, else the
// first of the environment variables that is set.
func (a azureBackend) setting(name string, variables ...string) string {
	value := a.values[name]
	for _, v := range variables {
		value = cmp.Or(value, os.Getenv(v))
	}
	return strings.TrimSpace(value)
}

// flag is setting for a boolean that is otherwise fallback.
func (a azureBackend) flag(name string, fallback bool, variable string) (bool, error) {
	value := a.setting(name, variable)
	if value == "" {
		return fallback, nil
	}
	on, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("the backend's %s (or %s) isn't true or false", name, variable)
	}
	return on, nil
}

// valueOrFile is value, or the content of file, which must agree where both
// are given, as the backend requires.
func valueOrFile(name, value, file string) (string, error) {
	if file == "" {
		return value, nil
	}
	content, err := os.ReadFile(file) //nolint:gosec // G304: the file the backend is configured with
	if err != nil {
		return "", fmt.Errorf("the backend's %s: %w", name, err)
	}
	fromFile := strings.TrimSpace(string(content))
	if value != "" && value != fromFile {
		return "", fmt.Errorf("the backend's %s differs from the file's content: set one of them", name)
	}
	return fromFile, nil
}

// azureSettings returns the backend's settings as text, refusing those
// drift doesn't know.
func azureSettings(state drift.BackendState) (azureBackend, error) {
	a := azureBackend{values: map[string]string{}}
	for name, v := range state.Settings {
		switch name {
		case "storage_account_name", "container_name", "key", "resource_group_name", "subscription_id",
			"lookup_blob_endpoint", "environment", "metadata_host", "access_key", "sas_token", "use_azuread_auth",
			"tenant_id", "client_id", "client_id_file_path", "client_secret", "client_secret_file_path",
			"client_certificate", "client_certificate_path", "client_certificate_password",
			"use_oidc", "oidc_token", "oidc_token_file_path", "oidc_request_url", "oidc_request_token",
			"ado_pipeline_service_connection_id", "ado_service_connection_id",
			"use_msi", "msi_endpoint", "use_cli", "use_aks_workload_identity":
		case "snapshot", "endpoint", "timeout_seconds", "encryption_scope", "customer_provided_key":
			// Listing a container needs none of them.
			continue
		default:
			return a, fmt.Errorf("drift doesn't know the backend's %s", name)
		}
		switch v.Type() {
		case cty.String:
			a.values[name] = v.AsString()
		case cty.Bool:
			a.values[name] = strconv.FormatBool(v.True())
		default:
			return a, fmt.Errorf("the backend's %s isn't a string or a boolean", name)
		}
	}
	return a, nil
}

// azureStateBlob returns the state blob of an azurerm backend, and how the
// backend reaches it: its settings, else the environment variables it reads.
func azureStateBlob(state drift.BackendState) (azblob.Blob, error) {
	var blob azblob.Blob
	a, err := azureSettings(state)
	if err != nil {
		return blob, err
	}
	blob.Account, blob.Container, blob.Name = a.values["storage_account_name"], a.values["container_name"], a.values["key"]
	switch {
	case !storageAccountName.MatchString(blob.Account):
		return blob, errors.New("the backend's storage_account_name is missing or isn't a storage account name: set it in the backend block, or in the environment's backend.hcl")
	case !containerName.MatchString(blob.Container):
		return blob, errors.New("the backend's container_name is missing or isn't a container name: set it in the backend block, or in the environment's backend.hcl")
	case blob.Name == "" || strings.HasPrefix(blob.Name, "/"):
		return blob, errors.New("the backend's key is missing or starts with /: set it to the state blob's name")
	}
	// As the backend names a workspace's state.
	if state.Workspace != "default" {
		blob.Name += "env:" + state.Workspace
	}
	if a.setting("metadata_host", "ARM_METADATA_HOSTNAME", "ARM_METADATA_HOST") != "" {
		return blob, errors.New("drift doesn't read a cloud from metadata_host (or ARM_METADATA_HOSTNAME, ARM_METADATA_HOST): use environment public, usgovernment or china, or check this root with terraform plan")
	}
	switch strings.ToLower(a.setting("environment", "ARM_ENVIRONMENT")) {
	case "", "public", "global":
		blob.Suffix, blob.Options.Cloud = "core.windows.net", cloud.AzurePublic
	case "usgovernment", "usgovernmentl4", "usgovernmentl5", "dod":
		blob.Suffix, blob.Options.Cloud = "core.usgovcloudapi.net", cloud.AzureGovernment
	case "china":
		blob.Suffix, blob.Options.Cloud = "core.chinacloudapi.cn", cloud.AzureChina
	default:
		return blob, errors.New("drift doesn't know the backend's environment (or ARM_ENVIRONMENT): use public, usgovernment or china")
	}
	blob.Key = a.setting("access_key", "ARM_ACCESS_KEY")
	blob.SAS = strings.TrimPrefix(a.setting("sas_token", "ARM_SAS_TOKEN"), "?")
	if blob.EntraID, err = a.flag("use_azuread_auth", false, "ARM_USE_AZUREAD"); err != nil {
		return blob, err
	}
	if blob.LookupEndpoint, err = a.flag("lookup_blob_endpoint", false, "ARM_USE_DNS_ZONE_ENDPOINT"); err != nil {
		return blob, err
	}
	// The key is listed, as the backend lists it, only with no other way
	// to read the container.
	needARM := blob.Key == "" && blob.SAS == "" && !blob.EntraID || blob.LookupEndpoint
	if needARM {
		blob.ResourceGroup = a.values["resource_group_name"]
		blob.SubscriptionID = a.setting("subscription_id", "ARM_SUBSCRIPTION_ID")
		if blob.ResourceGroup == "" {
			return blob, errors.New("the backend needs resource_group_name to list the account's key or for lookup_blob_endpoint: set it, or an access key (ARM_ACCESS_KEY), a SAS token (ARM_SAS_TOKEN) or use_azuread_auth")
		}
		if blob.SubscriptionID == "" {
			return blob, errors.New("the backend names no subscription_id, which drift doesn't take from the Azure CLI: set it, or ARM_SUBSCRIPTION_ID")
		}
	}
	if needARM || blob.Key == "" && blob.SAS == "" {
		if blob.Credential, err = azureCredential(a, blob.Options, blob.SubscriptionID); err != nil {
			return blob, err
		}
	}
	return blob, nil
}

// azureCredential is the identity the backend signs in as: the first of its
// methods, in its order, that the settings are enough for.
func azureCredential(a azureBackend, options azcore.ClientOptions, subscription string) (azcore.TokenCredential, error) {
	var oidc, msi, cli, aks bool
	var err error
	for _, f := range []struct {
		on             *bool
		name, variable string
		fallback       bool
	}{
		{on: &oidc, name: "use_oidc", variable: "ARM_USE_OIDC"},
		{on: &msi, name: "use_msi", variable: "ARM_USE_MSI"},
		{on: &cli, name: "use_cli", variable: "ARM_USE_CLI", fallback: true},
		{on: &aks, name: "use_aks_workload_identity", variable: "ARM_USE_AKS_WORKLOAD_IDENTITY"},
	} {
		if *f.on, err = a.flag(f.name, f.fallback, f.variable); err != nil {
			return nil, err
		}
	}
	tenant := a.setting("tenant_id", "ARM_TENANT_ID")
	client, err := valueOrFile("client_id", a.setting("client_id", "ARM_CLIENT_ID"), a.setting("client_id_file_path", "ARM_CLIENT_ID_FILE_PATH"))
	if err != nil {
		return nil, err
	}
	secret, err := valueOrFile("client_secret", a.setting("client_secret", "ARM_CLIENT_SECRET"), a.setting("client_secret_file_path", "ARM_CLIENT_SECRET_FILE_PATH"))
	if err != nil {
		return nil, err
	}
	if aks {
		// AKS gives the identity in these.
		oidc = true
		tenant = cmp.Or(tenant, os.Getenv("AZURE_TENANT_ID"))
		client = cmp.Or(client, os.Getenv("AZURE_CLIENT_ID"))
	}
	named := tenant != "" && client != ""

	certificate := a.setting("client_certificate", "ARM_CLIENT_CERTIFICATE")
	certificatePath := a.setting("client_certificate_path", "ARM_CLIENT_CERTIFICATE_PATH")
	if named && (certificate != "" || certificatePath != "") {
		return certificateCredential(a, options, tenant, client, certificate, certificatePath)
	}
	if named && secret != "" {
		return azidentity.NewClientSecretCredential(tenant, client, secret, &azidentity.ClientSecretCredentialOptions{ClientOptions: options})
	}
	if named && oidc {
		credential, err := oidcCredential(a, options, tenant, client)
		if credential != nil || err != nil {
			return credential, err
		}
	}
	if msi {
		if a.setting("msi_endpoint", "ARM_MSI_ENDPOINT") != "" {
			return nil, errors.New("drift can't use the backend's msi_endpoint (or ARM_MSI_ENDPOINT): set an access key (ARM_ACCESS_KEY) or a SAS token (ARM_SAS_TOKEN) instead")
		}
		managed := &azidentity.ManagedIdentityCredentialOptions{ClientOptions: options}
		if client != "" {
			managed.ID = azidentity.ClientID(client)
		}
		return azidentity.NewManagedIdentityCredential(managed)
	}
	if cli {
		cliOptions := &azidentity.AzureCLICredentialOptions{TenantID: tenant}
		if tenant == "" {
			cliOptions.Subscription = subscription
		}
		return azidentity.NewAzureCLICredential(cliOptions)
	}
	return nil, errors.New("the backend's settings give no way to sign in, and use_cli is false: set an access key (ARM_ACCESS_KEY), a SAS token (ARM_SAS_TOKEN) or the credentials the backend takes")
}

// certificateCredential signs in as a service principal with its PKCS#12
// certificate, given as base64 or as a file.
func certificateCredential(a azureBackend, options azcore.ClientOptions, tenant, client, encoded, path string) (azcore.TokenCredential, error) {
	var content []byte
	var err error
	if path != "" {
		content, err = os.ReadFile(path) //nolint:gosec // G304: the certificate the backend is configured with
	} else {
		content, err = base64.StdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("the backend's client_certificate_path or client_certificate can't be read: %w", err)
	}
	certificates, key, err := azidentity.ParseCertificates(content, []byte(a.setting("client_certificate_password", "ARM_CLIENT_CERTIFICATE_PASSWORD")))
	if err != nil {
		return nil, fmt.Errorf("the backend's client_certificate_path or client_certificate isn't a certificate drift can read with client_certificate_password: %w", err)
	}
	return azidentity.NewClientCertificateCredential(tenant, client, certificates, key, &azidentity.ClientCertificateCredentialOptions{ClientOptions: options})
}

// oidcCredential signs in with OpenID Connect: an Azure DevOps service
// connection, an ID token, or one asked of the CI's token service. It is
// nil, with no error, where the settings give none of them.
func oidcCredential(a azureBackend, options azcore.ClientOptions, tenant, client string) (azcore.TokenCredential, error) {
	requestURL := a.setting("oidc_request_url", "ARM_OIDC_REQUEST_URL", "ACTIONS_ID_TOKEN_REQUEST_URL", "SYSTEM_OIDCREQUESTURI")
	requestToken := a.setting("oidc_request_token", "ARM_OIDC_REQUEST_TOKEN", "ACTIONS_ID_TOKEN_REQUEST_TOKEN", "SYSTEM_ACCESSTOKEN")
	connection := cmp.Or(a.setting("ado_pipeline_service_connection_id"),
		a.setting("ado_service_connection_id", "ARM_ADO_PIPELINE_SERVICE_CONNECTION_ID", "ARM_OIDC_AZURE_SERVICE_CONNECTION_ID", "AZURESUBSCRIPTION_SERVICE_CONNECTION_ID"))
	if connection != "" && requestToken != "" && os.Getenv("SYSTEM_OIDCREQUESTURI") != "" {
		return azidentity.NewAzurePipelinesCredential(tenant, client, connection, requestToken, &azidentity.AzurePipelinesCredentialOptions{ClientOptions: options})
	}
	token, err := valueOrFile("oidc_token", a.setting("oidc_token", "ARM_OIDC_TOKEN"),
		a.setting("oidc_token_file_path", "ARM_OIDC_TOKEN_FILE_PATH", "AZURE_FEDERATED_TOKEN_FILE"))
	if err != nil {
		return nil, err
	}
	if token == "" && (requestURL == "" || requestToken == "") {
		return nil, nil
	}
	audience := "api://AzureADTokenExchange"
	switch options.Cloud.ActiveDirectoryAuthorityHost {
	case cloud.AzureChina.ActiveDirectoryAuthorityHost:
		audience += "China"
	case cloud.AzureGovernment.ActiveDirectoryAuthorityHost:
		audience += "USGov"
	}
	return azidentity.NewClientAssertionCredential(tenant, client, func(ctx context.Context) (string, error) {
		if token != "" {
			return token, nil
		}
		return oidcToken(ctx, requestURL, requestToken, audience)
	}, &azidentity.ClientAssertionCredentialOptions{ClientOptions: options})
}

// oidcToken asks the CI's token service for an ID token, as the backend
// does with oidc_request_url and oidc_request_token.
func oidcToken(ctx context.Context, requestURL, requestToken, audience string) (string, error) {
	u, err := url.Parse(requestURL)
	if err != nil {
		return "", errors.New("the backend's oidc_request_url isn't a URL")
	}
	query := u.Query()
	if !query.Has("audience") {
		query.Set("audience", audience)
		u.RawQuery = query.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, tfstate.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return "", tfstate.WithoutURL(err)
	}
	req.Header.Set("Authorization", "Bearer "+requestToken)
	req.Header.Set("Accept", "application/json; api-version=2.0")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("asking for an OIDC token: %w", tfstate.WithoutURL(err))
	}
	defer resp.Body.Close()
	var token struct {
		Value string `json:"value"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&token) != nil || token.Value == "" {
		return "", fmt.Errorf("asking for an OIDC token: %s", resp.Status)
	}
	return token.Value, nil
}
