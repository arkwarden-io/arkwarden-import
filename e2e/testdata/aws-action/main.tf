# Resources TestAWSActionPartialImport (action_partial_aws_test.go) creates in
# an account of the emulator of its own: a queue and a secret parameter that
# import, and two topics that its catalogue overlay makes the provider refuse.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "canary" {
  type      = string
  sensitive = true
}

provider "aws" {
  access_key = "575757575757"
  secret_key = "test"
}

resource "aws_sqs_queue" "orders" {
  name = "arkwarden-import-e2e-action-orders"
}

resource "aws_sns_topic" "events" {
  name = "arkwarden-import-e2e-action-events"
}

resource "aws_sns_topic" "audit" {
  name = "arkwarden-import-e2e-action-audit"
}

resource "aws_ssm_parameter" "db_password" {
  name  = "/arkwarden-import-e2e-action/db_password"
  type  = "String"
  value = var.canary
}
