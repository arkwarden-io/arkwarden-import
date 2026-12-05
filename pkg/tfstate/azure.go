// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"encoding/json"
	"strings"
)

// AzureRBAC is what a state holds of Azure access control, kept for the
// types below and nil for every other resource: who an assignment gives a
// role to, what the role allows, and where the scope sits in the management
// group tree. It holds the references and permission names those attributes
// carry and nothing else: an assignment's condition is reduced to whether
// there is one (see Conditional) and its description is not read. Which of
// the fields a type fills is said at each.
//
// A Document that is marshaled passes these on: the principal's object ID,
// the scopes and the permission names are identifiers, so treat them like the
// IDs and ARNs the Document already holds.
//
//   - azurerm_role_assignment: PrincipalID, PrincipalType, Scope,
//     RoleDefinitionID, RoleDefinitionName, Conditional. A built-in role is
//     usually named by RoleDefinitionName, a custom one by RoleDefinitionID;
//     the permissions of a built-in role are not in the assignment.
//   - azurerm_role_definition, a resource or a data source (which is how a
//     configuration often reads a built-in role): RoleID, RoleResourceID,
//     RoleName, RoleType (the data source has it), Permissions,
//     AssignableScopes, PermissionsUnreadable.
//   - azurerm_management_group: ParentManagementGroupID and SubscriptionIDs,
//     the subscriptions it holds directly (a deprecated argument, which a
//     state may still have).
//   - azurerm_management_group_subscription_association: ManagementGroupID
//     and SubscriptionID.
//   - azurerm_subscription is not read: its ID is the subscription's.
type AzureRBAC struct {
	// PrincipalID is the object ID of the user, group or service principal
	// a role assignment is made to; PrincipalType is User, Group or
	// ServicePrincipal where the state has it.
	PrincipalID   string `json:",omitempty"`
	PrincipalType string `json:",omitempty"`
	// Scope is where an assignment is made, or a custom role is defined.
	Scope string `json:",omitempty"`
	// RoleDefinitionID is the ID of the role an assignment names, such as
	// /subscriptions/<id>/providers/Microsoft.Authorization/roleDefinitions/<guid>,
	// and RoleDefinitionName its name where it names a built-in role.
	RoleDefinitionID   string `json:",omitempty"`
	RoleDefinitionName string `json:",omitempty"`
	// Conditional is true when an assignment has a condition (an ABAC
	// condition). The condition is not evaluated and not kept.
	Conditional bool `json:",omitempty"`

	// RoleID is the GUID of a role definition (its role_definition_id) and
	// RoleResourceID its full ID (role_definition_resource_id, or the data
	// source's id); RoleName is its name, and RoleType BuiltInRole or
	// CustomRole where the state says.
	RoleID         string `json:",omitempty"`
	RoleResourceID string `json:",omitempty"`
	RoleName       string `json:",omitempty"`
	RoleType       string `json:",omitempty"`
	// Permissions are the role definition's permissions blocks, in the
	// order the state has them; AssignableScopes where it can be assigned.
	Permissions      []AzurePermissions `json:",omitempty"`
	AssignableScopes []string           `json:",omitempty"`
	// PermissionsUnreadable is true where the state has permissions this
	// reader did not keep because they are over a size cap: nothing of
	// them is kept, and the role's permissions are unknown.
	PermissionsUnreadable bool `json:",omitempty"`

	// ParentManagementGroupID and SubscriptionIDs are a management group's.
	ParentManagementGroupID string   `json:",omitempty"`
	SubscriptionIDs         []string `json:",omitempty"`
	// ManagementGroupID and SubscriptionID are an association's: the
	// subscription's ID may be a bare GUID or /subscriptions/<guid>, as the
	// state writes it.
	ManagementGroupID string `json:",omitempty"`
	SubscriptionID    string `json:",omitempty"`
}

// AzurePermissions is one permissions block of a role definition: what its
// role allows (Actions of the control plane, DataActions of the data plane)
// less what it takes back (NotActions, NotDataActions). The names are as
// the state writes them, wildcards included.
type AzurePermissions struct {
	Actions        []string `json:",omitempty"`
	NotActions     []string `json:",omitempty"`
	DataActions    []string `json:",omitempty"`
	NotDataActions []string `json:",omitempty"`
}

