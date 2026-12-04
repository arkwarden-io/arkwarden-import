// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// policyArguments are the arguments the tests write as data sources.
var policyArguments = PolicyDocuments{DataSource: "aws_iam_policy_document", Arguments: map[string][]string{
	"aws_iam_role":         {"assume_role_policy"},
	"aws_s3_bucket_policy": {"policy"},
	"aws_sqs_queue":        {"policy"},
}}

// policyCase is a policy, written the way Terraform writes it as a
// jsonencode call, and what becomes of it.
type policyCase struct {
	name string
	// typ and argument say where it is; an aws_s3_bucket_policy's policy
	// by default.
	typ, argument string
	// policy is the object jsonencode is called with.
	policy string
	// provider is the resource's provider argument, if any.
	provider string
	// want are what data.tf has, squashed, if the policy is written as a
	// data source; why is what the note says if it isn't.
	want []string
	why  string
}

var policyCases = []policyCase{
	{
		name: "trust policy",
		typ:  "aws_iam_role", argument: "assume_role_policy",
		policy: `{
    Statement = [{
      Action = "sts:AssumeRole"
      Effect = "Allow"
      Principal = {
        Service = "ec2.amazonaws.com"
      }
    }]
    Version = "2012-10-17"
  }`,
		want: []string{
			`data "aws_iam_policy_document" "app_assume_role" {`,
			`statement { actions = ["sts:AssumeRole"] principals { type = "Service" identifiers = ["ec2.amazonaws.com"] } }`,
		},
	},
	{
		name: "statements with a Sid, a Deny, lists and conditions",
		policy: `{
    Statement = [
      {
        Action    = ["s3:PutObject", "s3:GetObject"]
        Effect    = "Allow"
        Resource  = ["arn:aws:s3:::logs", "arn:aws:s3:::logs/*"]
        Sid       = "Logs"
        Principal = { AWS = ["arn:aws:iam::111111111111:root", "arn:aws:iam::222222222222:root"] }
        Condition = {
          StringEquals = { "aws:SourceAccount" = "111111111111", "s3:x-amz-acl" = ["bucket-owner-full-control"] }
          IpAddress    = { "aws:SourceIp" = ["10.0.0.0/8", "192.168.0.0/16"] }
        }
      },
      {
        Action    = "s3:*"
        Effect    = "Deny"
        Resource  = "arn:aws:s3:::logs/*"
        Sid       = "NoPlainText"
        Principal = "*"
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      },
    ]
    Version = "2012-10-17"
  }`,
		want: []string{
			`statement { sid = "Logs" actions = [ "s3:PutObject", "s3:GetObject", ]`,
			`principals { type = "AWS" identifiers = [ "arn:aws:iam::111111111111:root", "arn:aws:iam::222222222222:root", ] }`,
			`condition { test = "StringEquals" variable = "aws:SourceAccount" values = ["111111111111"] }`,
			`condition { test = "IpAddress" variable = "aws:SourceIp" values = [ "10.0.0.0/8", "192.168.0.0/16", ] }`,
			`statement { sid = "NoPlainText" effect = "Deny" actions = ["s3:*"] resources = ["arn:aws:s3:::logs/*"] principals { type = "*" identifiers = ["*"] }`,
		},
	},
	{
		name: "the principal * and the principal AWS *",
		policy: `{
    Statement = [
      { Action = "s3:GetObject", Effect = "Allow", Principal = "*", Resource = "arn:aws:s3:::pub/*", Sid = "Everyone" },
      { Action = "s3:ListBucket", Effect = "Allow", Principal = { AWS = "*" }, Resource = "arn:aws:s3:::pub", Sid = "Anyone" },
      { Action = "s3:GetBucketAcl", Effect = "Allow", Principal = { AWS = ["*"] }, Resource = "arn:aws:s3:::pub", Sid = "AnyoneList" },
    ]
    Version = "2012-10-17"
  }`,
		want: []string{
			`principals { type = "*" identifiers = ["*"] }`,
			`sid = "Anyone" actions = ["s3:ListBucket"] resources = ["arn:aws:s3:::pub"] principals { type = "AWS" identifiers = ["*"] }`,
		},
	},
	{
		name: "NotAction, NotResource and NotPrincipal",
		policy: `{
    Statement = [{
      Effect       = "Deny"
      NotAction    = ["iam:*", "sts:*"]
      NotResource  = "arn:aws:s3:::keep"
      NotPrincipal = { AWS = "arn:aws:iam::111111111111:root" }
    }]
    Version = "2012-10-17"
  }`,
		want: []string{
			`effect = "Deny" not_actions = [ "iam:*", "sts:*", ] not_resources = ["arn:aws:s3:::keep"] not_principals { type = "AWS" identifiers = ["arn:aws:iam::111111111111:root"] }`,
		},
	},
	{
		name: "a policy variable is written as &{",
		policy: `{
    Statement = [{
      Action   = "s3:GetObject"
      Effect   = "Allow"
      Resource = ["arn:aws:s3:::home/$${aws:username}/*", "arn:aws:s3:::home"]
      Condition = { StringLike = { "s3:prefix" = ["$${aws:username}/*"] } }
    }]
    Version = "2012-10-17"
  }`,
		want: []string{
			`"arn:aws:s3:::home/&{aws:username}/*"`,
			`values = ["&{aws:username}/*"]`,
		},
	},
	{
		name: "a policy variable in an action stays a variable",
		policy: `{
    Statement = [{
      Action   = "s3:$${aws:username}"
      Effect   = "Allow"
      Resource = "arn:aws:s3:::home"
    }]
    Version = "2012-10-17"
  }`,
		want: []string{`actions = ["s3:$${aws:username}"]`},
	},
	{
		name: "the 2008 version, an Id and a statement alone",
		policy: `{
    Id = "queue-policy"
    Statement = {
      Action   = "sqs:SendMessage"
      Effect   = "Allow"
      Resource = "arn:aws:sqs:eu-west-2:111111111111:orders"
      Principal = { Service = "sns.amazonaws.com" }
    }
    Version = "2008-10-17"
  }`,
		typ: "aws_sqs_queue", argument: "policy",
		want: []string{`version = "2008-10-17"`, `policy_id = "queue-policy"`, `sqs:SendMessage`},
	},
	{
		name: "references and templates stay as written",
		policy: `{
    Statement = [{
      Action   = "s3:PutObject"
      Effect   = "Allow"
      Resource = [aws_s3_bucket.logs.arn, "${aws_s3_bucket.logs.arn}/*", "arn:aws:s3:::x/${data.aws_caller_identity.current.account_id}/*"]
      Principal = { AWS = "arn:aws:iam::${data.aws_caller_identity.current.account_id}:root" }
    }]
    Version = "2012-10-17"
  }`,
		want: []string{
			`resources = [ aws_s3_bucket.logs.arn,`,
			`"${aws_s3_bucket.logs.arn}/*"`,
			`"arn:aws:s3:::x/${data.aws_caller_identity.current.account_id}/*"`,
			`identifiers = ["arn:aws:iam::${data.aws_caller_identity.current.account_id}:root"]`,
		},
	},
	{
		name: "the resource's provider",
		typ:  "aws_iam_role", argument: "assume_role_policy",
		provider: "aws.dr",
		policy:   `{ Statement = [{ Action = "sts:AssumeRole", Effect = "Allow", Principal = { Service = "ec2.amazonaws.com" } }], Version = "2012-10-17" }`,
		want:     []string{`data "aws_iam_policy_document" "app_assume_role" { provider = aws.dr`},
	},

	// What the data source can't write as it is.
	{name: "a key it has no argument for", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*" }], Version = "2012-10-17", Extra = "x" }`, why: "the policy has a key the data source has no argument for: Extra"},
	{name: "a statement key it has no argument for", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Foo = "x" }], Version = "2012-10-17" }`, why: "statement 1: a key the data source has no argument for: Foo"},
	{name: "no Version", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*" }] }`, why: "the policy has no Version"},
	{name: "another Version", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*" }], Version = "2020-01-01" }`, why: `Version "2020-01-01" isn't one of the two`},
	{name: "no Effect", policy: `{ Statement = [{ Action = "s3:*", Resource = "*" }], Version = "2012-10-17" }`, why: "no Effect"},
	{name: "no statements", policy: `{ Statement = [], Version = "2012-10-17" }`, why: "Statement is empty"},
	{name: "an empty list", policy: `{ Statement = [{ Action = [], Effect = "Allow", Resource = "*" }], Version = "2012-10-17" }`, why: "Action is empty"},
	{name: "an empty Sid", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Sid = "" }], Version = "2012-10-17" }`, why: "Sid is empty"},
	{name: "a Sid twice", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Sid = "A" }, { Action = "s3:*", Effect = "Deny", Resource = "*", Sid = "A" }], Version = "2012-10-17" }`, why: `the Sid "A" is in another statement`},
	{name: "a principal string that isn't *", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Principal = "arn:aws:iam::1:root" }], Version = "2012-10-17" }`, why: `Principal is a string other than "*"`},
	{name: "a bool in a condition", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Condition = { Bool = { "aws:SecureTransport" = false } } }], Version = "2012-10-17" }`, why: "a value that isn't a string"},
	{name: "a number in a condition", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Condition = { NumericLessThan = { "s3:max-keys" = 10 } } }], Version = "2012-10-17" }`, why: "a value that isn't a string"},
	{name: "an &{ of its own", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "arn:aws:s3:::a&{b}" }], Version = "2012-10-17" }`, why: `has &{, which the data source writes as ${`},
	{name: "a reference where a list may be", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = aws_s3_bucket.logs.arn }], Version = "2012-10-17" }`, why: "a reference where it may be a list"},
	{name: "a statement list that isn't one", policy: `{ Statement = local.statements, Version = "2012-10-17" }`, why: "Statement isn't written out as a list of statements"},
	{name: "a key that isn't a constant", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*", Condition = { StringEquals = { (local.key) = "x" } } }], Version = "2012-10-17" }`, why: "a key that isn't a constant"},
	{name: "a template with a directive", policy: `{ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = ["arn:%{ if true }a%{ endif }"] }], Version = "2012-10-17" }`, why: "a string template the block can't carry as it is"},
}

