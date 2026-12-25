// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func TestLoadIgnoreIsStrict(t *testing.T) {
	t.Parallel()
	const one = `{"provider":"AWS","account":"1","type":"aws_vpc","id":"v"}`
	for content, want := range map[string]string{
		`{"version":1,"resources":[]}`:                        "",
		`{"version":1,"resources":[` + one + `],"next":null}`: "",
		``:                             "not an ignore list",
		`{"version":2,"resources":[]}`: "version 2",
		`{"version":1}`:                "resources is missing",
		`{"version":1,"resources":[],"next":"c"}`:                                          "one page",
		`{"version":1,"resources":[],"extra":1}`:                                           "unknown field",
		`{"version":1,"resources":[]} x`:                                                   "more after",
		`{"version":1,"resources":[{"provider":"aws","account":"1","type":"t","id":"i"}]}`: "isn't one of",
		`{"version":1,"resources":[{"provider":"AWS","account":"1","type":"t"}]}`:          "required",
	} {
		path := filepath.Join(t.TempDir(), "i.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := LoadIgnore(path)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", content, err, want)
		}
	}
}

// IDs match by cloud, account and type; the case of Azure IDs doesn't count.
func TestIgnoreMatches(t *testing.T) {
	t.Parallel()
	l := &IgnoreList{entries: []Ignored{
		{Provider: "AWS", Account: "111111111111", Type: "aws_sqs_queue", ID: "Q"},
		{Provider: "Azure", Account: "ABC", Type: "azurerm_resource_group", ID: "/subscriptions/abc/resourcegroups/rg"},
		{Provider: "AWS", Account: "111111111111", Type: "aws_iam_role", ID: "arn:aws:iam::111111111111:role/r"},
	}}
	got := l.Of([]OwnedItem{
		item(region, "aws_sqs_queue", "Q", nil, nil),
		item(region, "aws_sqs_queue", "q", nil, nil),
		item(region, "aws_sns_topic", "Q", nil, nil),
		item("aws/222222222222/eu-west-2", "aws_sqs_queue", "Q", nil, nil),
		item("azure/abc/westeurope", "azurerm_resource_group", "/subscriptions/abc/resourceGroups/RG", nil, nil),
		item(global, "aws_iam_role", "r", nil, map[string]string{"arn": "arn:aws:iam::111111111111:role/r"}),
	}, []string{"/subscriptions/"})
	if want := []bool{true, false, false, false, true, true}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// What a person writes on an ignored entry to keep it out survives a
// restore: a note, or a reason of their own.
func TestRestoreKeepsAPersonsExclude(t *testing.T) {
	t.Parallel()
	for name, edit := range map[string]func(*Resource){
		"a note":           func(r *Resource) { r.Note = "never" },
		"their own reason": func(r *Resource) { r.Reason = report.ReasonIgnored + ", and we don't want it" },
		"no reason":        func(r *Resource) { r.Reason = "" },
	} {
		f := &File{Version: Version, Defaults: Defaults{Include: true}, Resources: []Resource{
			{Type: "aws_sqs_queue", ID: "q", Reason: report.ReasonIgnored},
		}}
		edit(&f.Resources[0])
		f.Refresh = Refresh{Defaults: true, Ignore: true}
		f.Merge([]Resource{{Type: "aws_sqs_queue", ID: "q", Include: true}}, nil)
		if f.Resources[0].Include {
			t.Errorf("%s: included again: %+v", name, f.Resources[0])
		}
	}
}

// Either of an entry's IDs matches, and the case of an account doesn't
// count.
func TestIgnoreMatchesEitherID(t *testing.T) {
	t.Parallel()
	const queue = "https://sqs.eu-west-2.amazonaws.com/111111111111/q"
	path := filepath.Join(t.TempDir(), "i.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"resources":[
		{"provider":"AWS","account":"111111111111","type":"aws_sqs_queue","id":"arn:aws:sqs:eu-west-2:111111111111:q","alt":"`+queue+`"},
		{"provider":"GCP","account":"My-Project","type":"google_storage_bucket","id":"b"},
		{"provider":"Azure","account":"ABC","type":"azurerm_key_vault","id":"v"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := LoadIgnore(path)
	if err != nil {
		t.Fatal(err)
	}
	got := l.Of([]OwnedItem{
		item(region, "aws_sqs_queue", queue, nil, nil),
		item("google/my-project/global", "google_storage_bucket", "b", nil, nil),
		item("azure/abc/westeurope", "azurerm_key_vault", "v", nil, nil),
	}, nil)
	if want := []bool{true, true, true}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// An ARN's region keeps its entry's other ID to that region: another has its
// own function of the name.
func TestIgnoreKeepsToTheARNsRegion(t *testing.T) {
	t.Parallel()
	l := &IgnoreList{entries: []Ignored{{Provider: "AWS", Account: "111111111111", Type: "aws_lambda_function",
		ID: "arn:aws:lambda:eu-west-1:111111111111:function:api", Alt: "api"}}}
	got := l.Of([]OwnedItem{
		item("aws/111111111111/eu-west-1", "aws_lambda_function", "api", nil, nil),
		item("aws/111111111111/eu-west-2", "aws_lambda_function", "api", nil, nil),
		item("aws/111111111111/eu-west-2", "aws_cloudwatch_log_group", "/aws/lambda/api", nil, nil),
	}, nil)
	if want := []bool{true, false, false}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
