// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// idMismatch is a resource whose import ID isn't the ID its lister found.
type idMismatch struct {
	provider, typ string
	// id is the ID the lister records, attributes what it records beside it.
	id         string
	attributes map[string]string
	// want is the import ID the catalogue's templates give.
	want string
}

// idMismatches has a resource of every type whose first import ID template
// isn't {id} (see TestIDMismatchesAreEveryTypeTheCatalogueRewrites). Each
// is a type whose saved inventory record, the report and the findings would
// otherwise know the resource by two IDs.
var idMismatches = []idMismatch{
	{"aws", "aws_backup_selection", "sel-1", map[string]string{"plan_id": "plan-1", "plan_name": "daily"}, "plan-1|sel-1"},
	{"aws", "aws_bedrock_guardrail", "arn:aws:bedrock:eu-west-2:123456789012:guardrail/gr1", map[string]string{"version": "DRAFT"}, "gr1,DRAFT"},
	{"aws", "aws_cognito_user_pool_client", "client1", map[string]string{"user_pool_id": "eu-west-2_AbC"}, "eu-west-2_AbC/client1"},
	{"aws", "aws_ecs_cluster", "arn:aws:ecs:eu-west-2:123456789012:cluster/prod", nil, "prod"},
	{"aws", "aws_ecs_service", "arn:aws:ecs:eu-west-2:123456789012:service/prod/web", map[string]string{"cluster": "prod", "name": "web"}, "prod/web"},
	{"aws", "aws_lambda_function", "arn:aws:lambda:eu-west-2:123456789012:function:fn", map[string]string{"function_name": "fn"}, "fn"},
	{"aws", "aws_lambda_permission", "fn:AllowS3", map[string]string{"function_name": "fn", "statement_id": "AllowS3"}, "fn/AllowS3"},
	{"aws", "aws_quicksight_analysis", "an-1", map[string]string{"account_id": "123456789012"}, "123456789012,an-1"},
	{"aws", "aws_route53_record", "rec-www", map[string]string{"zone_id": "Z1", "name": "www.example.com", "type": "A"}, "Z1_www.example.com_A"},
	{"aws", "aws_route53_record", "rec-www-blue", map[string]string{"zone_id": "Z1", "name": "www.example.com", "type": "A", "set_identifier": "blue"}, "Z1_www.example.com_A_blue"},
	{"aws", "aws_route_table_association", "rtbassoc-1", map[string]string{"subnet_id": "subnet-1", "route_table_id": "rtb-1"}, "subnet-1/rtb-1"},
	{"aws", "aws_route_table_association", "rtbassoc-2", map[string]string{"gateway_id": "igw-1", "route_table_id": "rtb-1"}, "igw-1/rtb-1"},
	{"aws", "aws_ssoadmin_permission_set", "arn:aws:sso:::permissionSet/ssoins-1/ps-1", map[string]string{"instance_arn": "arn:aws:sso:::instance/ssoins-1"}, "arn:aws:sso:::permissionSet/ssoins-1/ps-1,arn:aws:sso:::instance/ssoins-1"},
	{"aws", "aws_transfer_server", "arn:aws:transfer:eu-west-2:123456789012:server/s-1", nil, "s-1"},
	{"aws", "aws_volume_attachment", "vai-1", map[string]string{"device_name": "/dev/sdf", "volume_id": "vol-1", "instance_id": "i-1"}, "/dev/sdf:vol-1:i-1"},
	{"azapi", "azapi_resource", "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app", map[string]string{"api_version": "2023-01-01"}, "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app?api-version=2023-01-01"},
	{"azurerm", "azurerm_monitor_diagnostic_setting", "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app/providers/microsoft.insights/diagnosticSettings/diag", map[string]string{"target_resource_id": "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app", "name": "diag"}, "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/sites/app|diag"},
	{"google", "google_app_engine_application", "apps/p1", map[string]string{"asset.project": "p1"}, "p1"},
	{"google", "google_cloudbuild_trigger", "//cloudbuild.googleapis.com/projects/p1/locations/global/triggers/t1", map[string]string{"asset.project": "p1", "asset.location": "global", "asset.name": "t1"}, "projects/p1/locations/global/triggers/t1"},
	{"google", "google_cloudfunctions_function", "//cloudfunctions.googleapis.com/projects/p1/locations/europe-west2/functions/f1", map[string]string{"asset.project": "p1", "asset.location": "europe-west2", "asset.name": "f1"}, "p1/europe-west2/f1"},
	{"google", "google_container_cluster", "//container.googleapis.com/projects/p1/locations/europe-west2/clusters/c1", map[string]string{"asset.project": "p1", "asset.location": "europe-west2", "asset.name": "c1"}, "projects/p1/locations/europe-west2/clusters/c1"},
	{"google", "google_container_node_pool", "//container.googleapis.com/projects/p1/locations/europe-west2/clusters/c1/nodePools/np1", map[string]string{"asset.project": "p1", "asset.location": "europe-west2", "asset.parent": "//container.googleapis.com/projects/p1/locations/europe-west2/clusters/c1", "asset.name": "np1"}, "p1/europe-west2/c1/np1"},
	{"google", "google_dns_managed_zone", "//dns.googleapis.com/projects/p1/managedZones/123", map[string]string{"asset.project": "p1", "asset.display_name": "zone1"}, "projects/p1/managedZones/zone1"},
	{"google", "google_logging_metric", "projects/p1/metrics/m1", map[string]string{"asset.project": "p1"}, "p1 m1"},
	{"google", "google_project", "//cloudresourcemanager.googleapis.com/projects/123", map[string]string{"asset.project": "p1"}, "p1"},
	{"google", "google_service_account", "//iam.googleapis.com/projects/p1/serviceAccounts/sa@p1.iam.gserviceaccount.com", map[string]string{"asset.project": "p1", "asset.email": "sa@p1.iam.gserviceaccount.com"}, "projects/p1/serviceAccounts/sa@p1.iam.gserviceaccount.com"},
}

