// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/pkg/secretscan"
)

func ignoreList(t *testing.T, entries ...string) string {
	t.Helper()
	var resources []string
	for _, e := range entries {
		typ, id, _ := strings.Cut(e, " ")
		resources = append(resources, `{"provider":"AWS","account":"111111111111","type":"`+typ+`","id":"`+id+`"}`)
	}
	path := filepath.Join(t.TempDir(), "ignore.json")
	content := `{"version":1,"resources":[` + strings.Join(resources, ",") + `],"next":null}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// ignoring discovers resources into path with the ignore list of entries.
func ignoring(t *testing.T, path string, ownership *selection.Ownership, entries []string, resources ...harvest.Resource) map[string]selection.Resource {
	t.Helper()
	r := NewRun()
	r.ownership = ownership
	if err := r.loadIgnore(ignoreList(t, entries...)); err != nil {
		t.Fatal(err)
	}
	return discoverRun(t, r, path, false, resources...)
}

func ignoredRole() []harvest.Resource {
	return []harvest.Resource{
		harvest.RecordBare("sec-ci", "sec-ci", "aws_iam_role", "aws"),
		harvest.Record("sec-ci/arn:aws:iam::aws:policy/X", "x", "aws_iam_role_policy_attachment", "aws", map[string]string{"role": "sec-ci"}),
		harvest.RecordBare("pay-data", "pay-data", "aws_s3_bucket", "aws"),
		harvest.RecordBare("pay-data", "pay-data", "aws_s3_bucket_versioning", "aws"),
		harvest.RecordBare("pay-q", "pay-q", "aws_sqs_queue", "aws"),
	}
}

// discover writes the reason on what the list names and its parts, and
// decides them again once restored, keeping what a person decided.
func TestIgnoreInDiscoverAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.yaml")
	resources := ignoredRole()
	discoverShop(t, path, nil, false, resources...)
	editEntry(t, path, "aws_sqs_queue pay-q", func(_ *selection.File, e *selection.Resource) { e.Note = "keep" })
	list := []string{"aws_iam_role sec-ci", "aws_s3_bucket pay-data", "aws_sqs_queue pay-q"}
	for key, got := range ignoring(t, path, nil, list, resources...) {
		if got.Include || !strings.HasPrefix(got.Reason, report.ReasonIgnored) || !got.New {
			t.Errorf("ignored %s: %+v", key, got)
		}
	}
	for key, got := range ignoring(t, path, nil, nil, resources...) {
		if !got.Include || got.Reason != "" || !got.New {
			t.Errorf("restored %s: %+v", key, got)
		}
		if key == "aws_sqs_queue pay-q" && got.Note != "keep" {
			t.Errorf("note lost: %+v", got)
		}
	}
	// A person's exclusion and include survive both.
	path = filepath.Join(t.TempDir(), "s.yaml")
	discoverShop(t, path, shopTeams(""), false, resources...)
	editEntry(t, path, "aws_sqs_queue pay-q", func(_ *selection.File, e *selection.Resource) { e.Include = false })
	editEntry(t, path, "aws_iam_role sec-ci", func(_ *selection.File, e *selection.Resource) { e.Include, e.Reason = true, "" })
	ignoring(t, path, shopTeams(""), list, resources...)
	got := ignoring(t, path, shopTeams(""), nil, resources...)
	if e := got["aws_sqs_queue pay-q"]; e.Include || e.Reason != "" {
		t.Errorf("a person's exclusion: %+v", e)
	}
	if e := got["aws_iam_role sec-ci"]; !e.Include || e.Reason != "" || e.Team != "security" {
		t.Errorf("a person's include: %+v", e)
	}
	if e := got["aws_s3_bucket pay-data"]; !e.Include || e.Team != "payments" {
		t.Errorf("ownership's: %+v", e)
	}
}

// A part is ignored with its resource where the listing hasn't got that.
func TestIgnorePartWithoutItsResource(t *testing.T) {
	got := ignoring(t, filepath.Join(t.TempDir(), "s.yaml"), nil, []string{"aws_lambda_function fn"},
		harvest.RecordBare("/aws/lambda/fn", "fn", "aws_cloudwatch_log_group", "aws"))
	if e := got["aws_cloudwatch_log_group /aws/lambda/fn"]; e.Include || e.Reason != report.ReasonIgnored {
		t.Errorf("%+v", e)
	}
}

// An import leaves out what the list names, whatever the selection file,
// --all and --with-dependencies say, with its parts; takes it again once
// restored; and keeps what a root has.
func TestIgnoreInImport(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	selectWith := func(f *selection.File, stated map[string]string, entries ...string) ([]string, *Run) {
		t.Helper()
		r := NewRun()
		if err := r.loadIgnore(ignoreList(t, entries...)); err != nil {
			t.Fatal(err)
		}
		c := &callContext{options: Options{}, scope: "aws/111111111111/eu-west-2", importID: importIDForSelection}
		l := &callListing{listed: listed, defaults: sourcesOf(t, listed, nil), stated: stated}
		if err := r.ignoreInCall(c, l, f); err != nil {
			t.Fatal(err)
		}
		selected, _ := r.selectWithDependencies(listed, l.defaults, f, c.scope, "", importIDForSelection, &dependencyCase{})
		return selectedIDs(selected), r
	}
	entry := func(include bool, reason string) *selection.File {
		return &selection.File{Version: selection.Version, Resources: []selection.Resource{
			{Type: "aws_subnet", ID: "subnet-shop", Include: true},
			{Type: "aws_instance", ID: "i-1", Include: include, Reason: reason},
		}}
	}
	got, r := selectWith(entry(true, ""), nil, "aws_vpc vpc-shop", "aws_instance i-1")
	if want := []string{"subnet-shop"}; !reflect.DeepEqual(got, want) {
		t.Errorf("selected %v, want %v", got, want)
	}
	for _, e := range r.report.Excluded {
		if (e.ID == "vpc-shop" || e.ID == "i-1") && (e.Reason != report.ReasonIgnored || e.ManagedBy() != report.OwnerSelection) {
			t.Errorf("%+v", e)
		}
	}
	// Restored: the file's defaults decide, which here include nothing; the
	// VPC the subnet needs comes with it again.
	if got, _ = selectWith(entry(false, report.ReasonIgnored), nil); !reflect.DeepEqual(got, []string{"subnet-shop", "vpc-shop"}) {
		t.Errorf("restored by defaults false: %v", got)
	}
	f := entry(false, report.ReasonIgnored)
	f.Defaults.Include = true
	if got, _ = selectWith(f, nil); !strings.Contains(strings.Join(got, " "), "i-1") {
		t.Errorf("restored: %v", got)
	}
	// What a state of a root has stays, whatever the list or the entry says.
	got, r = selectWith(entry(false, report.ReasonIgnored), map[string]string{"aws_instance i-1": "the state x"}, "aws_instance i-1")
	if !strings.Contains(strings.Join(got, " "), "i-1") || !strings.Contains(r.report.Warnings[0], "on the ignore list") {
		t.Errorf("kept: %v %v", got, r.report.Warnings)
	}
}

// An inventory with hashed IDs gives a list of hashes.
func TestIgnoreHashedIDs(t *testing.T) {
	const key = "0123456789abcdef0123456789abcdef"
	t.Setenv(secretscan.KeyEnv, key)
	got := ignoring(t, filepath.Join(t.TempDir(), "s.yaml"), nil, []string{"aws_sqs_queue " + secretscan.HashID([]byte(key), "q")},
		harvest.RecordBare("q", "q", "aws_sqs_queue", "aws"))
	if e := got["aws_sqs_queue q"]; e.Include || e.Reason != report.ReasonIgnored {
		t.Errorf("%+v", e)
	}
}

type awsNamed struct{ scopedProvider }

func (awsNamed) Name() string { return "aws" }

// --print-accounts names each account once and lists nothing.
func TestPrintAccounts(t *testing.T) {
	var out strings.Builder
	options := Options{Mode: ModeAll, PrintAccounts: true, Format: "json", Services: []string{"good"}, Out: t.TempDir(), ListParallel: 1, Stdout: &out}
	run := NewRun()
	call := func() Call {
		return Call{Provider: awsNamed{scopedProvider{&fakeProvider{}}}, Options: options, Settings: testSettings{"eu-west-2"}}
	}
	cmd := Command{
		Options:  options,
		Provider: &knownProvider{services: options.Services},
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{call(), call()}), nil
		},
	}
	if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
		t.Fatal(err)
	}
	if out.String() != "AWS 111122223333\n" {
		t.Errorf("printed %q", out.String())
	}
	if entries, err := os.ReadDir(options.Out); err != nil || len(entries) != 0 {
		t.Errorf("wrote %v, %v", entries, err)
	}
}
