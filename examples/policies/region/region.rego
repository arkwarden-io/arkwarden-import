# Selected resources are in an approved region. The region is the last
# part of the scope discover listed the entry in (aws/123456789012/eu-west-2);
# global resources and entries without a scope are not judged, and
# neither is anything that is not selected.
package inventory

import rego.v1

# Edit these to the regions your estate may use.
approved_regions := {
	"eu-west-1", "eu-west-2", # AWS
	"uksouth", "ukwest", # Azure
	"europe-west2", # Google Cloud
}

region := r if {
	parts := split(input.resource.scope, "/")
	count(parts) == 3
	r := parts[2]
	r != "global"
}

deny contains {
	"msg": sprintf("%s is in %s, which isn't an approved region", [input.resource.id, region]),
	"rule": "approved-region",
} if {
	input.resource.include
	not region in approved_regions
}
