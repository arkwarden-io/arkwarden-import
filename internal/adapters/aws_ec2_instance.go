// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"maps"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// awsEC2Instance maps an instance onto
// terraform-aws-modules/ec2-instance/aws. The call creates no security
// group, instance profile or Elastic IP, and tags no volumes through the
// instance: what the instance uses stays in the root, or in calls of their
// own. It declines what the module has no input for, such as inline EBS
// block devices, a primary network interface block and volume tags.
var awsEC2Instance = Adapter{
	Source:  "terraform-aws-modules/ec2-instance/aws",
	Version: "6.4.1",
	Anchor:  "aws_instance",
	Inputs: append([]string{
		"capacity_reservation_specification", "cpu_credits", "create_security_group", "enable_volume_tags", "enclave_options_enabled", "launch_template",
		"maintenance_options", "metadata_options", "cpu_options", "name", "private_dns_name_options",
		"root_block_device", "tags",
	}, ec2Arguments...),
	Outputs: []string{
		"arn", "availability_zone", "id", "primary_network_interface_id", "private_dns", "private_ip",
		"public_dns", "public_ip",
	},
	Targets: []string{"aws_instance.this"},
	Map:     mapEC2Instance,
	// The module's variables' defaults, from its variables.tf.
	Defaults: map[string]cty.Value{
		"vpc_security_group_ids": cty.ListValEmpty(cty.String),
	},
	// The module sets these from the inputs as they are (main.tf).
	Inverse: map[string]string{
		"aws_instance.this.disable_api_stop":        "disable_api_stop",
		"aws_instance.this.disable_api_termination": "disable_api_termination",
		"aws_instance.this.iam_instance_profile":    "iam_instance_profile",
		"aws_instance.this.instance_type":           "instance_type",
		"aws_instance.this.monitoring":              "monitoring",
		"aws_instance.this.vpc_security_group_ids":  "vpc_security_group_ids",
	},
}

// ec2Arguments are the instance's arguments the module takes under the same
// names.
var ec2Arguments = []string{
	"ami", "associate_public_ip_address", "availability_zone", "disable_api_stop", "disable_api_termination",
	"ebs_optimized", "enable_primary_ipv6", "force_destroy", "get_password_data", "hibernation", "host_id",
	"host_resource_group_arn", "iam_instance_profile", "instance_initiated_shutdown_behavior", "instance_type",
	"ipv6_address_count", "ipv6_addresses", "key_name", "monitoring", "placement_group", "placement_group_id",
	"placement_partition_number", "private_ip", "secondary_private_ips", "source_dest_check", "subnet_id",
	"tenancy", "user_data", "user_data_base64", "user_data_replace_on_change", "vpc_security_group_ids",
}

func mapEC2Instance(c Cluster) (*Call, error) {
	address := c.Anchor.Address()
	call := &Call{
		Addresses: map[string]string{address: "aws_instance.this[0]"},
		Outputs: map[string]map[string]string{address: {
			"arn":                          "arn",
			"availability_zone":            "availability_zone",
			"id":                           "id",
			"primary_network_interface_id": "primary_network_interface_id",
			"private_dns":                  "private_dns",
			"private_ip":                   "private_ip",
			"public_dns":                   "public_dns",
			"public_ip":                    "public_ip",
		}},
	}
	r := Read(address, c.Anchor.Body)
	// Without an AMI the module takes the newest from SSM.
	if err := r.Require(&Object{}, Pair{"ami", "ami"}); err != nil {
		return nil, err
	}
	tags, err := readRuleTags(r, address)
	if err != nil {
		return nil, err
	}
	own := maps.Clone(tags.values)
	if name, ok := own["Name"]; ok {
		if name == "" {
			return nil, Declinef("%s has an empty Name tag, which the module leaves out", address)
		}
		call.Set("name", hclwrite.TokensForValue(cty.StringVal(name)))
		delete(own, "Name")
	}
	for _, arg := range ec2Arguments {
		r.CopyAs(call, Pair{arg, arg})
	}
	// The module makes a security group, and tags the volumes, unless told
	// not to.
	call.Set("create_security_group", hclwrite.TokensForValue(cty.False))
	call.Set("enable_volume_tags", hclwrite.TokensForValue(cty.False))
	switch {
	case tags.base != nil && len(own) > 0:
		call.Set("tags", hclwrite.TokensForFunctionCall("merge", tags.base, hclwrite.TokensForValue(stringMap(own))))
	case tags.base != nil:
		call.Set("tags", tags.base)
	case len(own) > 0:
		call.Set("tags", hclwrite.TokensForValue(stringMap(own)))
	}
	if err := ec2Blocks(call, r); err != nil {
		return nil, err
	}
	return call, r.Done()
}

// ec2Blocks maps the instance's nested blocks onto the module's objects.
func ec2Blocks(call *Call, r *Reader) error {
	for _, b := range []struct {
		block string
		args  []string
	}{
		{"cpu_options", []string{"amd_sev_snp", "core_count", "nested_virtualization", "threads_per_core"}},
		{"launch_template", []string{"id", "name", "version"}},
		{"maintenance_options", []string{"auto_recovery"}},
		{"metadata_options", []string{"http_endpoint", "http_protocol_ipv6", "http_put_response_hop_limit", "http_tokens", "instance_metadata_tags"}},
		{"private_dns_name_options", []string{"enable_resource_name_dns_a_record", "enable_resource_name_dns_aaaa_record", "hostname_type"}},
	} {
		block, err := r.Block(b.block)
		if err != nil {
			return err
		}
		if block != nil {
			call.Set(b.block, copyObject(block, b.args...))
		}
	}
	if err := ec2CapacityReservation(call, r); err != nil {
		return err
	}
	credits, err := r.Block("credit_specification")
	if err != nil {
		return err
	}
	if credits != nil {
		credits.CopyAs(call, Pair{"cpu_credits", "cpu_credits"})
	}
	enclave, err := r.Block("enclave_options")
	if err != nil {
		return err
	}
	if enclave != nil {
		enclave.CopyAs(call, Pair{"enabled", "enclave_options_enabled"})
	}
	root, err := r.Block("root_block_device")
	if err != nil {
		return err
	}
	if root != nil {
		var o Object
		o.Copy(root, "delete_on_termination", "encrypted", "iops", "kms_key_id", "tags", "throughput")
		for _, p := range []Pair{{"volume_size", "size"}, {"volume_type", "type"}} {
			root.CopyAs(&o, p)
		}
		call.Set("root_block_device", o.Tokens())
	}
	return nil
}

// ec2CapacityReservation maps the instance's capacity reservation and the
// reservation it targets.
func ec2CapacityReservation(call *Call, r *Reader) error {
	reservation, err := r.Block("capacity_reservation_specification")
	if err != nil || reservation == nil {
		return err
	}
	var o Object
	o.Copy(reservation, "capacity_reservation_preference")
	target, err := reservation.Block("capacity_reservation_target")
	if err != nil {
		return err
	}
	if target != nil {
		o.Set("capacity_reservation_target", copyObject(target, "capacity_reservation_id", "capacity_reservation_resource_group_arn"))
	}
	call.Set("capacity_reservation_specification", o.Tokens())
	return nil
}

// copyObject returns an object of the block's arguments that are set.
func copyObject(r *Reader, names ...string) hclwrite.Tokens {
	var o Object
	o.Copy(r, names...)
	return o.Tokens()
}
