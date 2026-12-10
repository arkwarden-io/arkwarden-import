// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The lister records the IDs Terraform imports WAFv2 resources with: ID,
// name and scope, and an association as the web ACL's ARN and the
// protected resource's.
func TestWafv2ListsWithImportIDs(t *testing.T) {
	t.Parallel()
	const aclARN = "arn:aws:wafv2:eu-west-2:123456789012:regional/webacl/edge/a1"
	const lbARN = "arn:aws:elasticloadbalancing:eu-west-2:123456789012:loadbalancer/app/web/50dc6c495c0c9188"
	ctx := useFakeAPI(t, func(call apiCall) string {
		switch call.Op {
		case "ListWebACLs":
			return `{"WebACLs":[{"Id":"a1","Name":"edge","ARN":"` + aclARN + `"}]}`
		case "ListResourcesForWebACL":
			if strings.Contains(call.Body, `"AGENTCORE_GATEWAY"`) {
				t.Error("asked about AgentCore gateways, whose associations Terraform can't import")
			}
			if strings.Contains(call.Body, `"APPLICATION_LOAD_BALANCER"`) {
				return `{"ResourceArns":["` + lbARN + `"]}`
			}
			return `{"ResourceArns":[]}`
		case "ListIPSets":
			return `{"IPSets":[{"Id":"i1","Name":"office"}]}`
		case "ListRegexPatternSets":
			return `{"RegexPatternSets":[]}`
		case "ListRuleGroups":
			return `{"RuleGroups":[{"Id":"g1","Name":"bots","ARN":"arn:group"}]}`
		case "ListLoggingConfigurations":
			return `{"LoggingConfigurations":[]}`
		}
		t.Errorf("unexpected call %s", call.Op)
		return `{}`
	})
	g := NewWafv2RegionalLister()

	resources, err := listChecked(ctx, t, g, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertIDs(t, resources, "aws_wafv2_web_acl", "a1/edge/REGIONAL")
	assertIDs(t, resources, "aws_wafv2_web_acl_association", aclARN+","+lbARN)
	assertIDs(t, resources, "aws_wafv2_ip_set", "i1/office/REGIONAL")
	assertIDs(t, resources, "aws_wafv2_rule_group", "g1/bots/REGIONAL")
	for _, r := range resources {
		if r.Address.Type == "aws_wafv2_web_acl_association" && r.RawName != "edge_web" {
			t.Errorf("association named %q, want edge_web", r.RawName)
		}
	}
}

// A list that fails leaves out only its kind, and the listing reads as
// partial.
func TestWafv2KeepsTheKindsThatListed(t *testing.T) {
	t.Parallel()
	assertKindFailures(t, func() harvest.Lister { return NewWafv2CloudfrontLister() },
		func(t *testing.T, failing string) context.Context {
			return useFakeAPI(t, func(call apiCall) string {
				if call.Op == failing {
					return recordJSONError("WAFInternalErrorException")
				}
				switch call.Op {
				case "ListWebACLs":
					return `{"WebACLs":[{"Id":"a1","Name":"edge","ARN":"arn:acl"}]}`
				case "ListIPSets":
					return `{"IPSets":[{"Id":"i1","Name":"office"}]}`
				case "ListRegexPatternSets":
					return `{"RegexPatternSets":[{"Id":"r1","Name":"bots"}]}`
				case "ListRuleGroups":
					return `{"RuleGroups":[{"Id":"g1","Name":"bots","ARN":"arn:group"}]}`
				case "ListLoggingConfigurations":
					return `{"LoggingConfigurations":[{"ResourceArn":"arn:acl"}]}`
				}
				return recordUnexpected(t, call)
			})
		},
		"WAFInternalErrorException",
		kindFailure{"ListWebACLs", "aws_wafv2_web_acl"},
		kindFailure{"ListIPSets", "aws_wafv2_ip_set"},
		kindFailure{"ListRegexPatternSets", "aws_wafv2_regex_pattern_set"},
		kindFailure{"ListRuleGroups", "aws_wafv2_rule_group"},
		kindFailure{"ListLoggingConfigurations", "aws_wafv2_web_acl_logging_configuration"},
	)
}
