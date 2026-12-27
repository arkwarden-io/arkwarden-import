// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !minimal || azure

package providers

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/spf13/pflag"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/managed"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/azure"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate/stores/azblob"
)

func init() {
	define(definition{
		name: "azure",
		settings: map[string]harvest.BlockSettings{
			"hashicorp/azurerm": {Arguments: []string{"alias", "subscription_id"}, Blocks: map[string]harvest.BlockSettings{"features": {}}},
			"azure/azapi":       {Arguments: []string{"alias", "subscription_id"}},
		},
		newProvider: func() harvest.Provider { return &azure.Provider{} },
		stores:      func(s *managed.Stores) { s.AzureBlob = azblob.New },
		stateLookup: azurermStateLookup,
		short:       "Generate Terraform configuration for the resources of Azure subscriptions",
		long: "List the resources of the services --services names in an Azure subscription,\n" +
			"or in some of its resource groups with --resource-group, and generate their\n" +
			"Terraform configuration with import blocks. The subscription is\n" +
			"ARM_SUBSCRIPTION_ID's, unless --subscriptions or --management-group names\n" +
			"several, each imported into roots of its own. It never changes your cloud\n" +
			"or your state.",
		sampleServices:   "resource_graph,management_lock",
		sampleIDs:        "management_lock=LOCK_ID",
		parallelScopes:   "subscriptions of --subscriptions or --management-group",
		flags:            azureFlags,
		identitySettings: identifying(azureIdentity),
	})
}

// azureScopes are the Azure command's own flags, its harvest scope (see
// importer.Options.ProviderScope): the resource groups to import, what
// widens the import to several subscriptions, and whether what azurerm
// has no type for comes through azapi.
type azureScopes struct {
	resourceGroups  []string
	subscriptions   []string
	managementGroup string
	azapi           bool
}

// azureFlags adds the Azure command's own flags.
func azureFlags(flags *pflag.FlagSet, options *importer.Options) (checker, planner) {
	scopes := &azureScopes{}
	options.ProviderScope = scopes
	flags.StringSliceVarP(&scopes.resourceGroups, "resource-group", "g", nil, "resource groups to import, each into roots of its own, such as web,data (default: the whole subscription)")
	flags.StringSliceVar(&scopes.subscriptions, "subscriptions", nil, "subscription IDs to import, each into roots of its own (default ARM_SUBSCRIPTION_ID)")
	flags.StringVar(&scopes.managementGroup, "management-group", "", "import every enabled subscription under this management group ID, in its child groups too (needs Reader on the group)")
	flags.BoolVar(&scopes.azapi, "azapi", false, "import what Resource Graph lists that azurerm has no resource type for as azapi_resource, through the Azure/azapi provider, instead of leaving it out")
	return scopes.check, scopes.plan
}

// azureGroup is the scope of one call that imports a resource group: the
// group (see harvest.GroupScope).
type azureGroup string

// ScopeGroup names the resource group the call imports.
func (g azureGroup) ScopeGroup() string {
	return string(g)
}

// ScopesFromCloud names --management-group, whose subscriptions only the
// cloud knows (see harvest.CloudPlannedScope).
func (s *azureScopes) ScopesFromCloud() string {
	if s.managementGroup != "" {
		return "--management-group"
	}
	return ""
}

// groups returns the resource groups of --resource-group, each once: Azure
// names them whatever the case, so the first spelling stands for a group
// named again in another.
func (s *azureScopes) groups() []string {
	var groups []string
	for _, g := range s.resourceGroups {
		if !slices.ContainsFunc(groups, func(have string) bool { return strings.EqualFold(have, g) }) {
			groups = append(groups, g)
		}
	}
	return groups
}

// check rejects an empty --resource-group, and several subscriptions of
// --subscriptions or several resource groups into a layout that doesn't
// keep their roots apart, without {account} or {region}; those of
// --management-group are known only once listed (see plan).
func (s *azureScopes) check(options importer.Options) error {
	if slices.Contains(s.resourceGroups, "") {
		return errors.New("--resource-group has an empty name")
	}
	if len(s.groups()) > 1 {
		if err := checkRegionsApart(options.Layout, "resource group"); err != nil {
			return err
		}
	}
	if len(s.subscriptions) > 1 {
		return checkScopesApart(options.Layout, "subscription")
	}
	return nil
}

// plan imports ARM_SUBSCRIPTION_ID's subscription or, with --subscriptions
// or --management-group, each of theirs.
func (s *azureScopes) plan(ctx context.Context, options importer.Options) (plan, error) {
	if err := s.check(options); err != nil {
		return plan{}, err
	}
	subscriptions := s.subscriptions
	if s.managementGroup != "" {
		found, err := importer.WithinListTimeout(ctx, options.ListTimeout, func(ctx context.Context) ([]string, error) {
			return azure.Subscriptions(ctx, s.managementGroup)
		})
		if err != nil {
			return plan{}, err
		}
		if len(found) == 0 {
			return plan{}, errors.New("no enabled subscriptions under --management-group " + s.managementGroup)
		}
		logging.Infof("azurerm: %d subscriptions under management group %s", len(found), s.managementGroup)
		subscriptions = appendMissing(subscriptions, found)
	}

	if len(subscriptions) == 0 {
		// The provider takes the subscription from ARM_SUBSCRIPTION_ID.
		return plan{calls: func(scopeOptions importer.Options, _ string) []call {
			return s.calls(scopeOptions, "")
		}}, nil
	}
	if len(subscriptions) > 1 {
		if err := checkScopesApart(options.Layout, "subscription"); err != nil {
			return plan{}, err
		}
	}
	return plan{kind: "subscription", scopes: subscriptions, calls: s.calls}, nil
}

// calls returns the Import calls that cover one subscription ("" for
// ARM_SUBSCRIPTION_ID's): one for the whole subscription, or, with
// --resource-group, one for each of the groups, in order, each into roots
// of its own (see azure.Provider.Scope).
func (s *azureScopes) calls(options importer.Options, subscription string) []call {
	groups := s.groups()
	if len(groups) == 0 {
		return []call{{options: options, settings: s.settings(subscription, "")}}
	}
	calls := make([]call, len(groups))
	for i, group := range groups {
		groupOptions := options
		groupOptions.ProviderScope = azureGroup(group)
		calls[i] = call{options: groupOptions, settings: s.settings(subscription, group)}
		if len(groups) > 1 {
			calls[i].where = "resource group " + group
		}
	}
	return calls
}

// settings are what the provider's Init reads for one call: the resource
// group ("" for the whole subscription), the subscription ("" for
// ARM_SUBSCRIPTION_ID's) and --azapi.
func (s *azureScopes) settings(subscription, group string) azure.Settings {
	return azure.Settings{ResourceGroup: group, Subscription: subscription, AzAPI: s.azapi}
}

// azureIdentity returns settings, the Init settings of an Azure call, with
// the tenant and client the environment that names the subscription says
// to read it with (see azure.IdentityKeys).
func azureIdentity(settings azure.Settings, _ string, id config.Identity) azure.Settings {
	settings.TenantID, settings.ClientID = id["tenant_id"], id["client_id"]
	return settings
}
