// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// ownResources are types whose names start with another listed type's and
// that are resources of their own all the same: ignoring the other one, or
// giving it to a team, says nothing of them.
var ownResources = []string{
	"aws_cloudformation_stack_set",
	"aws_docdb_cluster_parameter_group",
	"aws_ec2_transit_gateway_route_table",
	"aws_ec2_transit_gateway_vpc_attachment",
	"aws_iot_thing_type",
	"aws_lb_target_group",
	"aws_medialive_input_security_group",
	"aws_rds_cluster_parameter_group",
	"aws_ses_receipt_rule_set",
	"aws_waf_rule_group",
	"aws_wafregional_rule_group",
	"azurerm_public_ip_prefix",
	"azurerm_route_table",
	"azurerm_subnet_service_endpoint_storage_policy",
	"google_compute_instance_group",
	"google_compute_instance_group_manager",
	"google_compute_instance_template",
	"google_compute_network_endpoint_group",
	"google_sql_database_instance",
}

// Whether a type is a part of another is a decision (selection.PartOf, or
// ownResources), which a child type a lister or the catalogue gains needs.
func TestEveryChildTypeIsDecided(t *testing.T) {
	t.Parallel()
	// The types that hold resources of many teams: nothing is a part of one.
	containers := []string{"aws_vpc", "aws_default_vpc", "azurerm_resource_group", "azurerm_subscription", "google_project"}
	for name, cloud := range map[string]string{"aws": "aws", "azure": "azurerm", "google": "google"} {
		provider := providers.New(name)
		if provider == nil {
			t.Skipf("built without %s", name)
		}
		cat, err := catalogue.Builtin(cloud)
		if err != nil {
			t.Fatal(err)
		}
		types, children := map[string]bool{}, map[string]string{}
		for typ := range provider.Profile().ListedTypes {
			types[typ] = true
		}
		for _, typ := range cat.Types() {
			types[typ] = true
			if e, ok := cat.View(typ); ok {
				for _, child := range e.Children {
					types[child], children[child] = true, typ
				}
			}
		}
		for _, typ := range slices.Sorted(maps.Keys(types)) {
			// Google Cloud's IAM grants are all parts, by their names.
			if name == "google" && strings.Contains(typ, "_iam_") {
				continue
			}
			parent, isPart := selection.PartOf(typ)
			if want, ok := children[typ]; ok {
				if parent != want {
					t.Errorf("%s: the catalogue lists it as a child of %s, but selection.PartOf says %q", typ, want, parent)
				}
				continue
			}
			for at := strings.LastIndex(typ, "_"); at > 0; at = strings.LastIndex(typ[:at], "_") {
				if prefix := typ[:at]; types[prefix] && !slices.Contains(containers, prefix) {
					if !isPart && !slices.Contains(ownResources, typ) {
						t.Errorf("%s: its name starts with %s: say in selection's namedAfter that it is a part of it, or in ownResources that it isn't", typ, prefix)
					}
					break
				}
			}
		}
	}
}
