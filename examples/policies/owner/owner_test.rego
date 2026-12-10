package inventory

import rego.v1

tagged(tags, include) := {"version": 1, "resource": {
	"key": "x",
	"provider": "aws",
	"scope": "aws/123456789012/eu-west-2",
	"type": "aws_s3_bucket",
	"id": "logs",
	"name": "",
	"service": "s3",
	"tags": tags,
	"reason": "",
	"include": include,
	"unread": [],
}}

test_owner_tag_passes if {
	entry := tagged({"owner": "platform"}, true)
	count(deny) == 0 with input as entry
	count(warn) == 0 with input as entry
}

test_team_tag_counts_as_an_owner if {
	count(deny) == 0 with input as tagged({"Team": "data"}, true)
}

test_no_owner_is_denied if {
	deny == {{"msg": "logs has no owner tag", "rule": "owner-tag"}} with input as tagged({"env": "prod"}, true)
}

test_placeholder_owner_warns if {
	entry := tagged({"owner": "TBD"}, true)
	count(deny) == 0 with input as entry
	warn == {{"msg": "logs's owner is a placeholder", "rule": "owner-placeholder"}} with input as entry
}

test_unselected_entry_is_not_judged if {
	count(deny) == 0 with input as tagged({}, false)
}

test_unread_tags_are_unknown_not_missing if {
	entry := json.patch(tagged({}, true), [{"op": "replace", "path": "/resource/unread", "value": ["tags"]}])
	count(deny) == 0 with input as entry
}

test_generated_terraform_is_not_judged if {
	count(deny) == 0 with input as {"resource": {"aws_s3_bucket": {"logs": {}}}}
}
