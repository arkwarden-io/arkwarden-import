// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Tags inside a JSON document held in a string, such as an ECS container
// definition, a Step Functions definition or a policy, are looked at as
// tags in HCL are: the credential formats, and a key that names a secret,
// but not the shape of a value.
func TestLiteralSecretsInTagsOfJSONStrings(t *testing.T) {
	t.Parallel()
	password := fakeSecret("json-tag")[:20]
	token := "gh" + "p_" + strings.Repeat("a", 36)
	for name, tc := range map[string]struct {
		document string
		want     []string
	}{
		"object whose key names a secret": {
			document: `{"tags": {"Name": "logs", "DB_PASSWORD": "` + password + `"}}`,
			want:     []string{`jsondecode(definition).tags.DB_PASSWORD`},
		},
		"labels and camel case keys": {
			document: `{"labels": {"team": "data", "clientSecret": "` + password + `"}}`,
			want:     []string{`jsondecode(definition).labels.clientSecret`},
		},
		"credential format under any key": {
			document: `{"Tags": {"note": "` + token + `"}}`,
			want:     []string{`jsondecode(definition).Tags.note`},
		},
		"list of lower case key and value pairs": {
			document: `[{"name": "app", "tags": [{"key": "Owner", "value": "web"}, {"key": "api_token", "value": "` + password + `"}]}]`,
			want:     []string{`jsondecode(definition)[0].tags[1].value`},
		},
		"list of capitalised key and value pairs": {
			document: `{"Tags": [{"Key": "Name", "Value": "logs"}, {"Key": "ClientSecret", "Value": "` + password + `"}]}`,
			want:     []string{`jsondecode(definition).Tags[1].Value`},
		},
		"list of name and value pairs": {
			document: `{"Tags": [{"name": "db_password", "value": "` + password + `"}]}`,
			want:     []string{`jsondecode(definition).Tags[0].value`},
		},
		"credential format in a pair whose key is ordinary": {
			document: `{"tags": [{"key": "note", "value": "` + token + `"}]}`,
			want:     []string{`jsondecode(definition).tags[0].value`},
		},
		"tags of a state in a Step Functions definition": {
			document: `{"States": {"Run": {"Type": "Task", "Parameters": {"Tags": [{"Key": "Api_Key", "Value": "` + password + `"}]}}}}`,
			want:     []string{`jsondecode(definition).States.Run.Parameters.Tags[0].Value`},
		},
		"ordinary tags": {
			document: `{"tags": {"Name": "logs", "Owner": "platform-team", "CostCenter": "CC-4821-Platform", "Build": "` + password + `", "Commit": "` + fakeSecret("commit") + `"}}`,
			want:     []string{},
		},
		"ordinary pairs": {
			document: `{"Tags": [{"Key": "Owner", "Value": "platform-team"}, {"Key": "Build", "Value": "` + password + `"}, {"Key": "Name", "Value": "` + fakeSecret("name") + `"}]}`,
			want:     []string{},
		},
		"keys that identify or configure a secret": {
			document: `{"tags": {"token_type": "bearer", "SECRET_ARN": "` + password + `", "secret_store": "vault-eu-west", "password_ttl": "` + password + `"}}`,
			want:     []string{},
		},
		"secret ARNs and names": {
			document: `{"tags": {"api_key": "arn:aws:secretsmanager:eu-west-1:111111111111:secret:db-AbCdEf", "client_secret": "/prod/db/client", "password": "none"}}`,
			want:     []string{},
		},
		"pair holding a secret's ARN": {
			document: `{"Tags": [{"Key": "DbPassword", "Value": "arn:aws:secretsmanager:eu-west-1:111111111111:secret:db-AbCdEf"}]}`,
			want:     []string{},
		},
		"key of a pair that names a secret": {
			document: `{"tags": [{"key": "password", "value": "true"}]}`,
			want:     []string{},
		},
		"tag condition keys of a policy": {
			document: `{"Statement": [{"Effect": "Allow", "Action": "s3:*", "Resource": "*", "Condition": {"StringEquals": {"aws:ResourceTag/secret": "platform", "tags": {"token": "` + password + `"}}}}]}`,
			want:     []string{},
		},
		"values outside the tags are looked at as before": {
			document: `{"environment": [{"name": "DB_PASSWORD", "value": "` + password + `"}], "tags": {"Name": "logs"}}`,
			want:     []string{`jsondecode(definition).environment[0].value`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := secretAttributes(t, `resource "aws_ecs_task_definition" "t" {
  container_definitions = `+strconv.Quote(tc.document)+`
}`)
			// The attribute names the argument holding the document.
			for i := range got {
				got[i] = strings.Replace(got[i], "container_definitions", "definition", 1)
			}
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The secret in a tag of a JSON document moves into a sensitive variable,
// and the document keeps the rest of its text.
func TestLiteralsToVariablesMovesJSONTagSecrets(t *testing.T) {
	t.Parallel()
	password := fakeSecret("json-tag-move")[:20]
	dir := t.TempDir()
	writeGenerated(t, dir, `resource "aws_ecs_task_definition" "t" {
  family                = "app"
  container_definitions = `+strconv.Quote(`[{"name":"app","tags":[{"key":"Name","value":"app"},{"key":"DB_PASSWORD","value":"`+password+`"}]}]`)+`
}
`)

	secrets, _, err := LiteralsToVariables(filepath.Join(dir, generatedFile), nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(secrets) != 1 || secrets[0].Variable != "aws_ecs_task_definition_t_db_password" {
		t.Fatalf("got %+v", secrets)
	}
	generated := readGenerated(t, dir)
	if !strings.Contains(generated, "var.aws_ecs_task_definition_t_db_password") {
		t.Errorf("no variable in:\n%s", generated)
	}
	if !strings.Contains(generated, `\"value\":\"app\"`) && !strings.Contains(generated, `"value":"app"`) {
		t.Errorf("tag lost its text in:\n%s", generated)
	}
	assertNotWritten(t, dir, password)
}
