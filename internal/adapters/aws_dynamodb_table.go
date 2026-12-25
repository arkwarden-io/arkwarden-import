// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"maps"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// awsDynamoDBTable maps a table onto
// terraform-aws-modules/dynamodb-table/aws. The module gives every table a
// Name tag equal to its name, so it declines a table without exactly that
// tag. It declines restored and imported tables and a multi-region witness.
// Autoscaling targets and a resource policy aren't members: an import
// leaves them in the root, and the call keeps autoscaling off, as the
// module's autoscaled table ignores changes to its capacity. The module
// always sets timeouts, which the provider keeps only in state.
var awsDynamoDBTable = Adapter{
	Source:  "terraform-aws-modules/dynamodb-table/aws",
	Version: "5.5.3",
	Anchor:  "aws_dynamodb_table",
	Inputs: []string{
		"attributes", "billing_mode", "deletion_protection_enabled", "global_secondary_indexes", "hash_key",
		"local_secondary_indexes", "name", "on_demand_throughput", "point_in_time_recovery_enabled",
		"point_in_time_recovery_period_in_days", "range_key", "read_capacity", "replica_regions",
		"server_side_encryption_enabled", "server_side_encryption_kms_key_arn", "stream_enabled",
		"stream_view_type", "table_class", "tags", "ttl_attribute_name", "ttl_enabled", "warm_throughput",
		"write_capacity",
	},
	Outputs: []string{"dynamodb_table_arn", "dynamodb_table_id", "dynamodb_table_stream_arn", "dynamodb_table_stream_label"},
	Targets: []string{"aws_dynamodb_table.this"},
	Map:     mapDynamoDBTable,
	// The module's variables' defaults, from its variables.tf.
	Defaults: map[string]cty.Value{
		"billing_mode":                   cty.StringVal("PAY_PER_REQUEST"),
		"point_in_time_recovery_enabled": cty.False,
		"server_side_encryption_enabled": cty.False,
		"stream_enabled":                 cty.False,
		"ttl_attribute_name":             cty.StringVal(""),
		"ttl_enabled":                    cty.False,
	},
	// The module sets these from the inputs as they are (main.tf). Its
	// tags merge the Name tag over the input, so they aren't here.
	Inverse: map[string]string{
		"aws_dynamodb_table.this.billing_mode":                "billing_mode",
		"aws_dynamodb_table.this.deletion_protection_enabled": "deletion_protection_enabled",
		"aws_dynamodb_table.this.read_capacity":               "read_capacity",
		"aws_dynamodb_table.this.stream_enabled":              "stream_enabled",
		"aws_dynamodb_table.this.stream_view_type":            "stream_view_type",
		"aws_dynamodb_table.this.table_class":                 "table_class",
		"aws_dynamodb_table.this.write_capacity":              "write_capacity",
	},
}

func mapDynamoDBTable(c Cluster) (*Call, error) {
	address := c.Anchor.Address()
	call := &Call{
		Addresses: map[string]string{address: "aws_dynamodb_table.this[0]"},
		Outputs: map[string]map[string]string{address: {
			"arn":          "dynamodb_table_arn",
			"id":           "dynamodb_table_id",
			"name":         "dynamodb_table_id", // a table's ID is its name
			"stream_arn":   "dynamodb_table_stream_arn",
			"stream_label": "dynamodb_table_stream_label",
		}},
	}
	r := Read(address, c.Anchor.Body)
	name, ok := r.Attr("name")
	if !ok {
		return nil, Declinef("%s has no name", address)
	}
	call.Set("name", name)
	// The module's default is on demand, the provider's is provisioned.
	billing, ok := r.Attr("billing_mode")
	if !ok {
		billing = hclwrite.TokensForValue(cty.StringVal("PROVISIONED"))
	}
	call.Set("billing_mode", billing)
	if err := r.Require(call, Pair{"hash_key", "hash_key"}); err != nil {
		return nil, err
	}
	for _, arg := range []string{
		"range_key", "read_capacity", "write_capacity", "table_class", "deletion_protection_enabled",
		"stream_enabled", "stream_view_type",
	} {
		r.CopyAs(call, Pair{arg, arg})
	}

	var attributes []hclwrite.Tokens
	for _, a := range r.Blocks("attribute") {
		var o Object
		o.Copy(a, "name", "type")
		attributes = append(attributes, o.Tokens())
	}
	setList(call, "attributes", attributes)
	if err := dynamoDBIndexes(call, r); err != nil {
		return nil, err
	}
	var replicas []hclwrite.Tokens
	for _, replica := range r.Blocks("replica") {
		var o Object
		o.Copy(replica, "region_name", "kms_key_arn", "propagate_tags", "point_in_time_recovery", "deletion_protection_enabled", "consistency_mode")
		replicas = append(replicas, o.Tokens())
	}
	setList(call, "replica_regions", replicas)
	for _, single := range []struct {
		block string
		pairs []Pair
	}{
		{"ttl", []Pair{{"enabled", "ttl_enabled"}, {"attribute_name", "ttl_attribute_name"}}},
		{"point_in_time_recovery", []Pair{{"enabled", "point_in_time_recovery_enabled"}, {"recovery_period_in_days", "point_in_time_recovery_period_in_days"}}},
		{"server_side_encryption", []Pair{{"enabled", "server_side_encryption_enabled"}, {"kms_key_arn", "server_side_encryption_kms_key_arn"}}},
	} {
		block, err := r.Block(single.block)
		if err != nil {
			return nil, err
		}
		if block != nil {
			block.CopyAs(call, single.pairs...)
		}
	}
	for _, throughput := range []struct {
		block string
		args  []string
	}{
		{"on_demand_throughput", []string{"max_read_request_units", "max_write_request_units"}},
		{"warm_throughput", []string{"read_units_per_second", "write_units_per_second"}},
	} {
		block, err := r.Block(throughput.block)
		if err != nil {
			return nil, err
		}
		if block != nil {
			var o Object
			o.Copy(block, throughput.args...)
			call.Set(throughput.block, o.Tokens())
		}
	}

	if err := dynamoDBTags(call, r, name); err != nil {
		return nil, err
	}
	return call, r.Done()
}

