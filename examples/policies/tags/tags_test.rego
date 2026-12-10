package inventory

import rego.v1

selected(tags) := {"version": 1, "resource": {
	"key": "aws/123456789012/eu-west-2 aws_s3_bucket logs",
	"provider": "aws",
	"scope": "aws/123456789012/eu-west-2",
	"type": "aws_s3_bucket",
	"id": "logs",
	"name": "",
	"service": "s3",
	"tags": tags,
	"reason": "",
	"include": true,
	"unread": [],
}}

test_fully_tagged_passes if {
	entry := selected({"env": "prod", "cost-centre": "1234"})
	count(deny) == 0 with input as entry
	count(warn) == 0 with input as entry
}

test_missing_env_is_denied if {
	entry := selected({"cost-centre": "1234"})
	deny == {{"msg": "logs has no env tag", "rule": "required-tag"}} with input as entry
}

test_missing_cost_centre_warns if {
	entry := selected({"env": "prod"})
	count(deny) == 0 with input as entry
	warn == {{"msg": "logs has no cost-centre tag", "rule": "wanted-tag"}} with input as entry
}

test_unselected_entry_is_not_judged if {
	entry := json.patch(selected({}), [{"op": "replace", "path": "/resource/include", "value": false}])
	count(deny) == 0 with input as entry
	count(warn) == 0 with input as entry
}

test_unread_tags_are_unknown_not_missing if {
	entry := json.patch(selected({}), [{"op": "replace", "path": "/resource/unread", "value": ["tags"]}])
	count(deny) == 0 with input as entry
	count(warn) == 0 with input as entry
}

test_generated_terraform_is_not_judged if {
	# Another gate's input has no resource.include: nothing fires.
	count(deny) == 0 with input as {"resource": {"aws_s3_bucket": {"logs": {}}}}
}
