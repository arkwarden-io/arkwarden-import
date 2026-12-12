// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// parseOne parses a state of one resource, aws_s3_bucket.b, with an
// instance of the given attributes and sensitive_attributes (JSON), and
// returns that instance.
func parseOne(t *testing.T, attributes, sensitive string) Instance {
	t.Helper()
	state := fmt.Sprintf(`{"version": 4, "resources": [{"mode": "managed", "type": "aws_s3_bucket", "name": "b", "instances": [{"attributes": %s, "sensitive_attributes": %s}]}]}`, attributes, sensitive)
	doc, err := Parse([]byte(state), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Instances) != 1 {
		t.Fatalf("got %d instances, want 1", len(doc.Instances))
	}
	return doc.Instances[0]
}

func TestSensitiveTagKeys(t *testing.T) {
	t.Parallel()
	const attrs = `{"id": "b", "tags": {"a": "1", "b": "2"}, "tags_all": {"a": "1", "b": "2", "c": "3"}}`
	key := func(attr, k string) string {
		return fmt.Sprintf(`[{"type": "get_attr", "value": %q}, {"type": "index", "value": {"value": %q, "type": "string"}}]`, attr, k)
	}
	whole := func(attr string) string {
		return fmt.Sprintf(`[{"type": "get_attr", "value": %q}]`, attr)
	}
	tests := []struct {
		name      string
		attrs     string
		sensitive string
		want      []string
	}{
		{"none marked", attrs, `[]`, nil},
		{"absent", attrs, `null`, nil},
		{"index step on tags", attrs, `[` + key("tags", "a") + `]`, []string{"a"}},
		{"index step on tags_all", attrs, `[` + key("tags_all", "c") + `]`, []string{"c"}},
		{"tags and tags_all, sorted and once", attrs, `[` + key("tags_all", "b") + `,` + key("tags", "b") + `,` + key("tags", "a") + `]`, []string{"a", "b"}},
		{"get_attr step for an object-typed key", attrs, `[[{"type": "get_attr", "value": "tags"}, {"type": "get_attr", "value": "b"}]]`, []string{"b"}},
		{"whole tags marks every key of Tags", attrs, `[` + whole("tags") + `]`, []string{"a", "b", "c"}},
		{"whole tags_all", attrs, `[` + whole("tags_all") + `]`, []string{"a", "b", "c"}},
		{"whole and a key together", attrs, `[` + whole("tags") + `,` + key("tags", "a") + `]`, []string{"a", "b", "c"}},
		{"key the tags lack is left out", attrs, `[` + key("tags", "zz") + `,` + key("tags", "a") + `]`, []string{"a"}},
		{"whole attribute with no tags", `{"id": "b"}`, `[` + whole("tags") + `]`, nil},
		{"labels", `{"id": "b", "labels": {"k": "v", "l": "w"}}`, `[` + key("labels", "l") + `]`, []string{"l"}},
		{"whole labels", `{"id": "b", "labels": {"k": "v", "l": "w"}}`, `[` + whole("labels") + `]`, []string{"k", "l"}},
		{"key with dots and quotes", `{"id": "b", "tags": {"a.b": "1", "c\"d": "2"}}`, `[` + key("tags", "a.b") + `,` + key("tags", `c"d`) + `]`, []string{"a.b", `c"d`}},
		{"other attribute is not a tag", attrs, `[` + whole("bucket_prefix") + `,` + key("policy", "a") + `]`, nil},
		{"similar attribute name is not a tag", attrs, `[` + key("tags_x", "a") + `,` + key("Tags", "a") + `]`, nil},
		{"number key is not a tag key", attrs, `[[{"type": "get_attr", "value": "tags"}, {"type": "index", "value": {"value": 1, "type": "number"}}]]`, nil},
		{"path that starts with an index", attrs, `[[{"type": "index", "value": {"value": "tags", "type": "string"}}]]`, nil},
		{"unknown step type", attrs, `[[{"type": "splat", "value": "tags"}]]`, nil},
		{"empty path", attrs, `[[]]`, nil},
		{"dotted string path is not a path of steps", attrs, `["tags.a"]`, nil},
		{"bad path does not hide a good one", attrs, `[[{"type": "index", "value": 3}], ` + key("tags", "a") + `, "x", null]`, []string{"a"}},
		{"not an array", attrs, `"tags"`, nil},
		{"an object", attrs, `{"type": "get_attr", "value": "tags"}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			inst := parseOne(t, tt.attrs, tt.sensitive)
			if !reflect.DeepEqual(inst.SensitiveTagKeys, tt.want) {
				t.Errorf("SensitiveTagKeys = %q, want %q", inst.SensitiveTagKeys, tt.want)
			}
			for _, k := range tt.want {
				if !inst.TagSensitive(k) {
					t.Errorf("TagSensitive(%q) = false, want true", k)
				}
			}
			if inst.TagSensitive("not-a-key") {
				t.Error(`TagSensitive("not-a-key") = true, want false`)
			}
			if len(inst.Tags) > 0 && len(tt.want) == 0 {
				for k := range inst.Tags {
					if inst.TagSensitive(k) {
						t.Errorf("TagSensitive(%q) = true, want false", k)
					}
				}
			}
		})
	}
}

// TestSensitiveTagsKeepsTags checks that marking a tag sensitive changes
// nothing else of the Document: the tags are still in Tags, and the
// instance is as it is without sensitive_attributes.
func TestSensitiveTagsKeepsTags(t *testing.T) {
	t.Parallel()
	const attrs = `{"id": "b", "tags": {"a": "1"}}`
	plain := parseOne(t, attrs, `[]`)
	marked := parseOne(t, attrs, `[[{"type": "get_attr", "value": "tags"}, {"type": "index", "value": {"value": "a", "type": "string"}}]]`)
	if !reflect.DeepEqual(marked.Tags, plain.Tags) {
		t.Errorf("Tags = %v, want %v", marked.Tags, plain.Tags)
	}
	marked.SensitiveTagKeys = nil
	if !reflect.DeepEqual(marked, plain) {
		t.Errorf("instance = %+v, want %+v", marked, plain)
	}
}

// TestSensitiveTagsFixture reads the fixture state, a real Terraform shape.
func TestSensitiveTagsFixture(t *testing.T) {
	t.Parallel()
	doc, err := Parse(fixture(t, "sensitive-tags.tfstate"), "sensitive-tags.tfstate")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, inst := range doc.Instances {
		got[inst.Address] = inst.SensitiveTagKeys
	}
	want := map[string][]string{
		"aws_s3_bucket.keyed":            {"support_pin"},
		"aws_sqs_queue.whole[0]":         {"a", "b", "c"},
		"aws_sqs_queue.whole[1]":         nil,
		"google_storage_bucket.labelled": {"owner", "token"},
		"aws_vpc.odd":                    nil,
		"aws_vpc.garbage":                nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("SensitiveTagKeys by address = %q, want %q", got, want)
	}
	// The sensitive value is still in Tags: dropping it is the caller's.
	for _, inst := range doc.Instances {
		if inst.Address == "aws_s3_bucket.keyed" && !strings.Contains(inst.Tags["support_pin"], "Hunter2") {
			t.Errorf("Tags = %v, want the support_pin tag kept", inst.Tags)
		}
	}
}
