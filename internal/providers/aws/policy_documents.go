// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

// policyDocuments names, per resource type, the arguments that hold an IAM
// policy as JSON, which --policy-style document writes as
// aws_iam_policy_document data sources: the resources' own policies, and
// the types whose only job is to attach one, as the provider's
// documentation has them. Arguments with a policy of another language
// (an ECR lifecycle policy, a queue's redrive allow policy, an
// Organizations policy) are not here.
func policyDocuments() map[string][]string {
	return map[string][]string{
		"aws_api_gateway_rest_api_policy":  {"policy"},
		"aws_backup_vault_policy":          {"policy"},
		"aws_cloudwatch_event_bus_policy":  {"policy"},
		"aws_dynamodb_resource_policy":     {"policy"},
		"aws_ecr_registry_policy":          {"policy"},
		"aws_ecr_repository_policy":        {"policy"},
		"aws_efs_file_system_policy":       {"policy"},
		"aws_elasticsearch_domain_policy":  {"access_policies"},
		"aws_glue_resource_policy":         {"policy"},
		"aws_iam_group_policy":             {"policy"},
		"aws_iam_policy":                   {"policy"},
		"aws_iam_role":                     {"assume_role_policy"},
		"aws_iam_role_policy":              {"policy"},
		"aws_iam_user_policy":              {"policy"},
		"aws_kms_key":                      {"policy"},
		"aws_kms_key_policy":               {"policy"},
		"aws_opensearch_domain":            {"access_policies"},
		"aws_opensearch_domain_policy":     {"access_policies"},
		"aws_s3_access_point":              {"policy"},
		"aws_s3_bucket_policy":             {"policy"},
		"aws_secretsmanager_secret":        {"policy"},
		"aws_secretsmanager_secret_policy": {"policy"},
		"aws_ses_identity_policy":          {"policy"},
		"aws_sns_topic":                    {"policy"},
		"aws_sns_topic_policy":             {"policy"},
		"aws_sqs_queue":                    {"policy"},
		"aws_sqs_queue_policy":             {"policy"},
		"aws_vpc_endpoint":                 {"policy"},
		"aws_vpc_endpoint_policy":          {"policy"},
	}
}
