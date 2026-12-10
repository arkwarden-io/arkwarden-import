# Every selected resource carries the tags the estate's cost and
# environment reporting needs: env is required (deny), cost-centre is
# wanted (warn).
#
# It judges a selection file's entries only: input.resource.include is
# true for an entry the import selects and never for generated Terraform.
# A resource whose tags discover could not read (input.resource.unread)
# is skipped, not failed.
package inventory

import rego.v1

required_tags := {"env"}

wanted_tags := {"cost-centre"}

# Whether the entry's tags are known and it is selected.
judged if {
	input.resource.include
	not "tags" in input.resource.unread
}

deny contains {
	"msg": sprintf("%s has no %s tag", [input.resource.id, tag]),
	"rule": "required-tag",
} if {
	judged
	some tag in required_tags
	not input.resource.tags[tag]
}

warn contains {
	"msg": sprintf("%s has no %s tag", [input.resource.id, tag]),
	"rule": "wanted-tag",
} if {
	judged
	some tag in wanted_tags
	not input.resource.tags[tag]
}
