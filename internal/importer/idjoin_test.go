// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate"
)

// stateWith writes a Terraform state holding one instance of typ whose ID
// is id, and returns its path.
func stateWith(t *testing.T, typ, id string) string {
	t.Helper()
	content, err := json.Marshal(map[string]any{"version": 4, "resources": []any{map[string]any{
		"mode": "managed", "type": typ, "name": "x",
		"instances": []any{map[string]any{"attributes": map[string]string{"id": id}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A resource whose import ID isn't its lister's ID is left out as managed
// whichever of the two a state names it by: Terraform writes some types'
// state with the ID the cloud gave (an ECS service's ARN) and imports
// others by one it builds (a Route 53 record's, a Lambda permission's).
func TestManagedStateFindsResourcesByEitherID(t *testing.T) {
	t.Parallel()
	for _, tc := range idMismatches {
		for form, state := range map[string]func(r harvest.Resource, importID string) string{
			"the lister ID": func(r harvest.Resource, _ string) string { return r.Observed.ID },
			"the import ID": func(_ harvest.Resource, importID string) string { return importID },
		} {
			t.Run(tc.typ+"/"+tc.id+"/"+form, func(t *testing.T) {
				t.Parallel()
				cat := catalogue.MustBuiltin(catalogueName(tc.provider))
				importID := importIDFunc(cat)
				r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
				id, _ := importID(r)
				listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
				sources := sourcesOf(t, listed, nil)
				options := Options{ManagedState: []string{stateWith(t, tc.typ, state(r, id))}}
				if err := excludeManaged(t.Context(), NewRun(), options, listed.resources, sources, importID, nil); err != nil {
					t.Fatal(err)
				}
				if sources.Reason(r) == "" {
					t.Errorf("%s %s with the state naming it by %s is not left out as managed", tc.typ, tc.id, form)
				}
			})
		}
	}
}

// An incremental import finds what a root holds, by import ID, in what the
// listing returned, whichever ID the lister gave it.
func TestListingFindsResourcesByImportID(t *testing.T) {
	t.Parallel()
	for _, tc := range idMismatches {
		t.Run(tc.typ+"/"+tc.id, func(t *testing.T) {
			t.Parallel()
			cat := catalogue.MustBuiltin(catalogueName(tc.provider))
			importID := importIDFunc(cat)
			r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
			listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
			here, why := listedInScope(&fakeProvider{}, &callContext{cat: cat, services: []string{"svc"}, scope: "aws/123/eu-west-2", importID: importID}, "", listed, nil, nil)
			if here == nil {
				t.Fatal(why)
			}
			here.types[tc.typ] = true
			id, _ := importID(r)
			existing := map[engine.External]string{engine.ResourceKey(tc.typ, id): tc.typ + ".x"}
			if got := here.notInCloud(existing); len(got) != 0 {
				t.Errorf("%s %s, held by its import ID %q, is reported gone: %+v", tc.typ, tc.id, id, got)
			}
		})
	}
}

// stateIDMismatch is a resource whose state id is neither the ID its lister
// records nor the one Terraform imports it by. The state is shaped as the
// provider writes it (the source line is the provider's release the import
// pins: aws 6.73, google 8.12).
type stateIDMismatch struct {
	provider, typ string
	// id and attributes are what the lister records; importID what the
	// catalogue makes the import ID of them.
	id         string
	attributes map[string]string
	importID   string
	// state is the attributes the state has, id among them ("" for a
	// state with none).
	state map[string]string
}

var stateIDMismatches = []stateIDMismatch{
	// lambda/permission.go: d.SetId(statementID).
	{"aws", "aws_lambda_permission", "fn:AllowS3", map[string]string{"function_name": "fn", "statement_id": "AllowS3"}, "fn/AllowS3",
		map[string]string{"id": "AllowS3", "function_name": "fn", "statement_id": "AllowS3", "qualifier": "", "principal": "s3.amazonaws.com"}},
	// bedrock/guardrail.go: a Plugin Framework resource with guardrail_id,
	// version and guardrail_arn, and no id or arn.
	{"aws", "aws_bedrock_guardrail", "arn:aws:bedrock:eu-west-2:123456789012:guardrail/gr1", map[string]string{"version": "DRAFT"}, "gr1,DRAFT",
		map[string]string{"guardrail_id": "gr1", "version": "DRAFT", "guardrail_arn": "arn:aws:bedrock:eu-west-2:123456789012:guardrail/gr1"}},
	// apigateway/*.go: resourceMethodIDAttr and its siblings, the stage's
	// and gateway response's fmt.Sprintf, and the others' d.SetId(output.Id).
	{"aws", "aws_api_gateway_stage", "a1/prod", nil, "a1/prod",
		map[string]string{"id": "ags-a1-prod", "rest_api_id": "a1", "stage_name": "prod", "deployment_id": "d1"}},
	{"aws", "aws_api_gateway_deployment", "a1/d1", nil, "a1/d1", map[string]string{"id": "d1", "rest_api_id": "a1"}},
	{"aws", "aws_api_gateway_resource", "a1/r1", nil, "a1/r1", map[string]string{"id": "r1", "rest_api_id": "a1", "path": "/pets"}},
	{"aws", "aws_api_gateway_method", "a1/r1/GET", nil, "a1/r1/GET",
		map[string]string{"id": "agm-a1-r1-GET", "rest_api_id": "a1", "resource_id": "r1", "http_method": "GET"}},
	{"aws", "aws_api_gateway_integration", "a1/r1/GET", nil, "a1/r1/GET",
		map[string]string{"id": "agi-a1-r1-GET", "rest_api_id": "a1", "resource_id": "r1", "http_method": "GET"}},
	{"aws", "aws_api_gateway_method_response", "a1/r1/GET/200", nil, "a1/r1/GET/200",
		map[string]string{"id": "agmr-a1-r1-GET-200", "rest_api_id": "a1", "resource_id": "r1", "http_method": "GET", "status_code": "200"}},
	{"aws", "aws_api_gateway_integration_response", "a1/r1/GET/200", nil, "a1/r1/GET/200",
		map[string]string{"id": "agir-a1-r1-GET-200", "rest_api_id": "a1", "resource_id": "r1", "http_method": "GET", "status_code": "200"}},
	{"aws", "aws_api_gateway_model", "a1/Pet", nil, "a1/Pet", map[string]string{"id": "m1x2y3", "rest_api_id": "a1", "name": "Pet"}},
	{"aws", "aws_api_gateway_gateway_response", "a1/DEFAULT_4XX", nil, "a1/DEFAULT_4XX",
		map[string]string{"id": "aggr-a1-DEFAULT_4XX", "rest_api_id": "a1", "response_type": "DEFAULT_4XX"}},
	{"aws", "aws_api_gateway_authorizer", "a1/au1", nil, "a1/au1", map[string]string{"id": "au1", "rest_api_id": "a1", "name": "jwt"}},
	// apigatewayv2/*.go: d.SetId of the API's own ID for the part, with
	// the stage's name for a stage (resourceStageImport).
	{"aws", "aws_apigatewayv2_authorizer", "api1/au1", nil, "api1/au1", map[string]string{"id": "au1", "api_id": "api1"}},
	{"aws", "aws_apigatewayv2_integration", "api1/i1", nil, "api1/i1", map[string]string{"id": "i1", "api_id": "api1"}},
	{"aws", "aws_apigatewayv2_model", "api1/m1", nil, "api1/m1", map[string]string{"id": "m1", "api_id": "api1"}},
	{"aws", "aws_apigatewayv2_route", "api1/rt1", nil, "api1/rt1", map[string]string{"id": "rt1", "api_id": "api1"}},
	{"aws", "aws_apigatewayv2_route_response", "api1/rt1/rr1", nil, "api1/rt1/rr1", map[string]string{"id": "rr1", "api_id": "api1", "route_id": "rt1"}},
	{"aws", "aws_apigatewayv2_stage", "api1/prod", nil, "api1/prod", map[string]string{"id": "prod", "api_id": "api1", "name": "prod"}},
	// ses/receipt_rule.go: d.SetId(ruleName).
	{"aws", "aws_ses_receipt_rule", "set1:rule1", nil, "set1:rule1", map[string]string{"id": "rule1", "rule_set_name": "set1", "name": "rule1"}},
	// eks/pod_identity_association.go: the association's ID.
	{"aws", "aws_eks_pod_identity_association", "c1,a-123", nil, "c1,a-123",
		map[string]string{"id": "a-123", "association_id": "a-123", "cluster_name": "c1", "namespace": "default"}},
	// iam/group_policy_attachment.go: d.SetId(sdkid.PrefixedUniqueId(group + "-")).
	{"aws", "aws_iam_group_policy_attachment", "g1/arn:aws:iam::aws:policy/ReadOnlyAccess", map[string]string{"group": "g1", "policy_arn": "arn:aws:iam::aws:policy/ReadOnlyAccess"}, "g1/arn:aws:iam::aws:policy/ReadOnlyAccess",
		map[string]string{"id": "g1-20260101000000000000000001", "group": "g1", "policy_arn": "arn:aws:iam::aws:policy/ReadOnlyAccess"}},
	// codedeploy/app.go: appCreateResourceID(applicationID, name).
	{"aws", "aws_codedeploy_app", "app1", nil, "app1", map[string]string{"id": "1111-2222:app1", "application_id": "1111-2222", "name": "app1"}},
	// wafv2/*.go: d.SetId of the first part of the import ID.
	{"aws", "aws_wafv2_ip_set", "id1/n1/REGIONAL", nil, "id1/n1/REGIONAL", map[string]string{"id": "id1", "name": "n1", "scope": "REGIONAL"}},
	{"aws", "aws_wafv2_regex_pattern_set", "id1/n1/REGIONAL", nil, "id1/n1/REGIONAL", map[string]string{"id": "id1", "name": "n1", "scope": "REGIONAL"}},
	{"aws", "aws_wafv2_rule_group", "id1/n1/CLOUDFRONT", nil, "id1/n1/CLOUDFRONT", map[string]string{"id": "id1", "name": "n1", "scope": "CLOUDFRONT"}},
	{"aws", "aws_wafv2_web_acl", "id1/n1/REGIONAL", nil, "id1/n1/REGIONAL", map[string]string{"id": "id1", "name": "n1", "scope": "REGIONAL"}},
	// tpgiamresource/resource_iam_member.go: d.SetId of the resource's ID,
	// the role and the member, and the condition's key.
	grant("google_storage_bucket_iam_member", "b/b1 roles/storage.objectViewer user:a@b.com",
		"b/b1/roles/storage.objectViewer/user:a@b.com", "roles/storage.objectViewer", "user:a@b.com"),
	grant("google_project_iam_member", "p1 projects/p1/roles/deploy group:g@b.com until 2027",
		"p1/projects/p1/roles/deploy/group:g@b.com/until 2027/a date/request.time < timestamp(\"2027-01-01T00:00:00Z\")", "projects/p1/roles/deploy", "group:g@b.com"),
	grant("google_kms_crypto_key_iam_member", "p1/europe-west2/r1/k1 roles/cloudkms.viewer user:a@b.com",
		"projects/p1/locations/europe-west2/keyRings/r1/cryptoKeys/k1/roles/cloudkms.viewer/user:a@b.com", "roles/cloudkms.viewer", "user:a@b.com"),
	grant("google_kms_key_ring_iam_member", "p1/europe-west2/r1 roles/cloudkms.viewer user:a@b.com",
		"projects/p1/locations/europe-west2/keyRings/r1/roles/cloudkms.viewer/user:a@b.com", "roles/cloudkms.viewer", "user:a@b.com"),
	grant("google_pubsub_topic_iam_member", "projects/p1/topics/t1 roles/pubsub.publisher user:a@b.com",
		"projects/p1/topics/t1/roles/pubsub.publisher/user:a@b.com", "roles/pubsub.publisher", "user:a@b.com"),
	grant("google_pubsub_subscription_iam_member", "projects/p1/subscriptions/s1 roles/pubsub.subscriber user:a@b.com",
		"projects/p1/subscriptions/s1/roles/pubsub.subscriber/user:a@b.com", "roles/pubsub.subscriber", "user:a@b.com"),
	grant("google_service_account_iam_member", "projects/p1/serviceAccounts/sa@p1.iam.gserviceaccount.com roles/iam.serviceAccountUser user:a@b.com",
		"projects/p1/serviceAccounts/sa@p1.iam.gserviceaccount.com/roles/iam.serviceAccountUser/user:a@b.com", "roles/iam.serviceAccountUser", "user:a@b.com"),
	grant("google_cloud_run_v2_service_iam_member", "projects/p1/locations/europe-west2/services/s1 roles/run.invoker allUsers",
		"projects/p1/locations/europe-west2/services/s1/roles/run.invoker/allUsers", "roles/run.invoker", "allUsers"),
	// sql/resource_sql_database_instance.go: d.SetId(instance.Name).
	{"google", "google_sql_database_instance", "projects/p1/instances/db1", map[string]string{"asset.project": "p1"}, "projects/p1/instances/db1",
		map[string]string{"id": "db1", "name": "db1", "project": "p1"}},
	// pubsub/resource_pubsub_subscription.go: the full name, but a state
	// written by hand may name the subscription by its name alone.
	{"google", "google_pubsub_subscription", "projects/p1/subscriptions/s1", map[string]string{"asset.project": "p1"}, "projects/p1/subscriptions/s1",
		map[string]string{"id": "s1", "name": "s1", "project": "p1"}},
	// container/resource_container_node_pool.go: locations/ for a zonal
	// cluster too.
	{"google", "google_container_node_pool", "projects/p1/zones/europe-west2-a/clusters/c1/nodePools/np", map[string]string{"asset.project": "p1", "asset.location": "europe-west2-a", "asset.parent": "projects/p1/zones/europe-west2-a/clusters/c1", "asset.name": "np"}, "p1/europe-west2-a/c1/np",
		map[string]string{"id": "projects/p1/locations/europe-west2-a/clusters/c1/nodePools/np", "project": "p1", "location": "europe-west2-a", "cluster": "c1", "name": "np"}},
	// logging/resource_logging_metric.go: "{{name}}".
	{"google", "google_logging_metric", "projects/p1/metrics/m1", map[string]string{"asset.project": "p1"}, "p1 m1",
		map[string]string{"id": "m1", "name": "m1", "project": "p1"}},
	// resourcemanager/resource_google_project.go: "projects/%s" of the
	// project ID, where the lister's name has the project's number.
	{"google", "google_project", "projects/123", map[string]string{"asset.project": "p1"}, "p1",
		map[string]string{"id": "projects/p1", "project_id": "p1", "number": "123"}},
}

// joinedInCode reports whether stateIDsOf works out the join of typ itself,
// rather than from a catalogue template.
func joinedInCode(typ string) bool {
	return typ == "aws_iam_user_group_membership" || (strings.HasPrefix(typ, "google_") && strings.HasSuffix(typ, "_iam_member"))
}

// grant is a Google grant as stateIDMismatches has it: listed and imported
// by id, and held in state with the id stateID.
func grant(typ, id, stateID, role, member string) stateIDMismatch {
	return stateIDMismatch{"google", typ, id, map[string]string{"role": role, "member": member}, id,
		map[string]string{"id": stateID, "role": role, "member": member, "etag": "BwX"}}
}

// stateOf writes a Terraform state holding one instance of typ whose
// attributes are attributes, and returns its path.
func stateOf(t *testing.T, typ string, attributes map[string]string) string {
	t.Helper()
	content, err := json.Marshal(map[string]any{"version": 4, "resources": []any{map[string]any{
		"mode": "managed", "type": typ, "name": "x",
		"instances": []any{map[string]any{"attributes": attributes}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A resource whose state id is neither its lister's ID nor its import ID is
// still left out as managed: the join builds the import ID from the
// attributes the state has.
func TestManagedStateFindsResourcesByTheirStateAttributes(t *testing.T) {
	t.Parallel()
	for _, tc := range stateIDMismatches {
		t.Run(tc.typ, func(t *testing.T) {
			t.Parallel()
			importID := importIDFunc(catalogue.MustBuiltin(catalogueName(tc.provider)))
			r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
			if got, _ := importID(r); got != tc.importID {
				t.Fatalf("import ID %q, want %q", got, tc.importID)
			}
			if got := tc.state["id"]; got == tc.id || got == tc.importID {
				t.Fatalf("state id %q is the lister's or the import ID: the type doesn't belong in the table", got)
			}
			listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
			sources := sourcesOf(t, listed, nil)
			options := Options{ManagedState: []string{stateOf(t, tc.typ, tc.state)}}
			if err := excludeManaged(t.Context(), NewRun(), options, listed.resources, sources, importID, nil); err != nil {
				t.Fatal(err)
			}
			if sources.Reason(r) == "" {
				t.Errorf("%s %s, which the state names %q, is not left out as managed", tc.typ, tc.id, tc.state["id"])
			}
		})
	}
}

// What another resource of the type has in state isn't taken for the listed
// one, though its state id is the same: two Lambda functions can have a
// permission with one statement ID, and two APIs a stage of one name.
func TestManagedStateDoesNotTakeAnotherResourceForIt(t *testing.T) {
	t.Parallel()
	for _, tc := range stateIDMismatches {
		t.Run(tc.typ, func(t *testing.T) {
			t.Parallel()
			other := map[string]string{}
			for k, v := range tc.state {
				if k != "id" {
					other[k] = v + "-other"
				}
			}
			other["id"] = tc.state["id"]
			importID := importIDFunc(catalogue.MustBuiltin(catalogueName(tc.provider)))
			r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
			listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
			sources := sourcesOf(t, listed, nil)
			options := Options{ManagedState: []string{stateOf(t, tc.typ, other)}}
			if err := excludeManaged(t.Context(), NewRun(), options, listed.resources, sources, importID, nil); err != nil {
				t.Fatal(err)
			}
			if reason := sources.Reason(r); reason != "" {
				t.Errorf("%s %s is left out as managed by a resource of the same state id with other attributes: %s", tc.typ, tc.id, reason)
			}
		})
	}
}

// The types the table says have a state id of their own are those the
// catalogue gives a state_id to, and those whose state attributes the state
// reader keeps, and no others, so that a type changed in one of the three is
// a test failing until the others follow. Each state_id's fields are the
// attributes the reader keeps for the type, and the id.
func TestStateIDMismatchesAreEveryTypeTheCatalogueJoinsByAttributes(t *testing.T) {
	t.Parallel()
	var derived, tabled, read []string
	for _, provider := range []string{"aws", "azapi", "azurerm", "google"} {
		cat := catalogue.MustBuiltin(provider)
		for _, typ := range cat.Types() {
			e, _ := cat.Entry(typ)
			if len(e.StateID) == 0 {
				continue
			}
			derived = append(derived, typ)
			var fields []string
			for _, tmpl := range e.StateID {
				for _, f := range tmpl.Fields() {
					if f != "id" && !slices.Contains(fields, f) {
						fields = append(fields, f)
					}
				}
			}
			slices.Sort(fields)
			kept := slices.Clone(tfstate.JoinAttributes(typ))
			slices.Sort(kept)
			if !slices.Equal(fields, kept) {
				t.Errorf("%s: state_id uses %v, the state reader keeps %v", typ, fields, kept)
			}
		}
	}
	for _, tc := range stateIDMismatches {
		if joinedInCode(tc.typ) {
			continue
		}
		tabled = append(tabled, tc.typ)
		if len(tfstate.JoinAttributes(tc.typ)) > 0 {
			read = append(read, tc.typ)
		}
	}
	slices.Sort(derived)
	slices.Sort(tabled)
	slices.Sort(read)
	if !slices.Equal(derived, tabled) || !slices.Equal(read, tabled) {
		t.Errorf("the catalogue joins by state attributes\n%s\nthe table has\n%s\nthe state reader keeps attributes of\n%s",
			strings.Join(derived, "\n"), strings.Join(tabled, "\n"), strings.Join(read, "\n"))
	}
}

// A membership's state id is random, and one resource may hold several of a
// user's groups, each of which the lister lists apart: all are managed, and
// another user's or group's are not.
func TestManagedStateFindsEveryGroupOfAMembership(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	state := `{"version": 4, "resources": [{"mode": "managed", "type": "aws_iam_user_group_membership", "name": "x",
	  "instances": [{"attributes": {"id": "terraform-20260101000000000000000001", "user": "alice", "groups": ["admins", "devs"]}}]}]}`
	if err := os.WriteFile(path, []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	var resources []harvest.Resource
	for _, id := range []string{"alice/admins", "alice/devs", "alice/ops", "bob/devs"} {
		resources = append(resources, harvest.Record(id, "n", "aws_iam_user_group_membership", "aws", map[string]string{"user": "alice"}))
	}
	listed := listing{resources: map[string][]harvest.Resource{"iam": resources}}
	sources := sourcesOf(t, listed, nil)
	importID := importIDFunc(catalogue.MustBuiltin("aws"))
	if err := excludeManaged(t.Context(), NewRun(), Options{ManagedState: []string{path}}, listed.resources, sources, importID, nil); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, true, false, false} {
		if got := sources.Reason(resources[i]) != ""; got != want {
			t.Errorf("%s: left out %v, want %v", resources[i].Observed.ID, got, want)
		}
	}
}
