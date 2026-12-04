// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"errors"
	"slices"
	"testing"
)

// Roots finish in whatever order the runs of parallel accounts do, and
// listings come back in any order: the report reads the same, in
// report.json and report.md, byte for byte, from every order.
func TestReportIsTheSameFromEveryOrder(t *testing.T) {
	t.Parallel()
	directories := []Directory{
		{Path: "aws/111111111111/us-east-1", Scope: "aws/111111111111/us-east-1", Imported: []Resource{
			{Address: "aws_sqs_queue.orders", ID: "https://sqs/1/orders"},
			{Address: "aws_sqs_queue.jobs", ID: "https://sqs/1/jobs"},
			{Address: "aws_sns_topic.alerts", ID: "arn:aws:sns:us-east-1:1:alerts"},
		}, LeftOut: []LeftOut{
			{Address: "aws_lb.web", ID: "arn:lb", Errors: []string{"b", "a"}},
			{Address: "aws_lb.api", ID: "arn:lb2", Errors: []string{"c"}},
		}},
		{Path: "aws/222222222222/eu-west-2", Scope: "aws/222222222222/eu-west-2", Imported: []Resource{
			{Address: "aws_vpc.main", ID: "vpc-1"},
			{Address: "aws_subnet.a", ID: "subnet-1"},
		}},
		{Path: "aws/333333333333/eu-west-2", Scope: "aws/333333333333/eu-west-2", Error: "terraform init: no network"},
	}
	excluded := []Excluded{
		{Type: "aws_vpc", ID: "vpc-default", Reason: "the default VPC"},
		{Type: "aws_iam_role", ID: "AWSServiceRoleForX", Reason: "created by AWS"},
		{Type: "aws_iam_role", ID: "AWSServiceRoleForA", Reason: "created by AWS"},
	}
	failures := []string{"service s3: denied", "service ec2: denied", "service iam: denied"}
	discovered := map[string]int{"aws_sqs_queue": 2, "aws_sns_topic": 1, "aws_lb": 2, "aws_vpc": 2, "aws_subnet": 1, "aws_iam_role": 2}

	render := func(order []int) (string, string) {
		r := &Report{Tool: Component{Name: "arkwarden-import", Version: "v0.1.0"}, Engine: Component{Name: "terraform", Version: "1.16.5"}}
		for _, i := range order {
			d := directories[i%len(directories)]
			d.Imported = slices.Clone(d.Imported)
			if slices.Index(order, i)%2 == 1 {
				slices.Reverse(d.Imported)
			}
			if d.Error != "" {
				r.AddFailedDirectory(d.Path, d.Scope, errors.New(d.Error))
				continue
			}
			r.Directories = append(r.Directories, d)
		}
		for _, i := range order {
			r.Excluded = append(r.Excluded, excluded[i%len(excluded)])
			r.AddFailure(errors.New(failures[i%len(failures)]))
		}
		r.Finish(discovered, nil, true)
		var out bytes.Buffer
		if err := r.WriteJSON(&out); err != nil {
			t.Fatal(err)
		}
		return out.String(), r.Markdown()
	}

	wantJSON, wantMarkdown := render([]int{0, 1, 2})
	for _, order := range [][]int{{2, 1, 0}, {1, 2, 0}, {0, 2, 1}, {2, 0, 1}, {1, 0, 2}} {
		gotJSON, gotMarkdown := render(order)
		if gotJSON != wantJSON {
			t.Errorf("order %v: report.json differs:\n%s\nwant:\n%s", order, gotJSON, wantJSON)
		}
		if gotMarkdown != wantMarkdown {
			t.Errorf("order %v: report.md differs:\n%s\nwant:\n%s", order, gotMarkdown, wantMarkdown)
		}
	}
}
