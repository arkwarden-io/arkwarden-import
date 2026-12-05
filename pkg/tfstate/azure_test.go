// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// A Document keeps the references and permission names of Azure role
// assignments, role definitions (a data source's included) and management
// groups, only for those types, and nothing of their values besides.
func TestParseAzureRBAC(t *testing.T) {
	t.Parallel()
	doc, err := Parse(fixture(t, "azure-rbac.tfstate"), "azure-rbac.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	const sub = "/subscriptions/11111111-2222-3333-4444-555555555555"
	byName := map[string]Instance{}
	for _, in := range doc.Instances {
		byName[in.Address] = in
	}
	for addr, want := range map[string]*AzureRBAC{
		"azurerm_role_assignment.reader": {
			PrincipalID: "bbbbbbbb-0000-0000-0000-000000000001", PrincipalType: "ServicePrincipal", Scope: sub,
			RoleDefinitionName: "Reader",
			RoleDefinitionID:   sub + "/providers/Microsoft.Authorization/roleDefinitions/acdd72a7-3385-48ef-bd42-f606fba81ae7",
		},
		"azurerm_role_assignment.abac": {
			PrincipalID: "bbbbbbbb-0000-0000-0000-000000000002", Scope: sub + "/resourceGroups/rg-app",
			RoleDefinitionID: sub + "/providers/Microsoft.Authorization/roleDefinitions/cccccccc-0000-0000-0000-000000000001",
			Conditional:      true,
		},
		"azurerm_role_definition.custom": {
			Scope: sub, RoleName: "blob-reader-minus-delete", RoleID: "cccccccc-0000-0000-0000-000000000001",
			RoleResourceID: sub + "/providers/Microsoft.Authorization/roleDefinitions/cccccccc-0000-0000-0000-000000000001",
			Permissions: []AzurePermissions{{
				Actions:        []string{"Microsoft.Storage/storageAccounts/read", "Microsoft.Storage/storageAccounts/listKeys/action"},
				NotActions:     []string{"Microsoft.Storage/storageAccounts/listKeys/action"},
				DataActions:    []string{"Microsoft.Storage/storageAccounts/blobServices/containers/blobs/*"},
				NotDataActions: []string{"Microsoft.Storage/storageAccounts/blobServices/containers/blobs/delete"},
			}},
			AssignableScopes: []string{sub},
		},
		"data.azurerm_role_definition.builtin": {
			RoleName: "Reader", RoleID: "acdd72a7-3385-48ef-bd42-f606fba81ae7", RoleType: "BuiltInRole",
			RoleResourceID:   sub + "/providers/Microsoft.Authorization/roleDefinitions/acdd72a7-3385-48ef-bd42-f606fba81ae7",
			Permissions:      []AzurePermissions{{Actions: []string{"*/read"}}},
			AssignableScopes: []string{"/"},
		},
		"azurerm_management_group.platform": {
			ParentManagementGroupID: "/providers/Microsoft.Management/managementGroups/mg-root",
			SubscriptionIDs:         []string{"11111111-2222-3333-4444-555555555555"},
		},
		"azurerm_management_group_subscription_association.app": {
			ManagementGroupID: "/providers/Microsoft.Management/managementGroups/mg-platform",
			SubscriptionID:    "/subscriptions/66666666-2222-3333-4444-555555555555",
		},
		"azurerm_storage_account.sa": nil,
	} {
		in, ok := byName[addr]
		if !ok {
			t.Errorf("%s is not in the document", addr)
			continue
		}
		if !reflect.DeepEqual(in.Azure, want) {
			t.Errorf("%s: azure = %+v\nwant %+v", addr, in.Azure, want)
		}
	}
	out, _ := json.Marshal(doc)
	for _, secret := range []string{"PLANTED", "condition_version", "ActionMatches", "primary_access_key"} {
		if strings.Contains(string(out), secret) {
			t.Errorf("the document holds %q: %s", secret, out)
		}
	}
}

// A permissions attribute of the wrong shape is read as none, one over the
// caps is unreadable and keeps nothing, and neither fails the state.
func TestParseAzurePermissionsCaps(t *testing.T) {
	t.Parallel()
	names := make([]string, maxAzurePermissionNames+1)
	for i := range names {
		names[i] = "Microsoft.X/y/read"
	}
	big, _ := json.Marshal(names)
	for _, tc := range []struct {
		name, perms string
		unreadable  bool
		blocks      int
	}{
		{"not a list", `"x"`, false, 0},
		{"null", `null`, false, 0},
		{"wrong member types", `[{"actions": [1, "a/read", null], "not_actions": "no"}]`, false, 1},
		{"too many names", `[{"actions": ` + string(big) + `}]`, true, 0},
		{"too many blocks", `[` + strings.Repeat(`{},`, maxAzurePermissionBlocks) + `{}]`, true, 0},
	} {
		state := `{"version":4,"resources":[{"mode":"managed","type":"azurerm_role_definition","name":"r","instances":[{"attributes":{"id":"r","permissions":` + tc.perms + `}}]}]}`
		doc, err := Parse([]byte(state), "s")
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		az := doc.Instances[0].Azure
		if az == nil || az.PermissionsUnreadable != tc.unreadable || len(az.Permissions) != tc.blocks {
			t.Errorf("%s: %+v", tc.name, az)
		}
	}
	doc, _ := Parse([]byte(`{"version":4,"resources":[{"mode":"managed","type":"azurerm_role_definition","name":"r","instances":[{"attributes":{"id":"r","permissions":[{"actions":[1,"a/read",null],"not_actions":"no"}]}}]}]}`), "s")
	if got := doc.Instances[0].Azure.Permissions[0].Actions; !reflect.DeepEqual(got, []string{"a/read"}) {
		t.Errorf("actions = %v", got)
	}
}
