// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An import block of a resource deleted in the cloud would fail the plan of
// the code, as there is nothing to import, so the copy drift plans drops it,
// and keeps every other block.
func TestDropImportsOfDeleted(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("imports.tf", `import {
  to = aws_sqs_queue.gone
  id = "gone"
}

import {
  to = aws_sqs_queue.kept
  id = "kept"
}

import {
  to = aws_sqs_queue.counted[0]
  id = "counted"
}

import {
  for_each = var.import_ids
  to       = aws_sns_topic.each[each.key]
  id       = each.value
}

import {
  to = module.bucket.aws_s3_bucket.this
  id = "bucket"
}
`)
	main := `module "queues" {
  source     = "./modules/queues"
  import_ids = { main = "queue" }
}

module "other" {
  source     = "./modules/queues"
  import_ids = { main = "other" }
}
`
	write("main.tf", main)
	if err := os.Mkdir(filepath.Join(dir, "modules"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "modules", "queues"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join("modules", "queues", "imports.tf"), "import {\n  for_each = { for k, v in var.import_ids : k => v if k == \"main\" }\n  to       = aws_sqs_queue.main\n  id       = each.value\n}\n")

	deleted := []string{"aws_sqs_queue.gone", "aws_sqs_queue.counted[0]", `aws_sns_topic.each["a"]`, "module.bucket.aws_s3_bucket.this", "module.queues.aws_sqs_queue.main"}
	if err := dropImportsOf(dir, deleted); err != nil {
		t.Fatal(err)
	}
	imports := readFile(t, dir, "imports.tf")
	if !strings.Contains(imports, "aws_sqs_queue.kept") {
		t.Errorf("the block of a resource that is still there is gone:\n%s", imports)
	}
	for _, gone := range []string{"aws_sqs_queue.gone", "counted", "aws_sns_topic", "module.bucket"} {
		if strings.Contains(imports, gone) {
			t.Errorf("the block of %s is still there:\n%s", gone, imports)
		}
	}
	calls := readFile(t, dir, "main.tf")
	if strings.Contains(calls, `"queue"`) || !strings.Contains(calls, `"other"`) {
		t.Errorf("only the call of the deleted resource loses its import_ids:\n%s", calls)
	}
}