// Caps on what is kept of one role definition's permissions. Azure allows a
// custom role 5,000 permissions in all (actions and data actions together,
// not counting the excluded ones); a state past these caps is not one a
// person wrote, and nothing of its permissions is kept.
const (
	maxAzurePermissionBlocks = 100
	maxAzurePermissionNames  = 20000
)

// azureAttributes is what ParseFrom reads of the attributes of the Azure
// types AzureRBAC covers; the decoder leaves the other attributes alone. A
// value of the wrong type is read as absent, as the other attributes are.
type azureAttributes struct {
	Scope                    lenientString   `json:"scope"`
	PrincipalID              lenientString   `json:"principal_id"`
	PrincipalType            lenientString   `json:"principal_type"`
	RoleDefinitionID         lenientString   `json:"role_definition_id"`
	RoleDefinitionName       lenientString   `json:"role_definition_name"`
	RoleDefinitionResourceID lenientString   `json:"role_definition_resource_id"`
	Name                     lenientString   `json:"name"`
	Type                     lenientString   `json:"type"`
	Condition                lenientString   `json:"condition"`
	Permissions              json.RawMessage `json:"permissions"`
	AssignableScopes         lenientStrings  `json:"assignable_scopes"`
	ParentManagementGroupID  lenientString   `json:"parent_management_group_id"`
	SubscriptionIDs          lenientStrings  `json:"subscription_ids"`
	ManagementGroupID        lenientString   `json:"management_group_id"`
	SubscriptionID           lenientString   `json:"subscription_id"`
}

// azureRBAC reads the attributes of an instance of one of the types
// AzureRBAC covers, or returns nil for any other type.
func azureRBAC(typ, id string, a azureAttributes) *AzureRBAC {
	switch typ {
	case "azurerm_role_assignment":
		return &AzureRBAC{
			PrincipalID: string(a.PrincipalID), PrincipalType: string(a.PrincipalType),
			Scope:              string(a.Scope),
			RoleDefinitionID:   string(a.RoleDefinitionID),
			RoleDefinitionName: string(a.RoleDefinitionName),
			Conditional:        a.Condition != "",
		}
	case "azurerm_role_definition":
		r := &AzureRBAC{
			Scope:            string(a.Scope),
			RoleID:           string(a.RoleDefinitionID),
			RoleResourceID:   string(a.RoleDefinitionResourceID),
			RoleName:         string(a.Name),
			RoleType:         string(a.Type),
			AssignableScopes: a.AssignableScopes,
		}
		if r.RoleResourceID == "" {
			// The data source's id is the full ID; the resource's is
			// {id}|{scope}, of which the part before the bar is the ID.
			r.RoleResourceID, _, _ = strings.Cut(id, "|")
		}
		r.Permissions, r.PermissionsUnreadable = azurePermissions(a.Permissions)
		return r
	case "azurerm_management_group":
		return &AzureRBAC{
			ParentManagementGroupID: string(a.ParentManagementGroupID),
			SubscriptionIDs:         a.SubscriptionIDs,
		}
	case "azurerm_management_group_subscription_association":
		return &AzureRBAC{
			ManagementGroupID: string(a.ManagementGroupID),
			SubscriptionID:    string(a.SubscriptionID),
		}
	}
	return nil
}

// azurePermissions reads the permissions attribute of a role definition, a
// list of blocks. A value that is not a list of objects is read as none; one
// over the caps is unreadable.
func azurePermissions(raw json.RawMessage) (blocks []AzurePermissions, unreadable bool) {
	if absent(raw) {
		return nil, false
	}
	var items []struct {
		Actions        lenientStrings `json:"actions"`
		NotActions     lenientStrings `json:"not_actions"`
		DataActions    lenientStrings `json:"data_actions"`
		NotDataActions lenientStrings `json:"not_data_actions"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	if len(items) > maxAzurePermissionBlocks {
		return nil, true
	}
	names := 0
	for _, it := range items {
		names += len(it.Actions) + len(it.NotActions) + len(it.DataActions) + len(it.NotDataActions)
		if names > maxAzurePermissionNames {
			return nil, true
		}
		blocks = append(blocks, AzurePermissions{
			Actions: it.Actions, NotActions: it.NotActions,
			DataActions: it.DataActions, NotDataActions: it.NotDataActions,
		})
	}
	return blocks, false
}
