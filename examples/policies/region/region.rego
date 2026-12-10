# Selected resources are in an approved region. On AWS and Google Cloud the
# region is the last part of the scope discover listed the entry in
# (aws/123456789012/eu-west-2, google/my-project/europe-west2). An Azure
# scope is a subscription and resource group, not a location, so Azure
# entries are not judged here. Global resources, entries without a scope
# and anything that is not selected are not judged either.
package inventory

import rego.v1

# Edit these to the regions your estate may use.
approved_regions := {
	"eu-west-1", "eu-west-2", # AWS
	"europe-west2", # Google Cloud
}

region_providers := {"aws", "google"}

region := r if {
	input.resource.provider in region_providers
	parts := split(input.resource.scope, "/")
	count(parts) == 3
	r := parts[2]
	r != "global"
}

deny contains {
	"msg": sprintf("%s is in %s, which isn't an approved region", [input.resource.id, r]),
	"rule": "approved-region",
} if {
	input.resource.include
	r := region
	not r in approved_regions
}