// A policy of a resource's argument is written as a data source where the
// data source writes the same policy (see checkPolicy), and the argument
// reads it; a policy that can't be written so stays as it is, with a note
// that says why.
func TestAddPolicyDocuments(t *testing.T) {
	t.Parallel()
	for _, c := range policyCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			typ, argument, label := c.typ, c.argument, "app"
			if typ == "" {
				typ, argument, label = "aws_s3_bucket_policy", "policy", "logs"
			}
			provider := ""
			if c.provider != "" {
				provider = "\n  provider = " + c.provider
			}
			ws := memoryWorkspace(map[string]string{rootfile.GeneratedFileName: "resource \"" + typ + "\" \"" + label + "\" {" + provider + "\n  " + argument + " = jsonencode(" + c.policy + ")\n}\n"})
			notes := policyNotes{}
			edited, err := addPolicyDocuments(ws, policyArguments, Names{}, nil, notes)
			if err != nil {
				t.Fatal(err)
			}
			generated := squashed(wsFile(t, ws, rootfile.GeneratedFileName))
			if c.why != "" {
				if len(edited) > 0 || !strings.Contains(generated, "jsonencode(") {
					t.Errorf("want the policy left as it is, got %v:\n%s", edited, generated)
				}
				if got := notes[typ+"."+label+" "+argument]; !strings.Contains(got, c.why) {
					t.Errorf("note: got %q, want it to say %q", got, c.why)
				}
				return
			}
			if !edited[typ+"."+label] || len(notes) > 0 {
				t.Fatalf("want the policy written as a data source, got %v, notes %v:\n%s", edited, notes, generated)
			}
			name := label
			if argument == "assume_role_policy" || typ == "aws_sqs_queue" {
				name = label + map[bool]string{true: "_assume_role", false: "_policy"}[argument == "assume_role_policy"]
			}
			if want := argument + " = data.aws_iam_policy_document." + name + ".json"; !strings.Contains(generated, want) {
				t.Errorf("want %q in:\n%s", want, generated)
			}
			data := squashed(wsFile(t, ws, rootfile.DataFileName))
			for _, want := range c.want {
				if !strings.Contains(data, squashed(want)) {
					t.Errorf("want %q in:\n%s", want, wsFile(t, ws, rootfile.DataFileName))
				}
			}
			assertSamePolicy(t, c, ws)
		})
	}
}

