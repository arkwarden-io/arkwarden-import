// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

// resource_graph, from Resource Graph's rows to its resources, imports the
// access policies of a vault that authorises through them: a row as Azure
// sends it, with no enableRbacAuthorization when the vault doesn't use
// Azure RBAC, has one azurerm_key_vault_access_policy for each entry of its
// properties' accessPolicies, imported by the vault's ID and the object ID.
func TestResourceGraphListsAccessPoliciesOfAVaultWithoutRBAC(t *testing.T) {
	t.Parallel()
	const (
		sub    = "00000000-0000-0000-0000-000000000001"
		vault  = "/subscriptions/" + sub + "/resourceGroups/rg1/providers/Microsoft.KeyVault/vaults/kvap"
		object = "30d08536-8e56-4764-a873-442fd9548271"
	)
	row := `{"id":"` + vault + `","name":"kvap","type":"microsoft.keyvault/vaults","tenantId":"t","kind":"","location":"uksouth",` +
		`"resourceGroup":"rg1","subscriptionId":"` + sub + `","managedBy":"","sku":null,"plan":null,` +
		`"properties":{"tenantId":"t","sku":{"family":"A","name":"standard"},` +
		`"accessPolicies":[{"tenantId":"t","objectId":"` + object + `","permissions":{"secrets":["get","list"]}}],` +
		`"enableSoftDelete":true,"softDeleteRetentionInDays":7,"vaultUri":"https://kvap.vault.azure.net/","provisioningState":"Succeeded"},` +
		`"tags":{"team":"sec"},"identity":null,"zones":null,"extendedLocation":null}`
	transport := providertest.New(func(r providertest.Request) providertest.Answer {
		switch {
		case !strings.HasSuffix(r.Path, "/providers/Microsoft.ResourceGraph/resources"):
			return providertest.JSON(`{"value":[]}`)
		case strings.Contains(r.Body, "resourcecontainers"):
			return providertest.JSON(`{"totalRecords":0,"count":0,"data":[]}`)
		}
		return providertest.JSON(`{"totalRecords":1,"count":1,"resultTruncated":"false","data":[` + row + `]}`)
	})
	g := &ResourceGraphLister{}
	g.SetSettings(serviceSettings{
		subscriptionID: sub,
		resourceGroup:  "rg1",
		credential:     fakeCredential{},
		clientOptions:  fakeOptions(transport),
	})

	resources, err := g.List(t.Context(), harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for _, r := range resources {
		got[r.Observed.ID] = r.Address.Type
		if r.Address.Type == keyVaultAccessPolicyType && r.Observed.Attributes["tags.team"] != "sec" {
			t.Errorf("policy attributes %v, want the vault's", r.Observed.Attributes)
		}
	}
	if got[vault] != "azurerm_key_vault" || got[vault+"/objectId/"+object] != keyVaultAccessPolicyType || len(got) != 2 {
		t.Errorf("got %v, want the vault and its policy", got)
	}
}
