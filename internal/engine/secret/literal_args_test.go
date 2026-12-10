// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The entry after a flag that names a secret is a secret in a list of
// arguments, as it is after the flag in a command line; the flag is not.
func TestLiteralSecretsSplitAcrossCommandEntries(t *testing.T) {
	t.Parallel()
	password := fakeSecret("split")[:20]
	for name, tc := range map[string]struct {
		resource string
		want     []string
	}{
		"password flag": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["migrate", "--password", "` + password + `", "--verbose"]
      }
    }
  }
}`,
			want: []string{"template.template.containers.args[2]"},
		},
		"client secret flag and a single dash": {
			resource: `resource "google_cloudbuild_trigger" "t" {
  build {
    step {
      name = "gcr.io/cloud-builders/gcloud"
      args = ["login", "--client-secret", "` + password + `", "-token", "` + password + `x"]
    }
  }
}`,
			want: []string{"build.step.args[2]", "build.step.args[4]"},
		},
		"mysql -p": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        command = ["/usr/bin/mysql", "-h", "db", "-u", "root", "-p", "` + password + `"]
      }
    }
  }
}`,
			want: []string{"template.template.containers.command[6]"},
		},
		"mysqldump entrypoint": {
			resource: `resource "aws_batch_job_definition" "j" {
  entrypoint = ["mysqldump", "-p", "` + password + `", "app"]
}`,
			want: []string{"entrypoint[2]"},
		},
		"-p to a tool that isn't mysql": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["serve", "-p", "` + password + `"]
      }
    }
  }
}`,
		},
		"flags that don't name a secret": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["--name", "` + password + `", "--password-file", "` + password + `", "--token-type", "` + password + `", "--port", "8080"]
      }
    }
  }
}`,
		},
		"values that are references": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["--password", "$DB_PASSWORD", "--token", "$(cat /run/secrets/token)", "--api-key", "${API_KEY}", "--secret", "@Microsoft.KeyVault(SecretUri=https://kv.vault.azure.net/secrets/db/)"]
      }
    }
  }
}`,
		},
		"values that hold no secret": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["--password", "none", "--token", "abc", "--secret", "/run/secrets/db", "--client-secret", "arn:aws:secretsmanager:eu-west-1:111111111111:secret:db-AbCdEf"]
      }
    }
  }
}`,
		},
		"value written with a variable": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["--password", var.db_password]
      }
    }
  }
}`,
		},
		"a flag with nothing after it": {
			resource: `resource "google_cloud_run_v2_job" "j" {
  template {
    template {
      containers {
        args = ["--password"]
      }
    }
  }
}`,
		},
		"an attribute that isn't a command": {
			resource: `resource "aws_s3_bucket" "b" {
  bucket = "logs"
  something = ["--password", "` + password + `"]
}`,
		},
		"in a container definition": {
			resource: `resource "aws_ecs_task_definition" "t" {
  container_definitions = jsonencode([{
    name    = "job"
    command = ["migrate", "--db-password", "` + password + `"]
  }])
}`,
			want: []string{"container_definitions[0].command[2]"},
		},
		"in a container definition written as a string": {
			resource: `resource "aws_ecs_task_definition" "t" {
  container_definitions = "[{\"name\":\"job\",\"command\":[\"migrate\",\"--db-password\",\"` + password + `\"]}]"
}`,
			want: []string{"jsondecode(container_definitions)[0].command[2]"},
		},
		"in a container definition that reads it": {
			resource: `resource "aws_ecs_task_definition" "t" {
  container_definitions = jsonencode([{
    name    = "job"
    command = ["migrate", "--db-password", "$DB_PASSWORD", "--port", "5432"]
  }])
}`,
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

// The value of a split flag moves into a sensitive variable, and the flag
// and the other arguments stay as they were.
func TestLiteralsToVariablesMovesSplitArguments(t *testing.T) {
	t.Parallel()
	password := fakeSecret("split-move")[:20]
	dir := t.TempDir()
	writeGenerated(t, dir, `resource "google_cloud_run_v2_job" "j" {
  name = "migrate"
  template {
    template {
      containers {
        args = ["migrate", "--password", "`+password+`", "--verbose"]
      }
    }
  }
}

resource "aws_ecs_task_definition" "t" {
  container_definitions = "[{\"name\":\"job\",\"command\":[\"migrate\",\"--client-secret\",\"`+password+`x\"]}]"
}
`)

	secrets, _, err := LiteralsToVariables(filepath.Join(dir, generatedFile), nil)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, s := range secrets {
		got = append(got, s.Variable+" "+s.Attribute)
	}
	want := []string{
		"google_cloud_run_v2_job_j_password template.template.containers.args[2]",
		"aws_ecs_task_definition_t_client_secret jsondecode(container_definitions)[0].command[2]",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	generated := readGenerated(t, dir)
	for _, want := range []string{`["migrate", "--password", var.google_cloud_run_v2_job_j_password, "--verbose"]`, `\"--client-secret\",${jsonencode(var.aws_ecs_task_definition_t_client_secret)}`} {
		if !strings.Contains(generated, want) {
			t.Errorf("missing %q in:\n%s", want, generated)
		}
	}
	assertNotWritten(t, dir, password)
}