// assertSamePolicy renders the data source the way the provider would
// (see providerJSON), as written in data.tf, and checks it is the policy
// the argument held, where that was constant: the policies that refer to
// values only a plan knows are checked for what they say.
func assertSamePolicy(t *testing.T, c policyCase, ws interface{ File(string) ([]byte, bool) }) {
	t.Helper()
	content, _ := ws.File(rootfile.DataFileName)
	file, diags := hclwrite.ParseConfig(content, "data.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatalf("data.tf: %s", diags)
	}
	blocks := file.Body().Blocks()
	var block *hclwrite.Block
	for _, b := range blocks {
		if b.Type() == "data" {
			block = b
		}
	}
	if block == nil {
		t.Fatal("no data source")
	}
	written, err := providerJSON(block)
	if err != nil {
		if errors.Is(err, errNotConstant) {
			return
		}
		t.Fatal(err)
	}
	original := parseOriginal(t, "jsonencode("+c.policy+")")
	original2, ok := policyOf(original)
	if !ok {
		t.Fatalf("the original isn't constant: %s", c.policy)
	}
	var got map[string]any
	roundTrip(t, written, &got)
	if !samePolicy(original2, got) {
		t.Errorf("the data source writes %v, not %v", got, original2)
	}
}

func parseOriginal(t *testing.T, src string) hclsyntax.Expression {
	t.Helper()
	expr, diags := hclsyntax.ParseExpression([]byte(src), "policy.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	return expr
}

// The policy of a resource whose type isn't one of the arguments', and an
// argument that isn't a jsonencode call, stay as they are without a note.
func TestAddPolicyDocumentsLeavesWhatItIsNotToldOf(t *testing.T) {
	t.Parallel()
	ws := memoryWorkspace(map[string]string{rootfile.GeneratedFileName: `resource "aws_ecr_lifecycle_policy" "app" {
  policy = jsonencode({ rules = [] })
}

resource "aws_s3_bucket_policy" "logs" {
  policy = data.aws_iam_policy_document.logs.json
}

resource "aws_sqs_queue" "q" {
  policy = "{}"
}
`})
	notes := policyNotes{}
	edited, err := addPolicyDocuments(ws, policyArguments, Names{}, nil, notes)
	if err != nil || len(edited) > 0 || len(notes) > 0 {
		t.Fatalf("want nothing, got %v, %v, notes %v", edited, err, notes)
	}
	if _, ok := ws.File(rootfile.DataFileName); ok {
		t.Error("want no data.tf")
	}
}

// The data sources are named after their resources, and not as the data
// sources the root has already; a resource a plan blamed is skipped, with
// a note.
func TestAddPolicyDocumentsNamesAndSkips(t *testing.T) {
	t.Parallel()
	one := `jsonencode({ Statement = [{ Action = "s3:*", Effect = "Allow", Resource = "*" }], Version = "2012-10-17" })`
	ws := memoryWorkspace(map[string]string{
		rootfile.GeneratedFileName: "resource \"aws_s3_bucket_policy\" \"logs\" {\n  policy = " + one + "\n}\n\nresource \"aws_s3_bucket_policy\" \"data\" {\n  policy = " + one + "\n}\n\nresource \"aws_sqs_queue\" \"jobs\" {\n  policy = " + one + "\n}\n",
		rootfile.DataFileName:      "data \"aws_iam_policy_document\" \"logs\" {\n  statement {\n    actions = [\"s3:Get*\"]\n  }\n}\n",
	})
	notes := policyNotes{}
	edited, err := addPolicyDocuments(ws, policyArguments, Names{"data.aws_iam_policy_document.jobs_policy": true}, map[string]int{"aws_s3_bucket_policy.data": 1}, notes)
	if err != nil {
		t.Fatal(err)
	}
	if len(edited) != 2 || !edited["aws_s3_bucket_policy.logs"] || !edited["aws_sqs_queue.jobs"] {
		t.Errorf("edited %v", edited)
	}
	generated := squashed(wsFile(t, ws, rootfile.GeneratedFileName))
	for _, want := range []string{
		`resource "aws_s3_bucket_policy" "logs" { policy = data.aws_iam_policy_document.logs_2.json }`,
		`resource "aws_sqs_queue" "jobs" { policy = data.aws_iam_policy_document.jobs_policy_2.json }`,
		`resource "aws_s3_bucket_policy" "data" { policy = jsonencode(`,
	} {
		if !strings.Contains(generated, want) {
			t.Errorf("want %q in:\n%s", want, generated)
		}
	}
	if got := notes["aws_s3_bucket_policy.data policy"]; !strings.Contains(got, "the plan changed") {
		t.Errorf("note: %q", got)
	}
}

// The data source's JSON, the way the provider writes it: sets sorted and
// a string for one element, the principal * apart from AWS *, &{ as ${,
// and what the policy says of a condition merged by test and variable.
func TestProviderJSON(t *testing.T) {
	t.Parallel()
	src := `data "aws_iam_policy_document" "x" {
  statement {
    sid       = "A"
    actions   = ["s3:PutObject", "s3:GetObject", "s3:GetObject"]
    resources = ["arn:aws:s3:::b/&{aws:username}/*"]
    principals {
      type        = "*"
      identifiers = ["*"]
    }
    condition {
      test     = "StringEquals"
      variable = "s3:prefix"
      values   = ["a"]
    }
    condition {
      test     = "StringEquals"
      variable = "s3:prefix"
      values   = ["b"]
    }
  }
  statement {
    effect    = "Deny"
    not_actions = ["s3:Get*"]
    principals {
      type        = "AWS"
      identifiers = ["*"]
    }
  }
}
`
	f, diags := hclwrite.ParseConfig([]byte(src), "x.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	got, err := providerJSON(f.Body().Blocks()[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	roundTrip(t, got, &doc)
	statements := doc["Statement"].([]any)
	first, second := statements[0].(map[string]any), statements[1].(map[string]any)
	check := func(name string, got, want any) {
		t.Helper()
		if !samePolicyValue(got, want) {
			t.Errorf("%s: got %#v, want %#v", name, got, want)
		}
	}
	check("version", doc["Version"], "2012-10-17")
	check("actions", first["Action"], []any{"s3:PutObject", "s3:GetObject"})
	check("resources", first["Resource"], "arn:aws:s3:::b/${aws:username}/*")
	check("principal", first["Principal"], "*")
	check("condition", first["Condition"], map[string]any{"StringEquals": map[string]any{"s3:prefix": []any{"a", "b"}}})
	check("principal AWS", second["Principal"], map[string]any{"AWS": "*"})
	check("not actions", second["NotAction"], "s3:Get*")
}

// roundTrip converts in to out through JSON, as the policies the provider
// and the cloud write are read.
func roundTrip(t *testing.T, in, out any) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
}

func samePolicyValue(got, want any) bool {
	return reflect.DeepEqual(got, want)
}

const policyGenerated = `resource "aws_s3_bucket_policy" "logs" {
  bucket = "logs"
  policy = jsonencode({
    Statement = [{
      Action    = "s3:GetObject"
      Effect    = "Allow"
      Principal = "*"
      Resource  = "arn:aws:s3:::logs/*"
    }]
    Version = "2012-10-17"
  })
}
`

var policyImported = map[string]map[string]any{"aws_s3_bucket_policy.logs": {"id": "logs", "bucket": "logs"}}

// With Options.PolicyDocuments, the root's policies become data sources
// once the plan stays as it was.
func TestPostProcessWritesPolicyDocuments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeConfig(t, dir, rootfile.GeneratedFileName, policyGenerated)
	tf := &fakeTerraform{dir: dir, shown: plannedImports(policyImported)}

	_, warnings, err := postProcess(context.Background(), tf, dir, run.Generating(Options{PolicyDocuments: &policyArguments}), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dir, rootfile.GeneratedFileName); !strings.Contains(got, "policy = data.aws_iam_policy_document.logs.json") || strings.Contains(got, "jsonencode") {
		t.Errorf("no data source read:\n%s", got)
	}
	if got := readFile(t, dir, rootfile.DataFileName); !strings.Contains(got, `data "aws_iam_policy_document" "logs"`) {
		t.Errorf("no data source:\n%s", got)
	}
	if len(warnings) > 0 {
		t.Errorf("warnings %v", warnings)
	}
}