// dynamoDBIndexes maps the table's secondary indexes. The module writes a
// global index's keys as key_schema blocks, from its hash_key and
// range_key.
func dynamoDBIndexes(call *Call, r *Reader) error {
	var local []hclwrite.Tokens
	for _, index := range r.Blocks("local_secondary_index") {
		var o Object
		o.Copy(index, "name", "range_key", "projection_type", "non_key_attributes")
		local = append(local, o.Tokens())
	}
	setList(call, "local_secondary_indexes", local)

	var global []hclwrite.Tokens
	for _, index := range r.Blocks("global_secondary_index") {
		var o Object
		o.Copy(index, "name", "projection_type", "non_key_attributes", "read_capacity", "write_capacity")
		if err := dynamoDBIndexKeys(&o, index); err != nil {
			return err
		}
		for _, throughput := range []struct {
			block string
			args  []string
		}{
			{"on_demand_throughput", []string{"max_read_request_units", "max_write_request_units"}},
			{"warm_throughput", []string{"read_units_per_second", "write_units_per_second"}},
		} {
			block, err := index.Block(throughput.block)
			if err != nil {
				return err
			}
			if block != nil {
				var inner Object
				inner.Copy(block, throughput.args...)
				o.Set(throughput.block, inner.Tokens())
			}
		}
		global = append(global, o.Tokens())
	}
	setList(call, "global_secondary_indexes", global)
	return nil
}

// dynamoDBIndexKeys sets an index's hash_key and range_key, from its
// arguments or its key_schema blocks: the module takes one of each.
func dynamoDBIndexKeys(o *Object, index *Reader) error {
	o.Copy(index, "hash_key", "range_key")
	schema := index.Blocks("key_schema")
	if len(schema) == 0 {
		return nil
	}
	if !o.hasAny("hash_key", "range_key") {
		seen := map[string]bool{}
		for _, key := range schema {
			attribute, hasAttribute := key.Attr("attribute_name")
			keyType, ok := key.Attr("key_type")
			kind, literal := literalString(keyType)
			if !hasAttribute || !ok || !literal || seen[kind] || (kind != "HASH" && kind != "RANGE") {
				return Declinef("the module takes one hash key and one range key for %s", index.path)
			}
			seen[kind] = true
			if kind == "HASH" {
				o.Set("hash_key", attribute)
			} else {
				o.Set("range_key", attribute)
			}
		}
		return nil
	}
	return Declinef("%s sets both hash_key and key_schema", index.path)
}

// dynamoDBTags passes the table's tags but its Name tag, which the module
// sets to the table's name, and declines a table with any other.
func dynamoDBTags(call *Call, r *Reader, name hclwrite.Tokens) error {
	tags, err := readRuleTags(r, r.path)
	if err != nil {
		return err
	}
	tableName, ok := literalString(name)
	if got, has := tags.values["Name"]; !ok || !has || got != tableName {
		return Declinef("%s has no Name tag equal to its name, which the module sets", r.path)
	}
	own := maps.Clone(tags.values)
	delete(own, "Name")
	switch {
	case tags.base != nil && len(own) > 0:
		call.Set("tags", hclwrite.TokensForFunctionCall("merge", tags.base, hclwrite.TokensForValue(stringMap(own))))
	case tags.base != nil:
		call.Set("tags", tags.base)
	case len(own) > 0:
		call.Set("tags", hclwrite.TokensForValue(stringMap(own)))
	}
	return nil
}

// setList sets name to the list of items, if there are any.
func setList(call *Call, name string, items []hclwrite.Tokens) {
	if len(items) > 0 {
		call.Set(name, hclwrite.TokensForTuple(items))
	}
}
