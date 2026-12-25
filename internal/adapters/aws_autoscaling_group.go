// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"slices"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// awsAutoscalingGroup maps an Auto Scaling group onto
// terraform-aws-modules/autoscaling/aws. The call creates no launch
// template, instance profile, policy or schedule: what the group uses, and
// what refers to it, stays in the root. The module gives every group a Name
// tag, so it declines a group without one. It ignores changes to
// load_balancers and target_group_arns, and attaches traffic sources as
// resources of their own, so it declines a group with any. It declines a
// mixed instances policy, lifecycle hooks, a warm pool and instance
// refresh.
var awsAutoscalingGroup = Adapter{
	Source:  "terraform-aws-modules/autoscaling/aws",
	Version: "9.3.2",
	Anchor:  "aws_autoscaling_group",
	Inputs: append([]string{
		"autoscaling_group_tags", "autoscaling_group_tags_not_propagate_at_launch", "availability_zone_distribution",
		"create_launch_template", "instance_maintenance_policy", "launch_template_id", "launch_template_version",
		"name", "region", "use_name_prefix",
	}, asgArguments...),
	Outputs: []string{"autoscaling_group_arn", "autoscaling_group_id", "autoscaling_group_name"},
	Targets: []string{"aws_autoscaling_group.this"},
	Map:     mapAutoscalingGroup,
	// The module's variables' defaults, from its variables.tf, and the
	// provider's for those it passes on as a null.
	Defaults: map[string]cty.Value{
		"enabled_metrics":                  cty.ListValEmpty(cty.String),
		"health_check_grace_period":        cty.NumberIntVal(300),
		"ignore_failed_scaling_activities": cty.False,
		"metrics_granularity":              cty.StringVal("1Minute"),
		"protect_from_scale_in":            cty.False,
		"suspended_processes":              cty.ListValEmpty(cty.String),
		"termination_policies":             cty.ListValEmpty(cty.String),
	},
	// The module sets these from the inputs as they are (main.tf).
	Inverse: map[string]string{
		"aws_autoscaling_group.this.default_cooldown":          "default_cooldown",
		"aws_autoscaling_group.this.desired_capacity":          "desired_capacity",
		"aws_autoscaling_group.this.health_check_grace_period": "health_check_grace_period",
		"aws_autoscaling_group.this.health_check_type":         "health_check_type",
		"aws_autoscaling_group.this.max_instance_lifetime":     "max_instance_lifetime",
		"aws_autoscaling_group.this.max_size":                  "max_size",
		"aws_autoscaling_group.this.min_size":                  "min_size",
		"aws_autoscaling_group.this.protect_from_scale_in":     "protect_from_scale_in",
		"aws_autoscaling_group.this.vpc_zone_identifier":       "vpc_zone_identifier",
	},
}

// asgArguments are the group's arguments the module takes under the same
// names.
var asgArguments = []string{
	"availability_zones", "capacity_rebalance", "context", "default_cooldown", "default_instance_warmup",
	"desired_capacity", "desired_capacity_type", "enabled_metrics", "force_delete", "force_delete_warm_pool",
	"health_check_grace_period", "health_check_type", "ignore_failed_scaling_activities", "max_instance_lifetime",
	"max_size", "metrics_granularity", "min_size", "placement_group", "protect_from_scale_in",
	"service_linked_role_arn", "suspended_processes", "termination_policies", "vpc_zone_identifier",
	"wait_for_capacity_timeout",
}

