// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// formatSecret is a secret in a known credential format, built at run time
// so that no source file holds one whole (secret scanners would flag it).
type formatSecret struct {
	name  string
	value string
	// parts are the pieces of value that must not be written anywhere.
	parts []string
}

func formatSecrets() []formatSecret {
	id := "AKIA" + strings.Repeat("A", 16)
	sessionID := "ASIA" + strings.Repeat("B", 16)
	secretKey := strings.Join([]string{"wJalrXUtnFEMI", "K7MDENG", "bPxRfiCYEXAMPLEKEY"}, "/")
	storageKey := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 66)))
	pemBody := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("p", 48)))
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + pemBody + "\n-----END " + "PRIVATE KEY-----\n"
	saJSON, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "sa@p.iam.gserviceaccount.com", "private_key": pem})
	ghp := "gh" + "p_" + strings.Repeat("a1B2", 9)
	gho := "gh" + "o_" + strings.Repeat("c3D4", 9)
	pat := "github" + "_pat_" + strings.Repeat("x9Y8", 12)
	slack := "xo" + "xb-" + "1234567890-" + "abcdefghij"
	sig := "q1W2e3R4t5Y6u7I8o9P0aSdFgHjKlZxCvBnM%3D"
	jwt := "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + "dBjftJeZ4CVPmB92K27uhbUJU1p1r"
	return []formatSecret{
		{"aws access key pair", id + " " + secretKey, []string{secretKey}},
		{"aws session key pair", sessionID + ":" + secretKey, []string{secretKey}},
		{"github token ghp", ghp, []string{ghp}},
		{"github token gho", gho, []string{gho}},
		{"github fine-grained", pat, []string{pat}},
		{"slack token", slack, []string{slack}},
		{"private key pem", pem, []string{pemBody}},
		{"azure storage connection string", "DefaultEndpointsProtocol=https;AccountName=acct;AccountKey=" + storageKey + ";EndpointSuffix=core.windows.net", []string{storageKey}},
		{"azure sas url", "https://acct.blob.core.windows.net/c/b?sv=2022-11-02&sig=" + sig, []string{sig}},
		{"gcp service account json", string(saJSON), []string{pemBody}},
		{"jwt", jwt, []string{jwt}},
	}
}

// formatContainers are attributes whose names don't say a secret is in them,
// so only the format does, in every shape the clouds keep arbitrary strings.
var formatContainers = []struct{ name, config string }{
	{"lambda environment", `resource "aws_lambda_function" "api" {
  function_name = "api"
  environment {
    variables = {
      CONFIG_BLOB = LITERAL
    }
  }
}
`},
	{"ec2 user data", `resource "aws_instance" "web" {
  ami       = "ami-123"
  user_data = SCRIPT
}
`},
	{"aws tag value", `resource "aws_s3_bucket" "b" {
  bucket = "b"
  tags = {
    Notes = LITERAL
  }
}
`},
	{"ecs container definitions", `resource "aws_ecs_task_definition" "t" {
  family                = "t"
  container_definitions = jsonencode([{ name = "app", environment = [{ name = "CONFIG_BLOB", value = LITERAL }] }])
}
`},
	{"app service app settings", `resource "azurerm_linux_web_app" "w" {
  name = "w"
  app_settings = {
    SETTING_A = LITERAL
  }
}
`},
	{"app service connection string", `resource "azurerm_linux_web_app" "w" {
  name = "w"
  connection_string {
    name  = "Db"
    type  = "Custom"
    value = LITERAL
  }
}
`},
	{"azure vm custom data", `resource "azurerm_linux_virtual_machine" "vm" {
  name        = "vm"
  custom_data = SCRIPT
}
`},
	{"cloud run env", `resource "google_cloud_run_v2_service" "svc" {
  name = "svc"
  template {
    containers {
      env {
        name  = "CONFIG"
        value = LITERAL
      }
    }
  }
}
`},
	{"compute startup script metadata", `resource "google_compute_instance" "vm" {
  name = "vm"
  metadata = {
    startup-script = SCRIPT
  }
}
`},
	{"google label", `resource "google_storage_bucket" "b" {
  name = "b"
  labels = {
    note = LITERAL
  }
}
`},
}

// A secret in a known credential format never reaches the configuration,
// whichever attribute holds it and whatever the attribute is called: the
// name check doesn't see it, the format does.
func TestGenerateKeepsKnownFormatSecretsOutOfEveryContainer(t *testing.T) {
	for _, c := range formatContainers {
		for _, fs := range formatSecrets() {
			t.Run(c.name+"/"+fs.name, func(t *testing.T) {
				dir := t.TempDir()
				secretsTemp := t.TempDir()
				for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
					t.Setenv(name, secretsTemp)
				}
				config := strings.Replace(c.config, "LITERAL", hclString(fs.value), 1)
				config = strings.Replace(config, "SCRIPT", hclString("#!/bin/sh\necho "+fs.value+"\n"), 1)
				tf := &fakeTerraform{dir: dir, secretsTemp: secretsTemp, generated: config}
				fields := strings.Fields(config)
				typ, name := strings.Trim(fields[1], `"`), strings.Trim(fields[2], `"`)

				result, err := Generate(context.Background(), tf, dir, []rootfile.Import{{Type: typ, Name: name, ID: "x"}}, Options{})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Secrets) == 0 {
					t.Fatalf("no secret found in:\n%s", readFile(t, dir, rootfile.GeneratedFileName))
				}
				if !result.Gate.Named(gate.CheckSecrets).Passed {
					t.Errorf("G6: %+v", result.Gate.Named(gate.CheckSecrets))
				}
				assertNotWritten(t, dir, fs.parts...)
			})
		}
	}
}

// hclString is s as an HCL string literal.
func hclString(s string) string {
	b, _ := json.Marshal(s)
	return strings.ReplaceAll(string(b), "${", "$${")
}
