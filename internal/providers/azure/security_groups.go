// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"context"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v11"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// NetworkSecurityGroupLister lists network security groups as
// azurerm_network_security_group, in --resource-group when it is set, else
// in the whole subscription, and the rules of each group as
// azurerm_network_security_rule. The default rules Azure adds to every
// group are not listed: they can't be managed.
type NetworkSecurityGroupLister struct {
	Service
}

// List lists the security groups and their rules. The rules come from
// the group list, which carries them; only a group that came back without
// them, as some emulators answer, has its rules listed on their own. A
// list of the groups that fails fails the service, or in part (see
// harvest.Partial) when a later page failed, keeping the groups before it.
// A group whose rules can't be listed fails it in part, keeping every
// other group's rules; one deleted since it was listed is logged and
// left out.
func (az *NetworkSecurityGroupLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return az.Run(ctx, s, az.list)
}

func (az *NetworkSecurityGroupLister) list() error {
	subscriptionID, resourceGroup, credential, options := az.clientSettings()
	groupsClient, err := armnetwork.NewSecurityGroupsClient(subscriptionID, credential, options)
	if err != nil {
		return err
	}
	rulesClient, err := armnetwork.NewSecurityRulesClient(subscriptionID, credential, options)
	if err != nil {
		return err
	}
	ctx := az.Context()
	var groups []*armnetwork.SecurityGroup
	if resourceGroup != "" {
		groups, err = listAll(ctx, groupsClient.NewListPager(resourceGroup, nil),
			func(p armnetwork.SecurityGroupsClientListResponse) []*armnetwork.SecurityGroup { return p.Value })
	} else {
		groups, err = listAll(ctx, groupsClient.NewListAllPager(nil),
			func(p armnetwork.SecurityGroupsClientListAllResponse) []*armnetwork.SecurityGroup { return p.Value })
	}
	var parts harvest.Parts
	if failure := az.listFailure("azurerm: network_security_group", len(groups), err); failure != nil {
		if !harvest.IsPartial(failure) {
			return failure
		}
		parts.Add(nil, "", failure)
	}
	for _, group := range groups {
		if group.ID == nil || group.Name == nil {
			continue
		}
		az.recordTagged(*group.ID, *group.Name, "azurerm_network_security_group", group.Tags)
		// A group without its rules takes a call, for rules the import
		// may not keep.
		if !az.Wants("azurerm_network_security_rule") {
			continue
		}
		rules, err := az.rulesOf(rulesClient, group)
		for _, rule := range rules {
			if rule == nil || rule.ID == nil || rule.Name == nil {
				continue
			}
			// The same rule name often appears in many groups, so the
			// group's name leads the label.
			az.recordBare(*rule.ID, *group.Name+"_"+*rule.Name, "azurerm_network_security_rule")
		}
		if err != nil {
			// A group whose rules can't be listed leaves its own out, not
			// the other groups'.
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if azureCodes.Classify(err) == harvest.OutcomeGone {
				logging.Warnf("azurerm: network_security_group: %s is gone: %v", *group.ID, err)
				continue
			}
			parts.Add(nil, "azurerm: network_security_group: listing the rules of "+*group.ID, err)
		}
	}
	return parts.Err()
}

// rulesOf returns the rules group carries in its properties, which a
// Resource Manager list returns in full. Only when group came back without
// them are they listed with rulesClient, under the group's own resource
// group, which is not --resource-group when the whole subscription is
// listed. In a custom cloud an empty list is asked again too, as some
// emulators answer one; Azure's own clouds list every rule with its group,
// so there a group without rules costs no request.
func (az *NetworkSecurityGroupLister) rulesOf(rulesClient *armnetwork.SecurityRulesClient, group *armnetwork.SecurityGroup) ([]*armnetwork.SecurityRule, error) {
	if group.Properties != nil && listedInFull(group.Properties.SecurityRules, az.customCloud()) {
		return group.Properties.SecurityRules, nil
	}
	groupResourceGroup, err := resourceGroupOf(*group.ID)
	if err != nil {
		return nil, err
	}
	return listAll(az.Context(), rulesClient.NewListPager(groupResourceGroup, *group.Name, nil),
		func(p armnetwork.SecurityRulesClientListResponse) []*armnetwork.SecurityRule { return p.Value })
}