func mapAutoscalingGroup(c Cluster) (*Call, error) {
	address := c.Anchor.Address()
	call := &Call{
		Addresses: map[string]string{address: "aws_autoscaling_group.this[0]"},
		Outputs: map[string]map[string]string{address: {
			"arn":  "autoscaling_group_arn",
			"id":   "autoscaling_group_id",
			"name": "autoscaling_group_name",
		}},
	}
	r := Read(address, c.Anchor.Body)
	if err := r.Require(call, Pair{"name", "name"}); err != nil {
		return nil, err
	}
	// The module's defaults are a name prefix and a launch template of its own.
	call.Set("use_name_prefix", hclwrite.TokensForValue(cty.False))
	call.Set("create_launch_template", hclwrite.TokensForValue(cty.False))
	if err := asgLaunchTemplate(call, r); err != nil {
		return nil, err
	}
	for _, arg := range append([]string{"region"}, asgArguments...) {
		r.CopyAs(call, Pair{arg, arg})
	}
	for _, single := range []struct {
		block string
		args  []string
	}{
		{"availability_zone_distribution", []string{"capacity_distribution_strategy"}},
		{"instance_maintenance_policy", []string{"min_healthy_percentage", "max_healthy_percentage"}},
	} {
		block, err := r.Block(single.block)
		if err != nil {
			return nil, err
		}
		if block != nil {
			var o Object
			o.Copy(block, single.args...)
			call.Set(single.block, o.Tokens())
		}
	}
	asgDefaultReservation(r)
	// The generated configuration may list no load balancers or target
	// groups, which is what the group has without the argument.
	for _, name := range []string{"load_balancers", "target_group_arns"} {
		if attr := c.Anchor.Body.GetAttribute(name); attr != nil && emptyList(attr.Expr().BuildTokens(nil)) {
			r.Ignore(name)
		}
	}
	if err := asgTags(call, r); err != nil {
		return nil, err
	}
	return call, r.Done()
}

// asgLaunchTemplate passes the group's launch template, which the module
// takes by its ID.
func asgLaunchTemplate(call *Call, r *Reader) error {
	template, err := r.Block("launch_template")
	if err != nil {
		return err
	}
	if template == nil {
		return Declinef("%s has no launch_template", r.path)
	}
	if err := template.Require(call, Pair{"id", "launch_template_id"}); err != nil {
		return err
	}
	template.CopyAs(call, Pair{"version", "launch_template_version"})
	template.Ignore("name") // the template's ID says which it is
	return nil
}

// asgDefaultReservation marks read the capacity reservation preference AWS
// gives every group, which the module has no input for: the provider keeps
// it as it is. Any other stays unread.
func asgDefaultReservation(r *Reader) {
	for _, b := range r.body.Blocks() {
		if b.Type() != "capacity_reservation_specification" {
			continue
		}
		attr := b.Body().GetAttribute("capacity_reservation_preference")
		if attr == nil || len(b.Body().Blocks()) > 0 || len(b.Body().Attributes()) > 1 {
			continue
		}
		if preference, ok := literalString(attr.Expr().BuildTokens(nil)); ok && preference == "default" {
			r.Ignore(b.Type())
		}
	}
}

// asgTags passes the group's tag blocks as autoscaling_group_tags, listing
// those that don't propagate to instances. The module adds a Name tag equal
// to the group's name, propagated, which a call leaves to it.
func asgTags(call *Call, r *Reader) error {
	var tags []hclwrite.ObjectAttrTokens
	var keys, unpropagated []string
	for _, tag := range r.Blocks("tag") {
		key, hasKey := tag.Attr("key")
		value, hasValue := tag.Attr("value")
		propagate, hasPropagate := tag.Attr("propagate_at_launch")
		name, literalKey := literalString(key)
		propagated, literalPropagate := literalBool(propagate)
		if !hasKey || !hasValue || !hasPropagate || !literalKey || !literalPropagate || slices.Contains(keys, name) {
			return Declinef("%s has a tag the module can't set", r.path)
		}
		keys = append(keys, name)
		if !propagated {
			unpropagated = append(unpropagated, name)
		}
		if own, ok := literalString(value); name == "Name" && propagated && ok {
			if group, ok := literalString(mustAttr(r, "name")); ok && group == own {
				continue
			}
		}
		tags = append(tags, hclwrite.ObjectAttrTokens{Name: hclwrite.TokensForValue(cty.StringVal(name)), Value: value})
	}
	if !slices.Contains(keys, "Name") {
		return Declinef("%s has no Name tag, which the module gives every group", r.path)
	}
	if len(tags) > 0 {
		call.Set("autoscaling_group_tags", hclwrite.TokensForObject(tags))
	}
	if len(unpropagated) > 0 {
		var list []hclwrite.Tokens
		for _, name := range unpropagated {
			list = append(list, hclwrite.TokensForValue(cty.StringVal(name)))
		}
		call.Set("autoscaling_group_tags_not_propagate_at_launch", hclwrite.TokensForTuple(list))
	}
	return nil
}
