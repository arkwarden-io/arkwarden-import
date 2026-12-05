// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package hclfile

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// moduleImportsRoot writes a root that calls one module twice, which
// imports its own resources, and returns its directory.
func moduleImportsRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	module := filepath.Join(dir, "modules", "queue")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(module, "imports.tf"): `import {
  to = aws_sqs_queue.this
  id = var.import_ids["this"]
}

import {
  to = aws_sqs_queue_policy.policy
  id = var.import_ids["policy"]
}
`,
		filepath.Join(dir, "generated.tf"): `module "jobs" {
  source = "./modules/queue"
  import_ids = {
    this   = "https://sqs/jobs"
    policy = "https://sqs/jobs"
  }
}

module "mail" {
  source = "./modules/queue"
  import_ids = {
    this   = "https://sqs/mail"
    "policy" = "https://sqs/mail"
  }
}

module "plain" {
  source = "./modules/queue"
}

module "registry" {
  source     = "terraform-aws-modules/sqs/aws"
  import_ids = { this = "ignored" }
}
`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestModuleImports(t *testing.T) {
	t.Parallel()
	dir := moduleImportsRoot(t)
	files, err := ConfigFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := ModuleImports(dir, files)
	want := []ModuleImport{
		{Address: "module.jobs.aws_sqs_queue.this", Call: "jobs", Key: "this", ID: "https://sqs/jobs"},
		{Address: "module.jobs.aws_sqs_queue_policy.policy", Call: "jobs", Key: "policy", ID: "https://sqs/jobs"},
		{Address: "module.mail.aws_sqs_queue.this", Call: "mail", Key: "this", ID: "https://sqs/mail"},
		{Address: "module.mail.aws_sqs_queue_policy.policy", Call: "mail", Key: "policy", ID: "https://sqs/mail"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ModuleImports = %+v\nwant %+v", got, want)
	}
	targets := ModuleImportTargets(dir, files)
	if a := targets["aws_sqs_queue_policy\x00https://sqs/mail"]; a != "module.mail.aws_sqs_queue_policy.policy" || len(targets) != 4 {
		t.Errorf("ModuleImportTargets = %v", targets)
	}
}
