package inventory

import rego.v1

in_scope(scope, include) := on("aws", scope, include)

on(provider, scope, include) := {"version": 1, "resource": {
	"key": "x",
	"provider": provider,
	"scope": scope,
	"type": "aws_s3_bucket",
	"id": "logs",
	"name": "",
	"service": "s3",
	"tags": {},
	"reason": "",
	"include": include,
	"unread": [],
}}

test_approved_region_passes if {
	count(deny) == 0 with input as in_scope("aws/123456789012/eu-west-2", true)
}

test_other_region_is_denied if {
	deny == {{"msg": "logs is in us-east-1, which isn't an approved region", "rule": "approved-region"}} with input as in_scope("aws/123456789012/us-east-1", true)
}

test_global_resources_are_not_judged if {
	count(deny) == 0 with input as in_scope("aws/123456789012/global", true)
}

test_entries_without_a_scope_are_not_judged if {
	count(deny) == 0 with input as in_scope("", true)
}

test_unselected_entry_is_not_judged if {
	count(deny) == 0 with input as in_scope("aws/123456789012/us-east-1", false)
}

test_generated_terraform_is_not_judged if {
	count(deny) == 0 with input as {"resource": {"aws_s3_bucket": {"logs": {}}}}
}

test_google_region_is_judged if {
	count(deny) == 0 with input as on("google", "google/my-project/europe-west2", true)
	count(deny) == 1 with input as on("google", "google/my-project/us-central1", true)
}

test_azure_entries_are_not_judged if {
	count(deny) == 0 with input as on("azure", "azure/00000000-0000-0000-0000-000000000000/all", true)
	count(deny) == 0 with input as on("azure", "azure/00000000-0000-0000-0000-000000000000/my-rg", true)
}
