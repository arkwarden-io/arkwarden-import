// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"strings"
	"testing"
)

func TestEC2InstanceMapsSettings(t *testing.T) {
	t.Parallel()
	call, err := awsEC2Instance.Map(cluster(t, `resource "aws_instance" "app" {
  ami                    = "ami-1"
  instance_type          = "t3.micro"
  subnet_id              = "subnet-a"
  vpc_security_group_ids = [aws_security_group.app.id]
  tags                   = merge(local.tags, { Name = "app", role = "web" })
  capacity_reservation_specification {
    capacity_reservation_preference = "open"
  }
  credit_specification {
    cpu_credits = "unlimited"
  }
  enclave_options {
    enabled = false
  }
  root_block_device {
    volume_size = 8
    volume_type = "gp3"
  }
}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, awsEC2Instance, call)
	for _, want := range []string{
		`name = "app"`, `tags = merge(local.tags, { role = "web" })`, "create_security_group = false",
		"enable_volume_tags = false", `cpu_credits = "unlimited"`, "enclave_options_enabled = false",
		`capacity_reservation_specification = { capacity_reservation_preference = "open" }`,
		`root_block_device = { size = 8 type = "gp3" }`,
		"vpc_security_group_ids = [aws_security_group.app.id]",
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	if call.Addresses["aws_instance.app"] != "aws_instance.this[0]" {
		t.Errorf("addresses: %v", call.Addresses)
	}
}

func TestEC2InstanceDeclines(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"no AMI":           `instance_type = "t3.micro"`,
		"inline EBS":       "ami = \"ami-1\"\n  ebs_block_device {\n    device_name = \"/dev/sdb\"\n  }",
		"volume tags":      "ami = \"ami-1\"\n  volume_tags = { a = \"b\" }",
		"empty Name tag":   "ami = \"ami-1\"\n  tags = { Name = \"\" }",
		"unmapped setting": "ami = \"ami-1\"\n  future = true",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := awsEC2Instance.Map(cluster(t, "resource \"aws_instance\" \"a\" {\n  "+body+"\n}\n"))
			if !IsDecline(err) {
				t.Errorf("want a decline, got %v", err)
			}
		})
	}
}