// TestRecordsSayHowTerraformImportsThem checks, for a resource of every type
// whose import ID isn't its lister ID, that the saved inventory's record
// has the import ID the importer's catalogue gives it, next to the ID its
// lister found, which stays as it was.
func TestRecordsSayHowTerraformImportsThem(t *testing.T) {
	t.Parallel()
	for _, tc := range idMismatches {
		t.Run(tc.typ+"/"+tc.id, func(t *testing.T) {
			t.Parallel()
			r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
			listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
			records := listed.records(importIDFunc(catalogue.MustBuiltin(catalogueName(tc.provider))))
			if len(records) != 1 {
				t.Fatalf("%d records, want 1", len(records))
			}
			got := records[0]
			if got.ImportID != tc.want || got.ID != tc.id {
				t.Errorf("record ID %q import ID %q, want %q and %q", got.ID, got.ImportID, tc.id, tc.want)
			}
			if got.ImportID == got.ID {
				t.Errorf("import ID %q is the lister's: the type doesn't belong in the table", got.ID)
			}
			// It is saved, and read back by what exports it.
			content, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var back record
			if err := json.Unmarshal(content, &back); err != nil {
				t.Fatal(err)
			}
			if back.ImportID != tc.want || back.ID != tc.id {
				t.Errorf("saved as %s", content)
			}
			// Importing from the inventory lists it again by the lister's ID:
			// the import ID is found from the catalogue, not read back.
			again := listingOf(records, []string{"svc"}).resources["svc"]
			if len(again) != 1 || again[0].Observed.ID != tc.id {
				t.Errorf("from the inventory: %+v", again)
			}
		})
	}
}

// The types the table says have an import ID of their own are those the
// catalogue gives a template other than {id} to, and no others, so that a
// type added to the catalogue, or a template changed, is a test failing
// until the table says how it joins.
func TestIDMismatchesAreEveryTypeTheCatalogueRewrites(t *testing.T) {
	t.Parallel()
	var derived, tabled []string
	for _, provider := range []string{"aws", "azapi", "azurerm", "google"} {
		cat := catalogue.MustBuiltin(provider)
		for _, typ := range cat.Types() {
			e, _ := cat.Entry(typ)
			if e.NotImportable != "" || len(e.ImportID) == 0 || (len(e.ImportID) == 1 && e.ImportID[0].String() == "{id}") {
				continue
			}
			derived = append(derived, typ)
		}
	}
	for _, tc := range idMismatches {
		if !slices.Contains(tabled, tc.typ) {
			tabled = append(tabled, tc.typ)
		}
	}
	slices.Sort(derived)
	slices.Sort(tabled)
	if !slices.Equal(derived, tabled) {
		t.Errorf("the catalogue rewrites the IDs of\n%s\nthe table has\n%s", strings.Join(derived, "\n"), strings.Join(tabled, "\n"))
	}
}

// What Terraform can't import has no import ID: the export keys it by the
// ID its lister found, which is the only one it has.
func TestRecordsOfWhatTerraformCannotImportHaveNoImportID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ provider, typ string }{
		{"aws", "aws_main_route_table_association"},
		{"google", "google_dataproc_cluster"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			t.Parallel()
			listed := listing{resources: map[string][]harvest.Resource{"svc": {harvest.Record("id-1", "n", tc.typ, tc.provider, map[string]string{})}}}
			records := listed.records(importIDFunc(catalogue.MustBuiltin(tc.provider)))
			if len(records) != 1 || records[0].ID != "id-1" || records[0].ImportID != "" {
				t.Errorf("records %+v", records)
			}
		})
	}
}
