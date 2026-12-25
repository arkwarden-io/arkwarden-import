// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import "strings"

// joinAttributes are the attributes read of the instances of the types whose
// state id isn't the ID they are imported by, nor the one their lister
// records: an API Gateway method's state id is a hash of its parts, a Lambda
// permission's its statement ID alone, and a Bedrock guardrail's state has no
// id at all. Their attributes name the resource, so that the importer builds
// the ID it finds a listed resource by from them (the catalogue's state_id).
// Only these attributes of only these types are kept, and they hold names and
// IDs, never values a resource is configured with. A list, such as a user's
// groups, is kept as its names joined by "/". A type's attributes are
// those the catalogue's state_id template for the type uses (a test keeps
// the two together).
var joinAttributes = map[string][]string{
	"aws_api_gateway_authorizer":           {"rest_api_id"},
	"aws_api_gateway_deployment":           {"rest_api_id"},
	"aws_api_gateway_gateway_response":     {"rest_api_id", "response_type"},
	"aws_api_gateway_integration":          {"rest_api_id", "resource_id", "http_method"},
	"aws_api_gateway_integration_response": {"rest_api_id", "resource_id", "http_method", "status_code"},
	"aws_api_gateway_method":               {"rest_api_id", "resource_id", "http_method"},
	"aws_api_gateway_method_response":      {"rest_api_id", "resource_id", "http_method", "status_code"},
	"aws_api_gateway_model":                {"rest_api_id", "name"},
	"aws_api_gateway_resource":             {"rest_api_id"},
	"aws_api_gateway_stage":                {"rest_api_id", "stage_name"},
	"aws_apigatewayv2_authorizer":          {"api_id"},
	"aws_apigatewayv2_integration":         {"api_id"},
	"aws_apigatewayv2_model":               {"api_id"},
	"aws_apigatewayv2_route":               {"api_id"},
	"aws_apigatewayv2_route_response":      {"api_id", "route_id"},
	"aws_apigatewayv2_stage":               {"api_id", "name"},
	"aws_bedrock_guardrail":                {"guardrail_id", "version"},
	"aws_codedeploy_app":                   {"name"},
	"aws_eks_pod_identity_association":     {"cluster_name", "association_id"},
	"aws_iam_group_policy_attachment":      {"group", "policy_arn"},
	"aws_iam_user_group_membership":        {"user", "groups"},
	"aws_lambda_permission":                {"function_name", "statement_id"},
	"aws_ses_receipt_rule":                 {"rule_set_name", "name"},
	"aws_wafv2_ip_set":                     {"name", "scope"},
	"aws_wafv2_regex_pattern_set":          {"name", "scope"},
	"aws_wafv2_rule_group":                 {"name", "scope"},
	"aws_wafv2_web_acl":                    {"name", "scope"},
	"google_logging_metric":                {"project", "name"},
	"google_project":                       {"project_id"},

	"google_cloud_run_v2_service_iam_member": {"role", "member"},
	"google_container_node_pool":             {"project", "location", "cluster", "name"},
	"google_kms_crypto_key_iam_member":       {"role", "member"},
	"google_kms_key_ring_iam_member":         {"role", "member"},
	"google_project_iam_member":              {"role", "member"},
	"google_pubsub_subscription":             {"project", "name"},
	"google_pubsub_subscription_iam_member":  {"role", "member"},
	"google_pubsub_topic_iam_member":         {"role", "member"},
	"google_service_account_iam_member":      {"role", "member"},
	"google_sql_database_instance":           {"project", "name"},
	"google_storage_bucket_iam_member":       {"role", "member"},
}

// JoinAttributes returns the attributes an Instance of typ has in
// Instance.Attributes: none for most types.
func JoinAttributes(typ string) []string {
	return joinAttributes[typ]
}

// joinFields is what ParseFrom reads of the attributes of joinAttributes'
// types, whichever the type is; pick keeps the ones its type has.
type joinFields struct {
	Cluster       lenientString  `json:"cluster"`
	Groups        lenientStrings `json:"groups"`
	Location      lenientString  `json:"location"`
	Member        lenientString  `json:"member"`
	Role          lenientString  `json:"role"`
	User          lenientString  `json:"user"`
	APIID         lenientString  `json:"api_id"`
	AssociationID lenientString  `json:"association_id"`
	ClusterName   lenientString  `json:"cluster_name"`
	FunctionName  lenientString  `json:"function_name"`
	Group         lenientString  `json:"group"`
	GuardrailID   lenientString  `json:"guardrail_id"`
	HTTPMethod    lenientString  `json:"http_method"`
	PolicyARN     lenientString  `json:"policy_arn"`
	Project       lenientString  `json:"project"`
	ProjectID     lenientString  `json:"project_id"`
	ResourceID    lenientString  `json:"resource_id"`
	ResponseType  lenientString  `json:"response_type"`
	RestAPIID     lenientString  `json:"rest_api_id"`
	RouteID       lenientString  `json:"route_id"`
	RuleSetName   lenientString  `json:"rule_set_name"`
	StageName     lenientString  `json:"stage_name"`
	StatementID   lenientString  `json:"statement_id"`
	StatusCode    lenientString  `json:"status_code"`
	Version       lenientString  `json:"version"`
}

func (f joinFields) get(name string, azure azureAttributes) string {
	switch name {
	// name and scope are azureAttributes' fields too, which the decoder
	// reads once.
	case "name":
		return string(azure.Name)
	case "scope":
		return string(azure.Scope)
	case "api_id":
		return string(f.APIID)
	case "cluster":
		return string(f.Cluster)
	case "groups":
		return strings.Join(f.Groups, "/")
	case "location":
		return string(f.Location)
	case "member":
		return string(f.Member)
	case "role":
		return string(f.Role)
	case "user":
		return string(f.User)
	case "association_id":
		return string(f.AssociationID)
	case "cluster_name":
		return string(f.ClusterName)
	case "function_name":
		return string(f.FunctionName)
	case "group":
		return string(f.Group)
	case "guardrail_id":
		return string(f.GuardrailID)
	case "http_method":
		return string(f.HTTPMethod)
	case "policy_arn":
		return string(f.PolicyARN)
	case "project":
		return string(f.Project)
	case "project_id":
		return string(f.ProjectID)
	case "resource_id":
		return string(f.ResourceID)
	case "response_type":
		return string(f.ResponseType)
	case "rest_api_id":
		return string(f.RestAPIID)
	case "route_id":
		return string(f.RouteID)
	case "rule_set_name":
		return string(f.RuleSetName)
	case "stage_name":
		return string(f.StageName)
	case "statement_id":
		return string(f.StatementID)
	case "status_code":
		return string(f.StatusCode)
	case "version":
		return string(f.Version)
	}
	return ""
}

// pick returns the attributes of typ that f has, or nil.
func (f joinFields) pick(typ string, azure azureAttributes) map[string]string {
	var attributes map[string]string
	for _, name := range joinAttributes[typ] {
		if v := f.get(name, azure); v != "" {
			if attributes == nil {
				attributes = map[string]string{}
			}
			attributes[name] = v
		}
	}
	return attributes
}
