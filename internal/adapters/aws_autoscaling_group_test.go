// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"strings"
	"testing"
)

const asgBase = `resource "aws_autoscaling_group" "web" {
  name     = "web"
  min_size = 1
  max_size = 3
  launch_template {
    id      = aws_launch_template.web.id
    name    = "web"
    version = "$Latest"
  }
  tag {
    key                 = "Name"
    value               = "web"
    propagate_at_launch = true
  }
`

func TestAutoscalingGroupMapsTemplateAndTags(t *testing.T) {
	t.Parallel()
	call, err := awsAutoscalingGroup.Map(cluster(t, asgBase+`  load_balancers      = []
  target_group_arns   = []
  vpc_zone_identifier = [aws_subnet.a.id]
  tag {
    key                 = "kubernetes.io/cluster/x"
    value               = "owned"
    propagate_at_launch = false
  }
  capacity_reservation_specification {
    capacity_reservation_preference = "default"
  }
  instance_maintenance_policy {
    min_healthy_percentage = 90
    max_healthy_percentage = 110
  }
}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, awsAutoscalingGroup, call)
	for _, want := range []string{
		"use_name_prefix = false", "create_launch_template = false",
		"launch_template_id = aws_launch_template.web.id", `launch_template_version = "$Latest"`,
		"vpc_zone_identifier = [aws_subnet.a.id]", "min_healthy_percentage = 90",
		`autoscaling_group_tags = { "kubernetes.io/cluster/x" = "owned" }`,
		`autoscaling_group_tags_not_propagate_at_launch = ["kubernetes.io/cluster/x"]`,
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	if call.Outputs["aws_autoscaling_group.web"]["name"] != "autoscaling_group_name" {
		t.Errorf("outputs: %v", call.Outputs)
	}
}

// A Name tag of its own, or one that doesn't propagate, is passed.
func TestAutoscalingGroupKeepsAnotherNameTag(t *testing.T) {
	t.Parallel()
	body := strings.Replace(asgBase, `value               = "web"`, `value               = "web-node"`, 1)
	call, err := awsAutoscalingGroup.Map(cluster(t, body+"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := called(t, awsAutoscalingGroup, call); !strings.Contains(got, squash(`autoscaling_group_tags = { "Name" = "web-node" }`)) {
		t.Errorf("call:\n%s", got)
	}
}

func TestAutoscalingGroupDeclines(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ body, reason string }{
		"no Name tag":     {strings.Replace(asgBase, `"Name"`, `"Team"`, 1) + "}\n", "Name tag"},
		"no template":     {`resource "aws_autoscaling_group" "a" { name = "a" }`, "launch_template"},
		"target group":    {asgBase + "  target_group_arns = [\"arn:x\"]\n}\n", "target_group_arns"},
		"warm pool":       {asgBase + "  warm_pool {}\n}\n", "warm_pool"},
		"name prefix":     {asgBase + "  name_prefix = \"web-\"\n}\n", "name_prefix"},
		"reservation":     {asgBase + "  capacity_reservation_specification {\n    capacity_reservation_preference = \"none\"\n  }\n}\n", "capacity_reservation_specification"},
		"unmapped blocks": {asgBase + "  initial_lifecycle_hook {}\n}\n", "initial_lifecycle_hook"},
	} {
		_, err := awsAutoscalingGroup.Map(cluster(t, c.body))
		if !IsDecline(err) || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