// Without it, they stay as Terraform wrote them, and a plan that changes
// with the data sources undoes them, with a note.
func TestPostProcessUndoesPolicyDocumentsThatChangeThePlan(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string]Options{"off": {}, "on": {PolicyDocuments: &policyArguments}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeConfig(t, dir, rootfile.GeneratedFileName, policyGenerated)
			changed := fakePlan{summary: tfrun.ChangeSummary{Change: 1}}
			tf := &fakeTerraform{dir: dir, shown: plannedImports(policyImported), plans: []fakePlan{{}, changed, changed, changed, changed}}

			_, warnings, err := postProcess(context.Background(), tf, dir, run.Generating(opts), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, dir, rootfile.GeneratedFileName); got != policyGenerated && squashed(got) != squashed(policyGenerated) {
				t.Errorf("the policy changed:\n%s", got)
			}
			if name == "off" && len(warnings) > 0 {
				t.Errorf("warnings %v", warnings)
			}
			if name == "on" && (len(warnings) != 1 || !strings.Contains(warnings[0], "the plan changed with the data sources")) {
				t.Errorf("warnings %v", warnings)
			}
		})
	}
}

// providerOutputs are what the data source writes for the cases above, as
// terraform-provider-aws 6.70.0 wrote them in a plan (terraform apply of a
// root of the data sources alone, no cloud needed). providerJSON, which
// stands for the provider in the checks, must write the same: where the
// provider changes how it writes a policy, this file is what to refresh.
//
//go:embed testdata/policydoc_provider.json
var providerOutputs []byte

