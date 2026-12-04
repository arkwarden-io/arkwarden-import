// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package google

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"google.golang.org/api/compute/v1"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

// The project's IAM members, one per member of each binding, a
// conditional one with its condition's title. Service accounts and custom
// roles come from cloud_asset.
func TestIamList(t *testing.T) {
	var policyVersion float64
	fakeGoogle(t, func(r providertest.Request) providertest.Answer {
		switch {
		case r.Path == "/v1/projects/acme:getIamPolicy" && r.Method == http.MethodPost:
			var body struct {
				Options struct {
					RequestedPolicyVersion float64 `json:"requestedPolicyVersion"`
				} `json:"options"`
			}
			_ = json.Unmarshal([]byte(r.Body), &body)
			policyVersion = body.Options.RequestedPolicyVersion
			return providertest.JSON(`{"version": 3, "bindings": [
				{"role": "roles/viewer", "members": ["user:ana@acme.example", "group:ops@acme.example"]},
				{"role": "roles/editor", "members": ["user:ana@acme.example"], "condition": {"title": "expires_2027", "expression": "request.time < timestamp('2027-01-01T00:00:00Z')"}}
			]}`)
		case strings.HasSuffix(r.Path, ":searchAllIamPolicies"):
			return providertest.JSON(`{}`)
		default:
			return providertest.Status(http.StatusNotFound, r.Method+" "+r.Path)
		}
	})

	g := &IamLister{}
	g.SetSettings(listerSettings{project: "acme"})
	ctx := t.Context()
	resources, err := g.List(ctx, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, r := range resources {
		got = append(got, r.Address.Type+" "+r.Observed.ID)
	}
	sort.Strings(got)
	want := []string{
		"google_project_iam_member acme roles/editor user:ana@acme.example expires_2027",
		"google_project_iam_member acme roles/viewer group:ops@acme.example",
		"google_project_iam_member acme roles/viewer user:ana@acme.example",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("resources:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, r := range resources {
		if a := r.Observed.Attributes; a["project"] != "acme" || a["role"] == "" || a["member"] == "" {
			t.Errorf("%s: attributes %v", r.Observed.ID, a)
		}
	}
	if policyVersion != 3 {
		t.Errorf("requested policy version %v, want 3 for conditional bindings", policyVersion)
	}
	var names []string
	for _, r := range resources {
		names = append(names, r.RawName)
	}
	sort.Strings(names)
	if want := []string{"ana_editor_expires_2027", "ana_viewer", "ops_viewer"}; strings.Join(names, " ") != strings.Join(want, " ") {
		t.Errorf("names %v, want %v", names, want)
	}
}

// A grant is named after the member's short name and the role's, as an
// AWS policy attachment is after its role and policy. Before, it was named
// after the role and the whole member, such as
// roles_viewer_serviceaccount_deployer_acme_iam_gserviceaccount_com.
func TestGrantName(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ role, member, title, want string }{
		{"roles/viewer", "serviceAccount:deployer@acme.iam.gserviceaccount.com", "", "deployer_viewer"},
		{"roles/cloudscheduler.serviceAgent", "serviceAccount:service-123@gcp-sa-cloudscheduler.iam.gserviceaccount.com", "", "service-123_cloudscheduler.serviceAgent"},
		{"projects/acme/roles/deployer", "group:ops@acme.example", "", "ops_deployer"},
		{"roles/owner", "user:ana@acme.example", "until_2027", "ana_owner_until_2027"},
		{"roles/viewer", "domain:acme.example", "", "acme.example_viewer"},
		{"roles/storage.objectViewer", "allUsers", "", "allUsers_storage.objectViewer"},
		{"roles/viewer", "deleted:serviceAccount:ci@acme.iam.gserviceaccount.com?uid=123", "", "ci_viewer"},
		{"roles/run.invoker", "principal://iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/gh/subject/build@acme.example", "", "build_run.invoker"},
		{"roles/run.invoker", "principalSet://iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/gh/attribute.repository/acme/shop", "", "shop_run.invoker"},
	} {
		if got := grantName(tt.role, tt.member, tt.title); got != tt.want {
			t.Errorf("grantName(%q, %q, %q): got %q, want %q", tt.role, tt.member, tt.title, got, tt.want)
		}
	}
}

// The policy is the project's, in the import of global alone.
func TestIamListsNothingInARegion(t *testing.T) {
	cloud := fakeGoogle(t, unexpected)
	g := &IamLister{}
	g.SetSettings(listerSettings{project: "acme", region: compute.Region{Name: "us-central1"}})
	ctx := t.Context()
	resources, err := g.List(ctx, harvest.Settings{})
	if err != nil || len(resources) != 0 || len(cloud.Requests()) != 0 {
		t.Errorf("got %v, %v, asked for %v", resources, err, cloud.Paths())
	}
}

// A failing page is an error, not a loop.
func TestIamListFails(t *testing.T) {
	fakeGoogle(t, func(providertest.Request) providertest.Answer {
		return providertest.Status(http.StatusForbidden, `{"error": {"code": 403, "message": "denied"}}`)
	})

	g := &IamLister{}
	g.SetSettings(listerSettings{project: "acme"})
	ctx := t.Context()
	_, err := g.List(ctx, harvest.Settings{})
	if err == nil {
		t.Error("want an error")
	}
}

// The policies of the project's own resources come from one paged search
// of the project's IAM policies, whatever the number of resources, as one
// non-authoritative *_iam_member for each member of each role binding,
// imported by the provider's format of the resource. A service account
// Google names by its unique ID is imported by its email, from one search
// of the project's service accounts.
func TestIamListsResourcePolicies(t *testing.T) {
	var searches, serviceAccountSearches int
	var assetTypes []string
	var pages []string
	fakeGoogle(t, func(r providertest.Request) providertest.Answer {
		switch r.Path {
		case "/v1/projects/acme:getIamPolicy":
			return providertest.JSON(`{"bindings": [{"role": "roles/viewer", "members": ["user:ana@acme.example"]}]}`)
		case "/v1/projects/acme:searchAllIamPolicies":
			searches++
			assetTypes = r.Query["assetTypes"]
			pages = append(pages, r.Query.Get("pageToken"))
			if r.Query.Get("pageToken") == "" {
				return jsonOf(map[string]any{"nextPageToken": "two", "results": []map[string]any{
					iamResult("storage.googleapis.com/Bucket", "//storage.googleapis.com/acme-logs", "roles/storage.objectViewer", "group:ops@acme.example", ""),
					iamResult("storage.googleapis.com/Bucket", "//storage.googleapis.com/acme-logs", "roles/storage.objectCreator", "serviceAccount:sink@acme.iam.gserviceaccount.com", "expires_2027"),
					iamResult("iam.googleapis.com/ServiceAccount", "//iam.googleapis.com/projects/acme/serviceAccounts/104355798712345678901", "roles/iam.serviceAccountUser", "user:ana@acme.example", ""),
					iamResult("iam.googleapis.com/ServiceAccount", "//iam.googleapis.com/projects/acme/serviceAccounts/ci@acme.iam.gserviceaccount.com", "roles/iam.serviceAccountUser", "user:bob@acme.example", ""),
				}})
			}
			return jsonOf(map[string]any{"results": []map[string]any{
				iamResult("cloudkms.googleapis.com/CryptoKey", "//cloudkms.googleapis.com/projects/acme/locations/europe-west2/keyRings/app/cryptoKeys/disk", "roles/cloudkms.cryptoKeyEncrypterDecrypter", "serviceAccount:deployer@acme.iam.gserviceaccount.com", ""),
				iamResult("cloudkms.googleapis.com/KeyRing", "//cloudkms.googleapis.com/projects/acme/locations/europe-west2/keyRings/app", "roles/cloudkms.admin", "group:security@acme.example", ""),
				iamResult("pubsub.googleapis.com/Topic", "//pubsub.googleapis.com/projects/acme/topics/orders", "roles/pubsub.publisher", "serviceAccount:shop@acme.iam.gserviceaccount.com", ""),
				iamResult("pubsub.googleapis.com/Subscription", "//pubsub.googleapis.com/projects/acme/subscriptions/orders-worker", "roles/pubsub.subscriber", "serviceAccount:worker@acme.iam.gserviceaccount.com", ""),
				// A name with the project's number, which some services use.
				iamResult("run.googleapis.com/Service", "//run.googleapis.com/projects/123456789012/locations/europe-west2/services/shop", "roles/run.invoker", "allUsers", ""),
			}})
		case "/v1/projects/acme:searchAllResources":
			serviceAccountSearches++
			return jsonOf(map[string]any{"results": []map[string]any{
				asset("iam.googleapis.com/ServiceAccount", "//iam.googleapis.com/projects/acme/serviceAccounts/104355798712345678901", "global", map[string]any{
					"additionalAttributes": map[string]any{"email": "deployer@acme.iam.gserviceaccount.com", "uniqueId": "104355798712345678901"},
				}),
			}})
		}
		return unexpected(r)
	})

	g := &IamLister{}
	g.SetSettings(listerSettings{project: "acme"})
	resources, err := g.List(fastRetries(t), harvest.Settings{Provider: "google"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range resources {
		got[r.Address.Type+" "+r.Observed.ID] = r.RawName
	}
	want := map[string]string{
		"google_project_iam_member acme roles/viewer user:ana@acme.example":                                                                                           "ana_viewer",
		"google_storage_bucket_iam_member b/acme-logs roles/storage.objectViewer group:ops@acme.example":                                                              "acme-logs_ops_storage.objectViewer",
		"google_storage_bucket_iam_member b/acme-logs roles/storage.objectCreator serviceAccount:sink@acme.iam.gserviceaccount.com expires_2027":                      "acme-logs_sink_storage.objectCreator_expires_2027",
		"google_service_account_iam_member projects/acme/serviceAccounts/deployer@acme.iam.gserviceaccount.com roles/iam.serviceAccountUser user:ana@acme.example":    "deployer_ana_iam.serviceAccountUser",
		"google_service_account_iam_member projects/acme/serviceAccounts/ci@acme.iam.gserviceaccount.com roles/iam.serviceAccountUser user:bob@acme.example":          "ci_bob_iam.serviceAccountUser",
		"google_kms_crypto_key_iam_member acme/europe-west2/app/disk roles/cloudkms.cryptoKeyEncrypterDecrypter serviceAccount:deployer@acme.iam.gserviceaccount.com": "app_disk_deployer_cloudkms.cryptoKeyEncrypterDecrypter",
		"google_kms_key_ring_iam_member acme/europe-west2/app roles/cloudkms.admin group:security@acme.example":                                                       "app_security_cloudkms.admin",
		"google_pubsub_topic_iam_member projects/acme/topics/orders roles/pubsub.publisher serviceAccount:shop@acme.iam.gserviceaccount.com":                          "orders_shop_pubsub.publisher",
		"google_pubsub_subscription_iam_member projects/acme/subscriptions/orders-worker roles/pubsub.subscriber serviceAccount:worker@acme.iam.gserviceaccount.com":  "orders-worker_worker_pubsub.subscriber",
		"google_cloud_run_v2_service_iam_member projects/acme/locations/europe-west2/services/shop roles/run.invoker allUsers":                                        "shop_allUsers_run.invoker",
	}
	for id, name := range want {
		if got[id] != name {
			t.Errorf("%s: named %q, want %q", id, got[id], name)
		}
	}
	for id := range got {
		if _, ok := want[id]; !ok {
			t.Errorf("unexpected %s", id)
		}
	}
	if searches != 2 || len(pages) != 2 || serviceAccountSearches != 1 {
		t.Errorf("%d searches of IAM policies (pages %q) and %d of service accounts, want one paged search and one more", searches, pages, serviceAccountSearches)
	}
	if len(assetTypes) != len(iamTargets) {
		t.Errorf("searched the asset types %v, want the %d the grants are of", assetTypes, len(iamTargets))
	}
	for _, r := range resources {
		if r.Address.Type == "google_storage_bucket_iam_member" && (r.Observed.Attributes["bucket"] != "acme-logs" || r.Observed.Attributes["resource_name"] != "acme-logs") {
			t.Errorf("%s: attributes %v", r.Observed.ID, r.Observed.Attributes)
		}
	}
}

// iamResult is a policy search result of resource, with one binding of
// role to member, on the condition titled title, if any.
func iamResult(assetType, resource, role, member, title string) map[string]any {
	binding := map[string]any{"role": role, "members": []string{member}}
	if title != "" {
		binding["condition"] = map[string]any{"title": title, "expression": "true"}
	}
	return map[string]any{
		"assetType": assetType, "resource": resource, "project": "projects/123456789012",
		"policy": map[string]any{"bindings": []map[string]any{binding}},
	}
}

// The search of the resources' policies asks only for the types the
// import wants, and not at all where it wants none of them: the project's
// policy takes no search, and the resources' none of its own.
func TestIamAsksOnlyForWhatTheImportWants(t *testing.T) {
	for _, tc := range []struct {
		name      string
		unwanted  func(string) bool
		wantPaths []string
	}{
		{"no resource grants", func(typ string) bool { return typ != projectIAMMemberType }, []string{"/v1/projects/acme:getIamPolicy"}},
		{"only a bucket's", func(typ string) bool { return typ != "google_storage_bucket_iam_member" }, []string{"/v1/projects/acme:searchAllIamPolicies"}},
	} {
		cloud := fakeGoogle(t, func(r providertest.Request) providertest.Answer {
			if strings.HasSuffix(r.Path, ":getIamPolicy") {
				return providertest.JSON(`{}`)
			}
			if got := r.Query["assetTypes"]; strings.HasSuffix(r.Path, ":searchAllIamPolicies") && !slices.Equal(got, []string{"storage.googleapis.com/Bucket"}) {
				return unexpected(r)
			}
			return providertest.JSON(`{}`)
		})
		g := &IamLister{}
		g.SetSettings(listerSettings{project: "acme"})
		if _, err := g.List(fastRetries(t), harvest.Settings{Provider: "google", Unwanted: tc.unwanted}); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if got := cloud.Paths(); !slices.Equal(got, tc.wantPaths) {
			t.Errorf("%s: asked for %v, want %v", tc.name, got, tc.wantPaths)
		}
	}
}

// A project without the Cloud Asset API has no resource policies to list,
// which is logged; one whose search is refused fails the service in part,
// with the project's own policy still listed.
func TestIamResourceSearchFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		answer     providertest.Answer
		wantFailed bool
	}{
		{"API disabled", providertest.Status(http.StatusForbidden, `{"error": {"code": 403, "status": "PERMISSION_DENIED", "message": "disabled", "details": [{"@type": "type.googleapis.com/google.rpc.ErrorInfo", "reason": "SERVICE_DISABLED", "domain": "googleapis.com"}]}}`), false},
		{"permission denied", providertest.Status(http.StatusForbidden, `{"error": {"code": 403, "status": "PERMISSION_DENIED", "message": "denied"}}`), true},
	} {
		fakeGoogle(t, func(r providertest.Request) providertest.Answer {
			if strings.HasSuffix(r.Path, ":getIamPolicy") {
				return providertest.JSON(`{"bindings": [{"role": "roles/viewer", "members": ["user:ana@acme.example"]}]}`)
			}
			return tc.answer
		})
		g := &IamLister{}
		g.SetSettings(listerSettings{project: "acme"})
		resources, err := g.List(fastRetries(t), harvest.Settings{Provider: "google"})
		if len(resources) != 1 || resources[0].Address.Type != projectIAMMemberType {
			t.Errorf("%s: listed %v, want the project's grant", tc.name, resources)
		}
		if tc.wantFailed != harvest.IsPartial(err) || (!tc.wantFailed && err != nil) {
			t.Errorf("%s: error %v, want partial=%v", tc.name, err, tc.wantFailed)
		}
	}
}
