// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package google

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/api/cloudasset/v1"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// iamTarget is a kind of resource whose own IAM policy the iam service
// lists, and how its grants map to Terraform: one non-authoritative
// *_iam_member for each member of each role binding. The authoritative
// *_iam_binding and *_iam_policy would remove the grants the import
// didn't list.
type iamTarget struct {
	// assetType is the Cloud Asset Inventory type of the resource.
	assetType string
	// iamType is the Terraform type of one member's grant on it.
	iamType string
	// parse reads the resource's name, which the search gives without the
	// service's host (see assetID), into the prefix of the grant's import
	// ID (the provider's format of the resource, which the role, the
	// member and the condition's title follow, separated by spaces), the
	// resource's short name and the arguments that identify it.
	parse func(path string, emails map[string]string) (importPrefix, name string, arguments map[string]string, ok bool)
}

// serviceAccountAssetType is the asset type of a service account, whose
// email the search of IAM policies doesn't return when Google names the
// account by its unique ID.
const serviceAccountAssetType = "iam.googleapis.com/ServiceAccount"

// iamTargets are the resources whose IAM policies the iam service lists,
// by asset type: Cloud Storage buckets, service accounts, KMS key rings
// and crypto keys, Pub/Sub topics and subscriptions, and Cloud Run
// services.
var iamTargets = []iamTarget{
	{
		assetType: "storage.googleapis.com/Bucket",
		iamType:   "google_storage_bucket_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			bucket := lastSegment(path)
			return "b/" + bucket, bucket, map[string]string{"bucket": bucket}, bucket != ""
		},
	},
	{
		assetType: serviceAccountAssetType,
		iamType:   "google_service_account_iam_member",
		parse: func(path string, emails map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			account := s["serviceAccounts"]
			if !strings.Contains(account, "@") {
				account = emails[account]
			}
			if s["projects"] == "" || account == "" {
				return "", "", nil, false
			}
			id := "projects/" + s["projects"] + "/serviceAccounts/" + account
			return id, strings.SplitN(account, "@", 2)[0], map[string]string{"service_account_id": id, "resource_name": account}, true
		},
	},
	{
		assetType: "cloudkms.googleapis.com/CryptoKey",
		iamType:   "google_kms_crypto_key_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			p, l, r, k := s["projects"], s["locations"], s["keyRings"], s["cryptoKeys"]
			if p == "" || l == "" || r == "" || k == "" {
				return "", "", nil, false
			}
			id := p + "/" + l + "/" + r + "/" + k
			return id, r + "_" + k, map[string]string{"crypto_key_id": "projects/" + p + "/locations/" + l + "/keyRings/" + r + "/cryptoKeys/" + k, "resource_name": k}, true
		},
	},
	{
		assetType: "cloudkms.googleapis.com/KeyRing",
		iamType:   "google_kms_key_ring_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			p, l, r := s["projects"], s["locations"], s["keyRings"]
			if p == "" || l == "" || r == "" {
				return "", "", nil, false
			}
			id := p + "/" + l + "/" + r
			return id, r, map[string]string{"key_ring_id": "projects/" + p + "/locations/" + l + "/keyRings/" + r, "resource_name": r}, true
		},
	},
	{
		assetType: "pubsub.googleapis.com/Topic",
		iamType:   "google_pubsub_topic_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			p, t := s["projects"], s["topics"]
			return "projects/" + p + "/topics/" + t, t, map[string]string{"topic": t, "resource_name": t}, p != "" && t != ""
		},
	},
	{
		assetType: "pubsub.googleapis.com/Subscription",
		iamType:   "google_pubsub_subscription_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			p, n := s["projects"], s["subscriptions"]
			return "projects/" + p + "/subscriptions/" + n, n, map[string]string{"subscription": n, "resource_name": n}, p != "" && n != ""
		},
	},
	{
		assetType: "run.googleapis.com/Service",
		iamType:   "google_cloud_run_v2_service_iam_member",
		parse: func(path string, _ map[string]string) (string, string, map[string]string, bool) {
			s := pathSegments(path)
			p, l, n := s["projects"], s["locations"], s["services"]
			return "projects/" + p + "/locations/" + l + "/services/" + n, n, map[string]string{"location": l, "name": n, "resource_name": n}, p != "" && l != "" && n != ""
		},
	},
}

// pathSegments reads a resource's name as the pairs of its segments:
// projects/p/locations/l/services/s is projects=p, locations=l,
// services=s.
func pathSegments(path string) map[string]string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	pairs := map[string]string{}
	for i := 0; i+1 < len(parts); i += 2 {
		pairs[parts[i]] = parts[i+1]
	}
	return pairs
}

