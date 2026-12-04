// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

const (
	recordSSOInstanceA = "arn:aws:sso:::instance/ssoins-1111111111111111"
	recordSSOInstanceB = "arn:aws:sso:::instance/ssoins-2222222222222222"
)

func recordSSOAdminAPI(t *testing.T, failing string) func(apiCall) string {
	return func(call apiCall) string {
		if call.Op == failing {
			return recordJSONError("AccessDeniedException")
		}
		switch call.Op {
		case "ListInstances":
			return `{"Instances":[{"InstanceArn":"` + recordSSOInstanceA + `","IdentityStoreId":"d-1"},{"InstanceArn":"` + recordSSOInstanceB + `","IdentityStoreId":"d-2"}]}`
		case "ListPermissionSets":
			switch recordJSONField(call, "InstanceArn") {
			case recordSSOInstanceA:
				if recordSecondPage(call) {
					return `{"PermissionSets":["arn:aws:sso:::permissionSet/ssoins-1111111111111111/ps-bbbb"]}`
				}
				return `{"PermissionSets":["arn:aws:sso:::permissionSet/ssoins-1111111111111111/ps-aaaa"],"NextToken":"` + nextPageToken + `"}`
			case recordSSOInstanceB:
				return `{"PermissionSets":["arn:aws:sso:::permissionSet/ssoins-2222222222222222/ps-cccc"]}`
			}
		}
		return recordUnexpected(t, call)
	}
}

// The lister lists the permission sets of each instance, by ARN, named
// after the ID that ends it, with the instance's ARN, across pages.
func TestRecordSSOAdminListsPermissionSets(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, recordSSOAdminAPI(t, ""))
	g := &SsoAdminLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_ssoadmin_permission_set", "arn:aws:sso:::permissionSet/ssoins-1111111111111111/ps-aaaa", "ps-aaaa", map[string]string{"instance_arn": recordSSOInstanceA}},
		recordedResource{"aws_ssoadmin_permission_set", "arn:aws:sso:::permissionSet/ssoins-1111111111111111/ps-bbbb", "ps-bbbb", map[string]string{"instance_arn": recordSSOInstanceA}},
		recordedResource{"aws_ssoadmin_permission_set", "arn:aws:sso:::permissionSet/ssoins-2222222222222222/ps-cccc", "ps-cccc", map[string]string{"instance_arn": recordSSOInstanceB}},
	)
}

func TestRecordSSOAdminReturnsErrors(t *testing.T) {
	t.Parallel()
	for _, failing := range []string{"ListInstances", "ListPermissionSets"} {
		t.Run(failing, func(t *testing.T) {
			ctx := useFakeAPI(t, recordSSOAdminAPI(t, failing))
			g := &SsoAdminLister{}

			assertRecordedError(t, listError(ctx, g), "AccessDeniedException")
		})
	}
}
