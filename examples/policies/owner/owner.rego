# Every selected resource names who owns it: an owner or team tag (the
# keys the picker and the report read by default; add yours). An owner
# that is a placeholder only warns. Resources whose tags discover could not
# read are skipped.
package inventory

import rego.v1

owner_keys := ["owner", "Owner", "team", "Team"]

placeholders := {"", "unknown", "tbd", "todo", "none", "n/a"}

judged if {
	input.resource.include
	not "tags" in input.resource.unread
}

owners := [v |
	some key in owner_keys
	v := input.resource.tags[key]
]

deny contains {
	"msg": sprintf("%s has no owner tag", [input.resource.id]),
	"rule": "owner-tag",
} if {
	judged
	count(owners) == 0
}

warn contains {
	"msg": sprintf("%s's owner is a placeholder", [input.resource.id]),
	"rule": "owner-placeholder",
} if {
	judged
	count(owners) > 0
	every o in owners {
		lower(o) in placeholders
	}
}
