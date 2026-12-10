// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

func recordCognitoAPI(t *testing.T, failing string) func(apiCall) string {
	return func(call apiCall) string {
		if call.Op == failing {
			return recordJSONError("NotAuthorizedException")
		}
		// The three lists require MaxResults.
		if call.Op != "DescribeUserPool" && !strings.Contains(call.Body, `"MaxResults":`) {
			t.Errorf("%s without MaxResults: %s", call.Op, call.Body)
		}
		second := recordSecondPage(call)
		next := `,"NextToken":"` + nextPageToken + `"`
		switch call.Op {
		case "ListIdentityPools":
			if second {
				return `{"IdentityPools":[{"IdentityPoolId":"us-east-1:2222","IdentityPoolName":"partners"}]}`
			}
			return `{"IdentityPools":[{"IdentityPoolId":"us-east-1:1111","IdentityPoolName":"customers"}]` + next + `}`
		case "ListUserPools":
			if second {
				return `{"UserPools":[{"Id":"us-east-1_BBB","Name":"staff","Status":"Enabled"}]}`
			}
			return `{"UserPools":[{"Id":"us-east-1_AAA","Name":"customers","Status":"Enabled"}]` + next + `}`
		case "ListUserPoolClients":
			switch recordJSONField(call, "UserPoolId") {
			case "us-east-1_AAA":
				if second {
					return `{"UserPoolClients":[{"ClientId":"c2","ClientName":"mobile","UserPoolId":"us-east-1_AAA"}]}`
				}
				return `{"UserPoolClients":[{"ClientId":"c1","ClientName":"web","UserPoolId":"us-east-1_AAA"}]` + next + `}`
			case "us-east-1_BBB":
				return `{"UserPoolClients":[]}`
			}
		case "DescribeUserPool":
			switch recordJSONField(call, "UserPoolId") {
			case "us-east-1_AAA":
				return `{"UserPool":{"Id":"us-east-1_AAA","Domain":"customers-auth"}}`
			case "us-east-1_BBB":
				return `{"UserPool":{"Id":"us-east-1_BBB","Domain":"staff-prefix","CustomDomain":"login.example.org"}}`
			}
		}
		return recordUnexpected(t, call)
	}
}

// The lister lists identity pools, then user pools, then each user pool's
// clients and domain, by ID, named <name>_<ID>, across pages.
func TestRecordCognitoListsPoolsAndClients(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, recordCognitoAPI(t, ""))
	g := &CognitoLister{}

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_cognito_identity_pool", "us-east-1:1111", "customers_us-east-1:1111", nil},
		recordedResource{"aws_cognito_identity_pool", "us-east-1:2222", "partners_us-east-1:2222", nil},
		recordedResource{"aws_cognito_user_pool", "us-east-1_AAA", "customers_us-east-1_AAA", nil},
		recordedResource{"aws_cognito_user_pool", "us-east-1_BBB", "staff_us-east-1_BBB", nil},
		recordedResource{"aws_cognito_user_pool_client", "c1", "web_c1", map[string]string{"user_pool_id": "us-east-1_AAA"}},
		recordedResource{"aws_cognito_user_pool_client", "c2", "mobile_c2", map[string]string{"user_pool_id": "us-east-1_AAA"}},
		recordedResource{"aws_cognito_user_pool_domain", "customers-auth", "customers-auth", map[string]string{"user_pool_id": "us-east-1_AAA"}},
		recordedResource{"aws_cognito_user_pool_domain", "login.example.org", "login.example.org", map[string]string{"user_pool_id": "us-east-1_BBB"}},
	)
}

// A list of pools that fails leaves out only its kind, and the listing
// reads as partial.
func TestRecordCognitoKeepsTheKindsThatListed(t *testing.T) {
	t.Parallel()
	assertKindFailures(t, func() harvest.Lister { return &CognitoLister{} },
		func(t *testing.T, failing string) context.Context { return useFakeAPI(t, recordCognitoAPI(t, failing)) },
		"NotAuthorizedException",
		kindFailure{"ListIdentityPools", "aws_cognito_identity_pool"},
		kindFailure{"ListUserPools", "aws_cognito_user_pool"},
	)
}

// The parts of a user pool that fail to list leave out only them: the pools
// stay, and the listing reads as partial.
func TestRecordCognitoReturnsPartErrors(t *testing.T) {
	t.Parallel()
	for _, failing := range []string{"ListUserPoolClients", "DescribeUserPool"} {
		t.Run(failing, func(t *testing.T) {
			ctx := useFakeAPI(t, recordCognitoAPI(t, failing))
			g := &CognitoLister{}

			resources, err := listChecked(ctx, t, g, harvest.Settings{})

			assertRecordedError(t, err, "NotAuthorizedException")
			if !harvest.IsPartial(err) || len(resourceIDs(resources, "aws_cognito_user_pool")) != 2 {
				t.Errorf("want both pools kept and the listing partial, got %v, %v", resourceIDs(resources, "aws_cognito_user_pool"), err)
			}
		})
	}
}
