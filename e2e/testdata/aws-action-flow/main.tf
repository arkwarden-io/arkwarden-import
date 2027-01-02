# The estate of the tests of the Action's flows (action_flow_aws_test.go),
# each in an account of the emulator of its own: a queue, a topic, a
# parameter with a secret value, and, with extra, one more queue, created
# after the first import.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

variable "account" {
  type = string
}

variable "extra" {
  type    = bool
  default = false
}

provider "aws" {
  access_key = var.account
  secret_key = "test"
}

resource "aws_sqs_queue" "orders" {
  name = "arkwarden-import-e2e-flow-orders"
}

resource "aws_sqs_queue" "returns" {
  name = "arkwarden-import-e2e-flow-returns"
}

resource "aws_sqs_queue" "extra" {
  count = var.extra ? 1 : 0
  name  = "arkwarden-import-e2e-flow-extra"
}

resource "aws_sns_topic" "events" {
  name = "arkwarden-import-e2e-flow-events"
}

resource "aws_sns_topic" "audit" {
  name = "arkwarden-import-e2e-flow-audit"
}

resource "aws_ssm_parameter" "token" {
  name  = "/arkwarden-import-e2e-flow/token"
  type  = "SecureString"
  value = "flow-canary-9c1d44e07b"
}
