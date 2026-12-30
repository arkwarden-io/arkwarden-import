# Azure

`arkwarden-import azure` and `arkwarden-import discover azure` list the resources of one or more Azure subscriptions, or of one resource group, and generate configuration for the `hashicorp/azurerm` provider. The [services reference](reference/services.md#azure) lists the services `--services` takes and the Terraform types each one lists.

```sh
az login
export ARM_SUBSCRIPTION_ID=<subscription ID>
arkwarden-import discover azure --services='*'
```

## Signing in

ArkWarden Import reads the `ARM_*` environment variables the azurerm provider documents, the way the provider reads them, and picks the first way of signing in they set up, in the provider's order, so that it lists as the identity the generated roots will plan as:

| Way | Variables |
|---|---|
| Client certificate | `ARM_CLIENT_CERTIFICATE` (a base64-encoded PFX) or `ARM_CLIENT_CERTIFICATE_PATH` (a PFX or PEM file), with `ARM_CLIENT_CERTIFICATE_PASSWORD` if it has one, and `ARM_TENANT_ID`, `ARM_CLIENT_ID` |
| Client secret | `ARM_CLIENT_SECRET` or `ARM_CLIENT_SECRET_FILE_PATH`, `ARM_TENANT_ID`, `ARM_CLIENT_ID` |
| OpenID Connect (workload identity federation) with a token | `ARM_USE_OIDC=true`, `ARM_TENANT_ID`, `ARM_CLIENT_ID`, and the ID token in `ARM_OIDC_TOKEN` or the file `ARM_OIDC_TOKEN_FILE_PATH` names, read again for each sign-in |
| AKS workload identity | `ARM_USE_AKS_WORKLOAD_IDENTITY=true`: OIDC with the token file, client ID and tenant ID AKS sets (`AZURE_FEDERATED_TOKEN_FILE`, `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`); an `ARM_CLIENT_ID` or `ARM_TENANT_ID` that differs stops the run |
| OpenID Connect in Azure Pipelines | `ARM_USE_OIDC=true`, `ARM_TENANT_ID`, `ARM_CLIENT_ID`, `ARM_ADO_PIPELINE_SERVICE_CONNECTION_ID` (or `ARM_OIDC_AZURE_SERVICE_CONNECTION_ID`), and the token request: `ARM_OIDC_REQUEST_URL` and `ARM_OIDC_REQUEST_TOKEN`, or the pipeline's `SYSTEM_OIDCREQUESTURI` and `SYSTEM_ACCESSTOKEN` |
| OpenID Connect with a token request | `ARM_USE_OIDC=true`, `ARM_TENANT_ID`, `ARM_CLIENT_ID`, and the token request: `ARM_OIDC_REQUEST_URL` and `ARM_OIDC_REQUEST_TOKEN`, or in GitHub Actions the `ACTIONS_ID_TOKEN_REQUEST_*` variables its `id-token: write` permission sets |
| Managed identity | `ARM_USE_MSI=true`, with `ARM_CLIENT_ID` for a user-assigned identity, and `ARM_MSI_ENDPOINT` (with `ARM_MSI_API_VERSION`, if it needs another) for an endpoint other than the usual one |
| Azure CLI | none: the account `az login` signed in, in the tenant `ARM_TENANT_ID` names, if set, unless `ARM_USE_CLI=false` |

`ARM_CLIENT_ID` can come from the file `ARM_CLIENT_ID_FILE_PATH` names; set both, they must agree, as must a token and a token file. ArkWarden Import stops with a clear error rather than signing in some other way when `ARM_USE_OIDC` or `ARM_USE_AKS_WORKLOAD_IDENTITY` is set but there is no ID token or token request (and no `ARM_USE_MSI`), or when a client certificate, a secret or OIDC lacks `ARM_TENANT_ID` or `ARM_CLIENT_ID`: there the provider moves on to the next way, often the Azure CLI, and would plan as another identity. It also stops when `ARM_USE_CLI=false` leaves no way to sign in at all.

`ARM_USE_OIDC`, `ARM_USE_AKS_WORKLOAD_IDENTITY`, `ARM_USE_MSI` and `ARM_USE_CLI` are booleans, read as the azurerm provider reads them: `true`, `True`, `TRUE`, `t`, `T` or `1` turns the method on; `false`, `False`, `FALSE`, `f`, `F` or `0` turns it off, as does empty or unset, except for `ARM_USE_CLI`, which is on unless set to false; any other value, such as `yes`, stops the run with an error.

`ARM_AUXILIARY_TENANT_IDS` names up to three more tenants the credential may get tokens for, separated by `;`. `ARM_ENVIRONMENT` picks the cloud: `public` (the default), `usgovernment` or `china`, or `stack` for a cloud such as Azure Stack Hub whose endpoints `ARM_METADATA_HOSTNAME` serves.

Terraform's azurerm provider reads the same variables, so the generated roots plan with the same sign-in. They pin azurerm 5.15 (`~> 5.15.0`) while the cap described in [Provider errors](provider-errors.md) holds back 5.16 and later, and otherwise its newest release line.

Their provider block sets `subscription_id` and an empty `features` block, nothing else: azurerm 5 registers no resource providers on the subscription (`resource_provider_registrations` defaults to `"none"`), which the Reader role couldn't, so register any a later apply needs yourself, and it reads storage accounts through Resource Manager alone, without their keys, which Reader can't list: a storage account's queue and static website settings belong in the separate `azurerm_storage_account_*` resources (see [Permissions](permissions.md#azure)).

## Generated configuration

The configuration is written for azurerm 5, with its argument names, such as a Log Analytics workspace's `internet_ingestion_access_type` and `internet_query_access_type`, which replaced `internet_ingestion_enabled` and `internet_query_enabled`.

Arguments at the values Azure and azurerm 5 give a resource that doesn't set them are left out where the plan stays the same, as the catalogue's `defaults` entries list them:

- A subnet's outbound access and network policies.
- A virtual network's private endpoint policies.
- A route table's BGP route propagation.
- A Key Vault's public network access and 90-day soft-delete retention.
- A Log Analytics workspace's PerGB2018 SKU, 30-day retention, unlimited daily quota, local authentication, resource-only permissions and internet access.
- A storage account's kind, access tier, TLS 1.2, HTTPS-only traffic, public network access, shared key and local user access, DNS endpoint type, encryption key types, file share retention and nested items' public access (`false` in azurerm 5).
- A blob container's private access level.

A Key Vault's network rules when it has none, and empty lists that would undo a separate resource, are left out whatever the plan says (`omit`): a Key Vault's `access_policy = []`, which would delete the policies `azurerm_key_vault_access_policy` resources manage, and a virtual network's `dns_servers = []`, which would fight `azurerm_virtual_network_dns_servers`.

## Permissions

The built-in **Reader** role on the subscriptions, or on a management group above them, is enough. The [`permissions/azure`](https://github.com/arkwarden-io/arkwarden-import/tree/main/permissions/azure) configuration assigns it; see [Permissions](permissions.md#azure).

`--check-public-access` needs no more than this. It says which virtual machines are open to everyone (see [Public access](usage.md#public-access)) from what `resource_graph` listed: the machines, their network interfaces and public IP addresses, the subnets, route tables and network security groups around them, and the load balancers' backend pools. When a listed machine has a public address, it makes one more Resource Graph query per subscription, for the virtual networks that Azure Virtual Network Manager's security admin rules apply to; it doesn't read the rules, so a machine with a public address in such a network is unknown. So is a machine behind a load balancer pool or NAT rule that isn't open at its own address (with `--resource-group`, a pool that names the machine's private address is seen only when its load balancer is in that group), one whose subnet sends the internet's traffic anywhere but straight back, and one that `resource_graph` didn't list. Routes learned over BGP aren't read.

## Subscriptions and resource groups

The import covers the subscription `ARM_SUBSCRIPTION_ID` names, unless one of these flags names others:

- `--subscriptions` takes subscription IDs.
- `--management-group` takes a management group ID, and adds every subscription under it, in its child groups too, that isn't disabled or deleted. Resource Graph finds them, with Reader (or `Microsoft.Management/managementGroups/read`) on the group.

Each subscription goes into roots of its own, so with several, a custom `--layout` must contain `{account}`. `--parallel` imports that many subscriptions at once, each with its own Terraform (see [Running in parallel](usage.md#running-in-parallel)), and a subscription that fails is reported while the run goes on to the next.

`--resource-group` (`-g`) narrows the import to some of the subscription's resource groups: name one, repeat the flag or separate several with commas (`-g web,data`), each group once, whatever the case of its name. Resources of a subscription span locations, so roots are split by resource group rather than by region: `<out>/azure/<subscription>/<resource group>/`, or `.../<subscription>/all/` for the whole subscription. Several groups are each listed and generated into a root of their own, so a `--layout` needs `{region}`, which stands for the group, as the default one has.

```sh
arkwarden-import azure --management-group platform --services=resource_graph --all --parallel 2
```

## Resource Graph

The `resource_graph` service lists everything [Azure Resource Graph](https://learn.microsoft.com/azure/governance/resource-graph/overview) knows in the subscription, or in `--resource-group`, in one query, with the resource groups themselves, empty ones too.

`resource_graph` is what `--services='*'` lists, together with `management_lock`, `role_assignment` (see [Role assignments](#role-assignments)), `security_center_contact` and `security_center_subscription_pricing`, which list what Resource Graph's resources table doesn't have: management locks and role assignments are extension resources, set on a subscription, a resource group or a resource, and Microsoft Defender for Cloud's security contacts and plans belong to the subscription. With `--resource-group`, `management_lock` lists the locks on the group and its resources, and the two Defender services list nothing.

`management_lock` asks Resource Graph for the resource groups too, in one more query, when a lock is on a group or on what is in one, so that the default selection leaves out, with the reason, the locks in the groups it leaves out whole, such as an AKS cluster's `MC_*` node resource group. `security_center_subscription_pricing` records each plan's tier, subplan and whether it is deprecated, and the default selection leaves out, with the reason, the plans left on the Free tier, which every subscription has: select one to import it. Resource Graph needs the Reader role.

### What it reads besides Resource Graph

- **Child resources Resource Graph doesn't index**, such as subnets and blob containers. It reads them from Resource Manager, one list per resource for each child type the import would keep: one that the catalogue or aztft maps to an azurerm type the selection doesn't leave out whole, or that has such a type under it. The settings every resource of a type has, such as an App Service site's configuration, which azurerm has no type for, aren't listed, so a large subscription takes far fewer requests.
- **The data sources of Log Analytics workspaces**, which Resource Manager lists only by kind. It makes one list per workspace for each kind azurerm has a type for: Windows events and Windows performance counters.
- **A workspace's tables** get their type from the table type they are listed with, without a request. Tables of restored logs and of search job results, which azurerm has no type for, are left out.

### When a list fails

A child list, or a list of a workspace's data sources, that Resource Manager refuses (401, 403), throttles (429) or fails (5xx), or that gets no answer, fails the service, since resources may be missing. What was listed is imported all the same. A list for a child type a resource doesn't have is only logged.

### How each resource gets its type

- From the catalogue's `inventory` entries, or else from [aztft](https://github.com/magodo/aztft). aztft reads what the resource ID alone can't tell, as between a function app and a web app, from what the listing returned, and asks Resource Manager only for what it didn't return, a few resources at a time.
- A resource azurerm has no type for, or that could be several, is logged and left out. So is one aztft maps to a type azurerm 5 doesn't have, such as the backup policies and instances of single-server PostgreSQL, whose import would fail the whole root's plan.
- With `--azapi`, one Resource Graph lists that azurerm has no type for is imported as `azapi_resource` instead (see [below](#resources-azurerm-has-no-type-for)).

### Rate limits

Resource Graph queries ask for 1000 rows a page, where Resource Graph would send 100. Every subscription of a run shares one limit for them, of 3 queries a second or `--rate-limit` if lower, since Azure throttles Resource Graph per user (15 queries every 5 seconds) rather than per subscription.

### What the default selection leaves out

The default selection leaves some resources out, with the reason:

| Left out | Why |
|---|---|
| Resources another resource manages (`managedBy`), such as what is in an AKS cluster's `MC_*` node resource group | The owner manages them. |
| A virtual machine's OS disk | The machine's `os_disk` block manages it. A data disk attached to a machine is imported, with the machine's `azurerm_virtual_machine_data_disk_attachment`. |
| The network interface of a private endpoint or a Private Link service | The endpoint or service creates and deletes it with itself. |
| `NetworkWatcherRG` and its network watchers | Azure creates them. The flow logs and connection monitors in it are imported. |
| The `DefaultResourceGroup-<region>` groups, Cloud Shell's storage groups, and Azure Backup's `AzureBackupRG_<region>_<n>` groups with their restore point collections | Azure creates them. |
| The `AzureBackupProtectionLock` delete lock, on a storage account whose file shares Azure Backup protects; a management lock in a group the selection leaves out | Azure Backup adds the first. The second goes with its group. |
| What AKS adds when Container insights or managed Prometheus is enabled: the `MSCI-*` and `MSProm-*` data collection rules and endpoints, and the `*RecordingRulesRuleGroup*` Prometheus rule groups | AKS creates them. |
| The `SecurityCenterFree(...)` and `ContainerInsights(...)` Log Analytics solutions | Azure creates them. |
| The virtual machine extensions Microsoft Defender for Cloud and Azure Policy install (`MDE.Linux`, `MDE.Windows`, `AzureSecurityLinuxAgent`, `AzureSecurityWindowsAgent`, `AzurePolicyforLinux`, `AzurePolicyforWindows`) | Those services install them. |
| The alert rules and action groups Application Insights adds | Application Insights adds them. |
| The `RootManageSharedAccessKey` rule of every Service Bus and Event Hubs namespace | Reading a rule lists its keys, which Reader can't. |
| The `$Default` consumer group of every event hub; the `_repositories_*` scope maps of every container registry | Azure creates them. |
| The built-in tables and saved searches of every Log Analytics workspace (hundreds) | A built-in table is imported only once its plan or retention differs from the default. A saved search is imported only if a solution (such as LogManagement) didn't add it. |

What is in a resource group left out whole, such as an `MC_*` or a `DefaultResourceGroup-<region>` group, is listed so that it can be selected. It is listed without the child resources and workspace data sources that would take a request each to list. `--resource-group` naming the group lists them too.

The types are those the current `azurerm` provider has, such as `azurerm_linux_virtual_machine` and `azurerm_windows_virtual_machine` rather than `azurerm_virtual_machine`, and `azurerm_mssql_*` rather than `azurerm_sql_*`. Storage blobs and Synapse managed private endpoints, which only their data-plane APIs list, aren't imported.

Routes, subnets and network security rules are imported as resources of their own (`azurerm_route`, `azurerm_subnet`, `azurerm_network_security_rule`), as azurerm recommends, so route tables, virtual networks and network security groups are generated without their inline `route`, `subnet` and `security_rule`: inline, both would manage the same settings and undo each other on every apply.

## Resources azurerm models apart from their owner

Some azurerm types stand for a part of another resource that Resource Manager has no list for. They are read from the properties Resource Graph returned the owner with, so they take no request:

- **Network interface and network security group:** an interface listed with a group is imported with `azurerm_network_interface_security_group_association`, which aztft finds from the interface's properties. The same goes for the associations of subnets, which the `subnet` service lists too.
- **Azure Firewall rule collections:** `azurerm_firewall_application_rule_collection`, `azurerm_firewall_network_rule_collection` and `azurerm_firewall_nat_rule_collection` for each classic collection a firewall holds, imported by the collection's ID. A firewall with a firewall policy holds its rules in the policy's rule collection groups instead.
- **Key Vault access policies:** `azurerm_key_vault_access_policy`, one for each policy of a vault that doesn't authorise through Azure RBAC, imported by the vault's ID, the object ID and the application ID, if any.

    The provider can't manage a vault's policies inline, in `access_policy` blocks, and through these resources at once, so the import picks the resources, as the provider's guidance for a vault whose policies other configurations add to: the vault is generated without its `access_policy`, which is optional and computed, so it keeps its policies.

    Leave the access policies out of the selection and the vault still keeps them in Azure, but the configuration no longer says what they are.
- **Built-in API Management subscription:** the all-access `master` subscription Azure creates with every service is left out by default, with the reason, as it can't be imported.

Not imported, and why:

| Type | Why |
|---|---|
| `azurerm_monitor_data_collection_rule_association` | Resource Graph doesn't list them. They are extension resources of the virtual machine (or other resource) they are on, so finding them takes one request for each resource, or one for each data collection rule, which isn't read from what was listed. aztft maps one by its ID, so an `import` block of your own with it works. |
| `azurerm_eventgrid_event_subscription` | Event subscriptions of topics, domains and other resources are extension resources, which the import doesn't list under their owner (azlist's schema has none below a topic or a domain); only those of a system topic are imported. aztft maps one by its ID, so an `import` block of your own works. |
| `azurerm_managed_redis` | aztft maps no Azure Managed Redis cluster (`Microsoft.Cache/redisEnterprise`) from its ID, so it is left out, with the reason, unless `--azapi` imports it as `azapi_resource`. |

The other types aztfexport's users asked for, `azurerm_redis_cache`, `azurerm_api_management` and `azurerm_mssql_elasticpool`, are listed by Resource Graph or as children of the server, and aztft maps them from their IDs, so there is nothing to add: the unit tests keep that matrix, and the Azure sandbox is where an import of each is proved.

## Casing

Azure returns the letters of a resource ID in the case the API of the moment, or the resource's creator, wrote them (`resourcegroups` for `resourceGroups`, a group's name in capitals), and takes enum values such as a security rule's protocol in any case, while azurerm validates them in one. Two things follow:

- **References:** a literal ID that names a resource of the root in other letters than the root's own still becomes a reference (`network_security_group_id = azurerm_network_security_group.web.id`). The plan checks each such edit, as it does every reference, and takes it back for a resource where the provider shows the difference in case as a change.
- **Enum values:** the catalogue's `canonical_case` lists the spellings of the arguments azurerm validates in one case: a security rule's `protocol` (`Tcp`, `Udp`, `Icmp`, `Esp`, `Ah`, `*`), `access` and `direction`, and a route's `next_hop_type`. A value that differs from one only in case is written as the spelling, so that a rule created with `tcp` still validates. Where Azure keeps the lower-case value, the plan may then show an update to the spelling, in place, which the verification gate reports like any other.

## Role assignments

The `role_assignment` service lists the subscription's Azure RBAC role assignments as `azurerm_role_assignment`, from one paged query of Resource Graph's `authorizationresources` table, rather than a list per scope, and, from the same query, the custom roles that can be assigned only in the subscription as `azurerm_role_definition`. With `--resource-group`, it lists the assignments on the group and on what is in it, and the custom roles that can be assigned only there.

It asks Resource Graph for the resource groups too, in one more query, when an assignment is on a group or on what is in one, so that the default selection leaves out, with the reason, the assignments in the groups it leaves out whole, such as the ones AKS makes in its `MC_*` node resource group. It also leaves out the assignments inherited from a management group, the tenant root or another subscription, which belong with what manages that scope.

Nothing Azure records tells an assignment Azure made from one a user made, so the others, such as the ones AKS makes for its identities on a subnet, are imported.

A built-in role, or a custom role the import doesn't list, such as one shared with other subscriptions, is assigned by name (`role_definition_name = "Reader"`), as it is written by hand; a custom role the import lists, by its resource ID, which refers to its `azurerm_role_definition`. `principal_id` refers to the identity it grants the role to where the root has it: a user-assigned identity's `principal_id`, or a resource's system-assigned identity's `identity[0].principal_id`.

Any other principal is a user, a group or an application in Entra ID, which the `azuread` provider manages and an import doesn't: its object ID stays, with a comment that says so. A value two resources of the root have stays as written too. A scope that is the subscription reads `data.azurerm_subscription.current.id`.

A custom role is listed only while every scope it can be assigned at is in the run, which a change to the role can undo without deleting it: so `--incremental`, `--regenerate` and merged environments never report an `azurerm_role_definition` the listing didn't find as gone from the cloud (see [Choosing what to import](usage.md#choosing-what-to-import)), and the root keeps it. Role assignments are listed in full, so one deleted is reported as gone.

## Resources azurerm has no type for

`--azapi` imports what Resource Graph lists that azurerm has no resource type for, such as a type newer than azurerm, as an `azapi_resource` of the [`Azure/azapi`](https://registry.terraform.io/providers/Azure/azapi/latest) provider, which manages any Resource Manager resource by its type, API version and body, rather than leaving it out. Without it, nothing changes. Pass it to `discover` too, so the selection file lists them, as `azapi_resource` with their Azure IDs: a selection rule can pick them by type, and by ID, such as `id: "*/providers/Microsoft.Easm/*"`.

```sh
arkwarden-import azure --services=resource_graph --azapi
```

In the [configuration file](configuration.md) it is `azapi: true` under `providers: azure:`, and through the [MCP server](mcp.md) the `azapi` parameter of an Azure scope.

- Only what Resource Graph returns comes through azapi: the child resources Resource Manager lists under it that azurerm has no type for, most of them settings every parent has, which Azure creates and deletes with it, stay left out, as do resources aztft could map to several azurerm types, or fails on. The catalogue's rules for every type, such as those for what another resource manages, apply to them as to any other.
- The API version is the newest stable one of the type, from Resource Manager's providers API: one request per resource provider namespace the azapi resources belong to, such as `Microsoft.Easm`, made once for the run (for every subscription of a cloud) and only when there is one, through the subscription's rate limit. The import ID is the resource's Azure ID with `?api-version=<version>`, and the configuration pins the same version in `type`, as `type = "<Azure type>@<version>"`.

    A type with only preview versions, or whose namespace can't be read, is imported by its ID alone, which has azapi choose the newest version its built-in Azure schemas have (trying the two before it if Resource Manager refuses that one), and the log says so.

    Where Terraform rejects the import by that version, or the configuration it generates (as for a version azapi's schemas don't have, such as one newer than the azapi release, which gives a `body` with everything Azure returns, rejected next to `location` and `tags`), the resource is imported again by its ID alone, with azapi's version, in one more plan, and the log says so.

    The API version isn't part of what tells the resource apart: with a newer stable version, the same resource keeps its root and its label, `--incremental` doesn't add it again, and `--regenerate` needs no moved block for it; its import block takes the new version.
- The configuration is what azapi reads back: `name`, `parent_id`, `location`, `tags` and `identity` as arguments, and in `body`, an HCL object, only the properties its schemas say can be set, not those Azure sets itself, such as `provisioningState`. azapi's own settings at their defaults (`ignore_casing`, `ignore_missing_property`, `ignore_null_property`, `schema_validation_enabled`) are left out, from the `azapi` catalogue. `parent_id`, and IDs in `body`, refer to the resources of the root, or of the other roots, they name, as azurerm arguments do.
- Resource Manager leaves secrets, such as passwords and keys, out of what it returns, so `body` has none, and azapi ignores the properties Azure doesn't return, which keeps the plan clean; set them with `sensitive_body` before you change them. A secret it does return goes into a sensitive variable, as for any resource.
- A type whose schemas azapi doesn't have, or that it can't import, fails its import: the resource is left out, in `rejected.hcl`, with the error, and the report lists it, as any resource Terraform can't import or generate valid configuration for (see [Provider errors](provider-errors.md)). One that imports but doesn't plan clean fails the root's plan check, as any resource would (see [Verification gate](output.md#verification-gate)).
- A root with an `azapi_resource` requires `Azure/azapi`, pinned to its newest release line (such as `~> 2.13`), and configures it for the same subscription and cloud as azurerm; a root without one has no azapi provider.

Wherever the output names types, in the selection file, the report and the README's table of what the root imports, these resources are `azapi_resource`, which says they came through azapi, and the log says how many did.

## Services to name

`resource_group`, `virtual_network`, `subnet`, `network_security_group`, `public_ip`, `network_interface` and `managed_identity` list one kind of resource at a time through Resource Manager, without Resource Graph. What they list, `resource_graph` lists too, so `--services='*'` leaves them out, and naming them together with `resource_graph` would import the same resources twice. Use them where Resource Graph isn't available, such as Azure Stack Hub (`ARM_ENVIRONMENT=stack`) or an emulator, or to list only those kinds of resource:

```sh
arkwarden-import discover azure --services=resource_group,virtual_network,subnet,network_security_group
```

`subnet` and `network_security_group` take the subnets and rules from the list of networks and of security groups, which carries them, so they make no request per network or group; only for one whose list leaves them out are they listed on their own. In a custom cloud (`ARM_ENVIRONMENT=stack`), one listed with none is asked again too, as emulators such as floci-az answer an empty list for subnets created on their own; in Azure's own clouds a network or group listed with none costs no request.

`query` lists the types `--query-types` names through Terraform's own list resources, for those no other service lists, such as `azurerm_storage_account_customer_managed_key`, which is a setting of a storage account rather than a resource of its own in Resource Graph; where `resource_graph` runs too and lists a type, it wins (see [Listing through Terraform](usage.md#listing-through-terraform)). With `--resource-group`, each list is narrowed to the group where its list resource takes one, and only the group's resources are kept.

A page of `resource_group`'s list of the subscription that fails after the first fails the service in part: the resource groups listed before it are imported, and the failure is reported, so that the groups it left out aren't taken for deleted.

`managed_identity` lists each identity's federated credentials under the identity's own resource group. A list of them that fails fails the service in part, as `resource_group`'s does: the identity is imported with the credentials listed, and the failure is reported. An identity gone since it was listed (404) has none.

## Diagnostic settings

`diagnostic_setting` imports diagnostic settings, which send a resource's logs and metrics to a Log Analytics workspace, a storage account, an event hub or a partner solution, as `azurerm_monitor_diagnostic_setting`, imported by `<target resource ID>|<name>`. Resource Graph doesn't index them, so each resource takes a request of its own: the service is opt-in, and `--services='*'` leaves it out. Name it with the services whose resources' settings you want:

```sh
arkwarden-import azure --services='*',diagnostic_setting
```

It lists once the other services are done, and asks only about what they listed: each resource of a type that Azure Monitor gives platform metrics or resource log categories, as its [logs](https://learn.microsoft.com/azure/azure-monitor/reference/logs-index) and [metrics](https://learn.microsoft.com/azure/azure-monitor/reference/metrics-index) indexes list them, so subnets, rules, tables and the other types that can't have diagnostic settings cost no request; the blob, file, queue and table services of each storage account, which hold its logs; and, for the whole subscription, the subscription's own settings, in one request more.

A subscription of 2,000 resources of which 300 can have diagnostic settings takes about 300 requests, which the subscription's rate limit paces. Named alone, it lists the subscription's settings only.

A setting's `target_resource_id`, `log_analytics_workspace_id`, `storage_account_id` and `eventhub_authorization_rule_id` refer to the resources the import has, such as `azurerm_key_vault.secrets.id`. A resource that is gone since it was listed (404), or whose type or SKU has no diagnostic settings (400), has none; a request refused (401, 403), throttled (429), timed out or failed by Azure (5xx) fails the service in part, as `resource_graph`'s child lists do: what was listed is imported, and the failure is reported.

The default selection leaves out, with the reason, the settings Azure Policy deploys with its DeployIfNotExists policies, which the policy keeps as it has them, told by the names its built-in policies and those of the Azure landing zones give them: `setByPolicy`, `setByPolicy-LogAnalytics`, `setByPolicy-Storage`, `setByPolicy-EventHub` and `setbypolicy_<destination>`, whatever their case. A setting a policy assignment deploys under a name of its own isn't told apart, and is imported. It also leaves out the settings of what is in a resource group the selection leaves out whole, such as an `MC_*` group. Select one to import it.

## Tags

Tags come with the listing, for the selection file's rules, the picker and the report: `resource_graph` reads them from the rows Resource Graph returns, and the Resource Manager services from their list responses, so reading them takes no request of its own. Terraform's list resources return none, so for what `query` lists they are read from Resource Graph (see [Listing through Terraform](usage.md#listing-through-terraform)). Child resources such as subnets have no tags of their own. azurerm has no provider-wide tags, so tags all resources of a root share become `local.tags`, which each resource sets, merged with its own; `hidden-` tags, which Azure and the portal set, stay on the resources.

## Filtering

`--id` takes the type without `azurerm_` and the full resource ID:

```sh
arkwarden-import azure --services=virtual_network,subnet --all \
  --id=virtual_network=/subscriptions/<subscription>/resourceGroups/network/providers/Microsoft.Network/virtualNetworks/hub
```

No Azure lister takes `--tag` or `--where`; to choose by tag, use the selection file's rules. See [Filtering](usage.md#filtering).

## Modules

No curated module is called on Azure yet. A curated module is called only when it accepts azurerm's newest major release: the Azure Verified Modules for a managed identity (0.5.3), a Redis cache (0.5.0) and a Service Bus namespace (0.5.0) accept azurerm below 5 only, so user-assigned identities and their federated credentials, Redis caches with their firewall rules, and Service Bus namespaces with their authorization rules stay in the root as plain resources, and the report says why.

The Azure Verified Modules for the other resources an import lists, such as Application Gateway, Front Door and Log Analytics, either manage them through `azapi_resource`, which can't pass the zero-change check, or accept azurerm below 5 only too. Clusters of Azure resources stay in the root, or move into generated local modules where two or more in a root have the same shape.

Azure Verified Modules declare the `azapi` provider: a root that calls one configures azapi for the same subscription and cloud as azurerm, as does one that imports an `azapi_resource` (see [`--azapi`](#resources-azurerm-has-no-type-for)), and one that does neither has no azapi, modtm or random provider. See [Modules](modules.md).
