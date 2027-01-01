# Resources TestAWSDriftMatrix (drift_matrix_aws_test.go) creates in an account
# of the emulator of its own. Applied again with other variables, it deletes a
# queue and changes a secret out of band of the imported roots.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "secret" {
  type      = string
  sensitive = true
}

variable "jobs" {
  type    = bool
  default = true
}

provider "aws" {
  access_key = "595959595959"
  secret_key = "test"
}

resource "aws_sqs_queue" "orders" {
  name = "arkwarden-import-e2e-matrix-orders"
}

resource "aws_sqs_queue" "jobs" {
  count = var.jobs ? 1 : 0
  name  = "arkwarden-import-e2e-matrix-jobs"
}

resource "aws_ssm_parameter" "db_password" {
  name  = "/arkwarden-import-e2e-matrix/db_password"
  type  = "String"
  value = var.secret
}
