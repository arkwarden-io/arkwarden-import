// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"encoding/json"
	"reflect"
	"testing"
)

// An instance of a type whose state id isn't how it is imported keeps the
// attributes that name it, and an instance of any other type, or an
// attribute of another, keeps none.
func TestParseKeepsOnlyTheJoinAttributes(t *testing.T) {
	t.Parallel()
	doc, err := Parse([]byte(`{"version": 4, "resources": [
	  {"mode": "managed", "type": "aws_lambda_permission", "name": "a", "instances": [{"attributes": {"id": "AllowS3", "function_name": "fn", "statement_id": "AllowS3", "principal": "s3.amazonaws.com", "source_arn": "arn:aws:s3:::b"}}]},
	  {"mode": "managed", "type": "aws_lambda_function", "name": "b", "instances": [{"attributes": {"id": "fn", "function_name": "fn"}}]},
	  {"mode": "managed", "type": "aws_wafv2_web_acl", "name": "c", "instances": [{"attributes": {"id": "i1", "name": "n1", "scope": "REGIONAL", "description": "d"}}]},
	  {"mode": "managed", "type": "aws_api_gateway_method", "name": "d", "instances": [{"attributes": {"id": "agm-a-r-GET", "rest_api_id": 7, "resource_id": "r", "http_method": "GET"}}]}
	]}`), "state")
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{
		{"function_name": "fn", "statement_id": "AllowS3"},
		nil,
		{"name": "n1", "scope": "REGIONAL"},
		{"resource_id": "r", "http_method": "GET"}, // a rest_api_id that isn't a string is read as absent
	}
	for i, inst := range doc.Instances {
		if !reflect.DeepEqual(inst.Attributes, want[i]) {
			t.Errorf("%s: attributes %v, want %v", inst.Type, inst.Attributes, want[i])
		}
	}
}

// Every attribute JoinAttributes names is one the reader has a field for.
func TestEveryJoinAttributeIsRead(t *testing.T) {
	t.Parallel()
	var fields joinFields
	var azure azureAttributes
	doc := map[string]any{}
	for _, names := range joinAttributes {
		for _, name := range names {
			doc[name] = "v"
		}
	}
	// A list in state (see joinAttributes).
	doc["groups"] = []string{"v"}
	content, _ := json.Marshal(doc)
	if err := json.Unmarshal(content, &fields); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &azure); err != nil {
		t.Fatal(err)
	}
	for typ, names := range joinAttributes {
		for _, name := range names {
			if fields.get(name, azure) != "v" {
				t.Errorf("%s: %q is not read", typ, name)
			}
		}
	}
}