func TestProviderJSONIsTheProviders(t *testing.T) {
	t.Parallel()
	var want map[string]map[string]any
	if err := json.Unmarshal(providerOutputs, &want); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, c := range policyCases {
		wantJSON, ok := want[c.name]
		if !ok {
			continue
		}
		checked++
		typ, argument, label := c.typ, c.argument, "app"
		if typ == "" {
			typ, argument, label = "aws_s3_bucket_policy", "policy", "logs"
		}
		ws := memoryWorkspace(map[string]string{rootfile.GeneratedFileName: "resource \"" + typ + "\" \"" + label + "\" {\n  " + argument + " = jsonencode(" + c.policy + ")\n}\n"})
		if edited, err := addPolicyDocuments(ws, policyArguments, Names{}, nil, policyNotes{}); err != nil || len(edited) == 0 {
			t.Fatalf("%s: %v, %v", c.name, edited, err)
		}
		content, _ := ws.File(rootfile.DataFileName)
		file, diags := hclwrite.ParseConfig(content, "data.tf", hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		var got map[string]any
		written, err := providerJSON(file.Body().Blocks()[0])
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		roundTrip(t, written, &got)
		if !reflect.DeepEqual(got, wantJSON) {
			t.Errorf("%s: providerJSON wrote\n%v\nthe provider wrote\n%v", c.name, got, wantJSON)
		}
	}
	if checked != len(want) {
		t.Errorf("checked %d of the provider's %d outputs", checked, len(want))
	}
}