// resourceIAM lists the grants of the policies of the project's resources
// (see iamTargets) with one paged search of the project's IAM policies,
// whatever the number of resources, for the targets whose types the import
// wants. A search that finds no service accounts' emails when it needs
// them, for service accounts Google names by their unique ID, searches
// the project's service accounts once more. Both need Cloud Asset
// Inventory: cloudasset.assets.searchAllIamPolicies on the project, which
// roles/cloudasset.viewer grants, and cloudasset.assets.searchAllResources
// for the emails. A project without the Cloud Asset API enabled has
// nothing for it to list, which is logged.
func (g *IamLister) resourceIAM(ctx context.Context, project string) ([]harvest.Resource, error) {
	targets := slices.DeleteFunc(slices.Clone(iamTargets), func(t iamTarget) bool { return !g.Wants(t.iamType) })
	if len(targets) == 0 {
		return nil, nil
	}
	svc, err := cloudasset.NewService(ctx, clientOptions(ctx, project)...)
	if err != nil {
		return nil, err
	}
	var assetTypes []string
	for _, t := range targets {
		assetTypes = append(assetTypes, t.assetType)
	}
	slices.Sort(assetTypes)
	var results []*cloudasset.IamPolicySearchResult
	err = svc.V1.SearchAllIamPolicies("projects/"+project).
		AssetTypes(assetTypes...).
		PageSize(500).
		Pages(ctx, func(page *cloudasset.SearchAllIamPoliciesResponse) error {
			results = append(results, page.Results...)
			return nil
		})
	if err != nil {
		if googleCodes.Classify(err) == harvest.OutcomeNothingToList {
			logging.Warnf("%s: iam: no resource IAM policies listed in project %s, as its Cloud Asset API isn't enabled: %v", g.Provider(), project, err)
			return nil, nil
		}
		return nil, fmt.Errorf("searching the IAM policies of the resources of project %s: %w", project, err)
	}
	var emails map[string]string
	var parts harvest.Parts
	if slices.ContainsFunc(results, needsEmail) {
		var err error
		if emails, err = serviceAccountEmails(ctx, svc, project); err != nil {
			parts.Add(nil, "", fmt.Errorf("finding the emails of the service accounts of project %s: %w", project, err))
		}
	}
	return resourceGrants(results, targets, emails, project, g.Provider()), parts.Err()
}

// needsEmail reports whether the result is of a service account named by
// its unique ID, whose email the grant is imported by.
func needsEmail(r *cloudasset.IamPolicySearchResult) bool {
	return r.AssetType == serviceAccountAssetType && !strings.Contains(lastSegment(r.Resource), "@")
}

// serviceAccountEmails returns the project's service accounts' emails by
// their unique IDs, from one search of the project's service accounts
// (the one cloud_asset makes, when it lists them in the same run).
func serviceAccountEmails(ctx context.Context, svc *cloudasset.Service, project string) (map[string]string, error) {
	accounts, err := searchOnce(ctx, svc, project, []string{serviceAccountAssetType})
	if err != nil {
		return nil, err
	}
	emails := map[string]string{}
	for _, r := range accounts {
		attributes := assetAttributes(r, assetID(r.Name, r.Project, project), project, nil)
		if email, id := attributes["asset.email"], attributes["asset.unique_id"]; email != "" && id != "" {
			emails[id] = email
		}
	}
	return emails, nil
}

// resourceGrants turns the policies a search found into one grant for each
// member of each role binding of a resource of targets' types. A policy of
// a resource the targets can't read the name of is logged and left out.
func resourceGrants(results []*cloudasset.IamPolicySearchResult, targets []iamTarget, emails map[string]string, project, provider string) []harvest.Resource {
	var resources []harvest.Resource
	for _, r := range results {
		if r.Policy == nil {
			continue
		}
		i := slices.IndexFunc(targets, func(t iamTarget) bool { return t.assetType == r.AssetType })
		if i < 0 {
			continue
		}
		target := targets[i]
		prefix, name, arguments, ok := target.parse(assetID(r.Resource, r.Project, project), emails)
		if !ok {
			logging.Warnf("%s: iam: the IAM policy of %s (%s) can't be read: no %s of it is listed", provider, r.Resource, r.AssetType, target.iamType)
			continue
		}
		for _, binding := range r.Policy.Bindings {
			title := ""
			if binding.Condition != nil {
				title = binding.Condition.Title
			}
			for _, member := range binding.Members {
				resources = append(resources, resourceGrant(target, prefix, name, arguments, project, binding.Role, member, title, provider))
			}
		}
	}
	return resources
}

// resourceGrant is member's grant of role on a resource, on the condition
// titled title, if any. It imports by the provider's format: the
// resource's, the role, the member and the condition's title, separated by
// spaces. It is named after the resource and the grant (see grantName).
func resourceGrant(target iamTarget, prefix, name string, arguments map[string]string, project, role, member, title, provider string) harvest.Resource {
	parts := []string{prefix, role, member}
	if title != "" {
		parts = append(parts, title)
	}
	attributes := map[string]string{
		"project":       project,
		"role":          role,
		"member":        member,
		"resource_name": name,
	}
	for k, v := range arguments {
		attributes[k] = v
	}
	if title != "" {
		attributes["condition_title"] = title
	}
	return harvest.Record(strings.Join(parts, " "), name+"_"+grantName(role, member, title), target.iamType, provider, attributes)
}

// resourceIAMTypes returns the Terraform types of the resource grants the
// iam service lists.
func resourceIAMTypes() []string {
	types := make([]string, 0, len(iamTargets))
	for _, t := range iamTargets {
		types = append(types, t.iamType)
	}
	return types
}
