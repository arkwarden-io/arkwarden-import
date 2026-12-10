// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"path/filepath"
	"strings"
	"testing"
)

// The commands and scripts a resource holds, in whichever attribute, are
// looked into as an instance's user data is: a CodeBuild buildspec, an SSM
// document, a VM extension's command, a Cloud Build step.
func TestLiteralSecretsInCommandAttributes(t *testing.T) {
	t.Parallel()
	password := fakeSecret("command-db")[:20]
	for name, tc := range map[string]struct {
		resource string
		want     []string // address and attribute of each secret moved
	}{
		"buildspec heredoc": {
			resource: `resource "aws_codebuild_project" "app" {
  name = "app"
  source {
    type      = "NO_SOURCE"
    buildspec = <<-EOT
      version: 0.2
      env:
        variables:
          DB_PASSWORD: ` + password + `
      phases:
        build:
          commands:
            - make build
    EOT
  }
}`,
			want: []string{"aws_codebuild_project.app source.buildspec"},
		},
		"buildspec that reads a parameter": {
			resource: `resource "aws_codebuild_project" "app" {
  name = "app"
  source {
    type      = "NO_SOURCE"
    buildspec = <<-EOT
      version: 0.2
      env:
        parameter-store:
          DB_PASSWORD: /app/db/password
      phases:
        build:
          commands:
            - make build
    EOT
  }
}`,
		},
		"ssm document with jsonencode": {
			resource: `resource "aws_ssm_document" "run" {
  name          = "run"
  document_type = "Command"
  content = jsonencode({
    schemaVersion = "2.2"
    mainSteps = [{
      action = "aws:runShellScript"
      name   = "run"
      inputs = {
        runCommand = ["export DB_PASSWORD=` + password + `", "./install.sh"]
      }
    }]
  })
}`,
			want: []string{"aws_ssm_document.run content.mainSteps[0].inputs.runCommand[0]"},
		},
		"ssm document as a JSON string": {
			resource: `resource "aws_ssm_document" "run" {
  name          = "run"
  document_type = "Command"
  content       = "{\"schemaVersion\":\"2.2\",\"mainSteps\":[{\"action\":\"aws:runShellScript\",\"name\":\"run\",\"inputs\":{\"runCommand\":[\"mysql -u root -p` + password + ` app\"]}}]}"
}`,
			want: []string{"aws_ssm_document.run jsondecode(content).mainSteps[0].inputs.runCommand[0]"},
		},
		"ssm document with no secret": {
			resource: `resource "aws_ssm_document" "run" {
  name          = "run"
  document_type = "Command"
  content = jsonencode({
    schemaVersion = "2.2"
    mainSteps = [{
      action = "aws:runShellScript"
      name   = "run"
      inputs = {
        runCommand = ["export DB_PASSWORD=$(aws ssm get-parameter --name /db --with-decryption)", "yum update -y"]
      }
    }]
  })
}`,
		},
		"vm extension environment assignment": {
			resource: `resource "azurerm_virtual_machine_extension" "app" {
  name     = "app"
  settings = "{\"commandToExecute\":\"DB_PASSWORD=` + password + ` ./install.sh\"}"
}`,
			want: []string{"azurerm_virtual_machine_extension.app jsondecode(settings).commandToExecute"},
		},
		"vm extension option": {
			resource: `resource "azurerm_virtual_machine_extension" "app" {
  name     = "app"
  settings = "{\"commandToExecute\":\"./install.sh --admin-password ` + password + `\"}"
}`,
			want: []string{"azurerm_virtual_machine_extension.app jsondecode(settings).commandToExecute"},
		},
		"vm extension with no secret": {
			resource: `resource "azurerm_virtual_machine_extension" "app" {
  name     = "app"
  settings = "{\"commandToExecute\":\"sh install.sh --port 8080 --admin-password-file /run/secrets/admin\"}"
}`,
		},
		"cloud build env list": {
			resource: `resource "google_cloudbuild_trigger" "app" {
  name = "app"
  build {
    step {
      name = "gcr.io/cloud-builders/docker"
      env  = ["API_TOKEN=` + password + `", "CI=true"]
    }
  }
}`,
			want: []string{"google_cloudbuild_trigger.app build.step.env[0]"},
		},
		"cloud build script": {
			resource: `resource "google_cloudbuild_trigger" "app" {
  name = "app"
  build {
    step {
      name   = "gcr.io/cloud-builders/gcloud"
      script = "export DB_PASSWORD=` + password + ` && ./run.sh"
    }
  }
}`,
			want: []string{"google_cloudbuild_trigger.app build.step.script"},
		},
		"cloud build args": {
			resource: `resource "google_cloudbuild_trigger" "app" {
  name = "app"
  build {
    step {
      name = "gcr.io/cloud-builders/gcloud"
      args = ["deploy", "--password=` + password + `"]
    }
  }
}`,
			want: []string{"google_cloudbuild_trigger.app build.step.args[1]"},
		},
		"cloud build with no secret": {
			resource: `resource "google_cloudbuild_trigger" "app" {
  name = "app"
  build {
    step {
      name = "gcr.io/cloud-builders/docker"
      env  = ["CI=true", "DB_PASSWORD_FILE=/run/secrets/db", "API_TOKEN=$_API_TOKEN"]
      args = ["build", "--tag", "gcr.io/p/app", "--build-arg", "VERSION=1.2.3"]
    }
  }
}`,
		},
		"multi-line text of another attribute": {
			resource: `resource "aws_s3_object" "setup" {
  bucket  = "b"
  key     = "setup.sh"
  content = "#!/bin/sh\nexport DB_PASSWORD=` + password + `\n./run.sh\n"
}`,
			want: []string{"aws_s3_object.setup content"},
		},
		"multi-line text that sets no secret": {
			resource: `resource "aws_s3_object" "setup" {
  bucket  = "b"
  key     = "notes.txt"
  content = "line one\npassword: rotate quarterly\ntoken = see the vault\n"
}`,
		},
		"multi-line policy document": {
			resource: `resource "aws_iam_policy" "p" {
  name   = "p"
  policy = <<-EOT
    {
      "Version": "2012-10-17",
      "Statement": [{"Effect": "Allow", "Action": "s3:GetObject", "Resource": "*"}]
    }
  EOT
}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeGenerated(t, dir, tc.resource+"\n")
			secrets, _, err := LiteralsToVariables(filepath.Join(dir, generatedFile), nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, s := range secrets {
				got = append(got, s.Address+" "+s.Attribute)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if len(tc.want) > 0 {
				assertNotWritten(t, dir, password)
			}
		})
	}
}

// commandKey and commandText say which strings are read as scripts.
func TestCommandText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		key, value string
		inJSON     bool
		want       bool
	}{
		{"buildspec", "version: 0.2", false, true},
		{"commandToExecute", "./install.sh", false, true},
		{"runCommand", "yum update -y", true, true},
		{"command_to_execute", "./install.sh", false, true},
		{"env", "A=b", false, true},
		{"description", "a note", false, false},
		{"description", "two\nlines", false, true},
		{"policy", "{\n  \"a\": \"b\"\n}", false, false},
		{"policy", "{\n  \"a\": \"b\"\n}", true, true},
		{"policy", "\n", false, false},
	} {
		if got := commandText(tc.key, tc.value, tc.inJSON); got != tc.want {
			t.Errorf("commandText(%q, %q, %v) = %v, want %v", tc.key, tc.value, tc.inJSON, got, tc.want)
		}
	}
}
