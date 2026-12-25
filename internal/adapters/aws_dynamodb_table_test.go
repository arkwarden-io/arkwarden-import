// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"strings"
	"testing"
)

func TestDynamoDBTableMapsIndexesAndSettings(t *testing.T) {
	t.Parallel()
	call, err := awsDynamoDBTable.Map(cluster(t, `resource "aws_dynamodb_table" "orders" {
  billing_mode   = "PROVISIONED"
  hash_key       = "id"
  range_key      = "at"
  name           = "orders"
  read_capacity  = 5
  write_capacity = 5
  tags           = merge(local.tags, { Name = "orders", team = "a" })
  attribute {
    name = "id"
    type = "S"
  }
  global_secondary_index {
    name            = "by-customer"
    projection_type = "ALL"
    read_capacity   = 1
    write_capacity  = 1
    key_schema {
      attribute_name = "customer"
      key_type       = "HASH"
    }
    key_schema {
      attribute_name = "at"
      key_type       = "RANGE"
    }
  }
  local_secondary_index {
    name            = "by-total"
    range_key       = "total"
    projection_type = "KEYS_ONLY"
  }
  replica {
    region_name = "eu-west-1"
  }
  ttl {
    attribute_name = "expires_at"
    enabled        = true
  }
}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, awsDynamoDBTable, call)
	for _, want := range []string{
		`billing_mode = "PROVISIONED"`, `range_key = "at"`, `tags = merge(local.tags, { team = "a" })`,
		`attributes = [{ name = "id" type = "S" }]`,
		`hash_key = "customer"`, `range_key = "at" }]`,
		`local_secondary_indexes = [{ name = "by-total" range_key = "total" projection_type = "KEYS_ONLY" }]`,
		`replica_regions = [{ region_name = "eu-west-1" }]`, "ttl_enabled = true", `ttl_attribute_name = "expires_at"`,
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	if call.Outputs["aws_dynamodb_table.orders"]["name"] != "dynamodb_table_id" {
		t.Errorf("outputs: %v", call.Outputs)
	}
}

// The module's default is on demand: a provisioned table says so, and an
// on-demand one doesn't.
func TestDynamoDBTableLeavesOutModuleDefaults(t *testing.T) {
	t.Parallel()
	call, err := awsDynamoDBTable.Map(cluster(t, `resource "aws_dynamodb_table" "t" {
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "id"
  name         = "t"
  tags         = { Name = "t" }
}
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := called(t, awsDynamoDBTable, call); strings.Contains(got, "billing_mode") || strings.Contains(got, "tags") {
		t.Errorf("call sets a module default:\n%s", got)
	}
}

func TestDynamoDBTableDeclines(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]string{
		"no Name tag": `resource "aws_dynamodb_table" "t" {
  name     = "t"
  hash_key = "id"
}
`,
		"other Name tag": `resource "aws_dynamodb_table" "t" {
  name     = "t"
  hash_key = "id"
  tags     = { Name = "u" }
}
`,
		"restored table": `resource "aws_dynamodb_table" "t" {
  name                = "t"
  hash_key            = "id"
  tags                = { Name = "t" }
  restore_source_name = "u"
}
`,
		"two range keys": `resource "aws_dynamodb_table" "t" {
  name     = "t"
  hash_key = "id"
  tags     = { Name = "t" }
  global_secondary_index {
    name = "i"
    key_schema {
      attribute_name = "a"
      key_type       = "HASH"
    }
    key_schema {
      attribute_name = "b"
      key_type       = "RANGE"
    }
    key_schema {
      attribute_name = "c"
      key_type       = "RANGE"
    }
  }
}
`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := awsDynamoDBTable.Map(cluster(t, src))
			if !IsDecline(err) {
				t.Errorf("want a decline, got %v", err)
			}
		})
	}
}
