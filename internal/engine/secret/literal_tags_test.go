// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// secretAttributes returns the attribute of each secret found in the
// resources of a configuration.
func secretAttributes(t *testing.T, config string) []string {
	t.Helper()
	f := writeGenerated(t, t.TempDir(), config)
	var got []string
	for _, b := range f.Syntax.Blocks {
		for _, s := range secretsInBody(b.Body, "") {
			got = append(got, s.attribute)
		}
	}
	return got
}

// A tag or a label whose key names a secret is one, as in an export, unless
// its value holds none; other tags stay, whatever their values look like.
func TestLiteralSecretsInTagsByKeyName(t *testing.T) {
	t.Parallel()
	password := fakeSecret("tag")[:20]
	for name, tc := range map[string]struct {
		resource string
		want     []string
	}{
		"tag key that names a secret": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    Name        = "logs"
    DB_PASSWORD = "` + password + `"
  }
}`,
			want: []string{"tags.DB_PASSWORD"},
		},
		"camel case and hyphenated keys": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    clientSecret = "` + password + `"
    "api-token"  = "` + password + `"
  }
}`,
			want: []string{"tags.clientSecret", "tags.api-token"},
		},
		"value with spaces and digits": {
			resource: `resource "aws_s3_bucket" "b" {
  tags_all = {
    PIN = "unlock 4821 now"
    Passphrase = "correct horse battery"
  }
}`,
			want: []string{"tags_all.Passphrase"},
		},
		"google labels": {
			resource: `resource "google_storage_bucket" "b" {
  labels = {
    team  = "data"
    token = "` + password + `"
  }
}`,
			want: []string{"labels.token"},
		},
		"attributes named for tags": {
			resource: `resource "aws_autoscaling_group" "a" {
  propagate_tags = {
    secret = "` + password + `"
  }
  default_tags = {
    secret = "` + password + `"
  }
}`,
			want: []string{"default_tags.secret", "propagate_tags.secret"},
		},
		"tags as blocks": {
			resource: `resource "aws_autoscaling_group" "a" {
  tag {
    key                 = "API_KEY"
    value               = "` + password + `"
    propagate_at_launch = true
  }
  tag {
    key                 = "Owner"
    value               = "` + password + `"
    propagate_at_launch = true
  }
}`,
			want: []string{"tag[0].value"},
		},
		"tags in a jsonencode": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = jsonencode({ ApiSecret = "` + password + `" })
}`,
			want: []string{"tags.ApiSecret"},
		},
		"ordinary tags": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    Name        = "logs"
    Owner       = "platform-team"
    CostCenter  = "CC-4821-Platform"
    Environment = "production"
    Commit      = "` + fakeSecret("commit") + `"
    Build       = "` + password + `"
  }
}`,
			want: []string{},
		},
		"keys that identify or configure a secret": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    token_type   = "bearer"
    SECRET_ARN   = "` + password + `"
    secret_store = "vault-eu-west"
    password_ttl = "` + password + `"
  }
}`,
			want: []string{},
		},
		"values that hold no secret": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    secret      = "true"
    password    = "none"
    token       = "abc"
    api_key     = "arn:aws:secretsmanager:eu-west-1:111111111111:secret:db-AbCdEf"
    credentials = "@Microsoft.KeyVault(SecretUri=https://kv.vault.azure.net/secrets/db/)"
    client_secret = "/prod/db/client"
  }
}`,
			want: []string{},
		},
		"credential format under any key": {
			resource: `resource "aws_s3_bucket" "b" {
  tags = {
    note = "` + "gh" + `p_` + strings.Repeat("a", 36) + `"
  }
}`,
			want: []string{"tags.note"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := secretAttributes(t, tc.resource)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The secret in a tag moves into a sensitive variable, and the tags keep
// the rest of their text.
func TestLiteralsToVariablesMovesTagSecrets(t *testing.T) {
	t.Parallel()
	password := fakeSecret("tag-move")[:20]
	dir := t.TempDir()
	writeGenerated(t, dir, `resource "aws_s3_bucket" "b" {
  bucket = "logs"
  tags = {
    Name       = "logs"
    DB_PASSWORD = "`+password+`"
  }
}
`)

	secrets, _, err := LiteralsToVariables(filepath.Join(dir, generatedFile), nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(secrets) != 1 || secrets[0].Variable != "aws_s3_bucket_b_db_password" || secrets[0].Attribute != "tags.DB_PASSWORD" {
		t.Fatalf("got %+v", secrets)
	}
	generated := readGenerated(t, dir)
	for _, want := range []string{`Name        = "logs"`, `DB_PASSWORD = var.aws_s3_bucket_b_db_password`} {
		if !strings.Contains(generated, want) {
			t.Errorf("missing %q in:\n%s", want, generated)
		}
	}
	assertNotWritten(t, dir, password)
}
