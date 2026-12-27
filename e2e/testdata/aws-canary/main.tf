# Resources the canary sweep (IMP-16/17/18/43) creates in the emulator: fake
# secrets in every place the docs say a credential can sit, and names that
# are awkward as Terraform labels. The secret values come from variables, set
# by the test from values it makes up at run time, so that no source file
# holds one.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

provider "aws" {}

variable "lambda_zip" { type = string }
variable "canary_password" { type = string }
variable "canary_ghp" { type = string }
variable "canary_tag_hex" { type = string }
variable "canary_jwt" { type = string }
variable "canary_short" { type = string }
variable "canary_url" { type = string }

data "aws_iam_policy_document" "trust" {
  statement {
    actions = ["sts:AssumeRole"]
    principals {
      type        = "Service"
      identifiers = ["lambda.amazonaws.com"]
    }
  }
}

resource "aws_iam_role" "fn" {
  name               = "canary-fn-role"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_lambda_function" "canary" {
  function_name = "canary-fn"
  role          = aws_iam_role.fn.arn
  handler       = "index.handler"
  runtime       = "nodejs20.x"
  filename      = var.lambda_zip
  environment {
    variables = {
      DB_PASSWORD  = var.canary_password
      GITHUB_TOKEN = var.canary_ghp
      APP_MODE     = "production"
      # A password shorter than six characters, and one with "/" in a URL.
      ADMIN_PASSWORD = var.canary_short
      DATABASE_URL   = var.canary_url
    }
  }
}

resource "aws_instance" "canary" {
  ami           = "ami-0123456789abcdef0"
  instance_type = "t3.micro"
  user_data     = "#!/bin/bash\nexport DB_PASSWORD='${var.canary_password}'\nexport APP_MODE=production\n"
}

resource "aws_ecs_task_definition" "canary" {
  family = "canary-web"
  container_definitions = jsonencode([{
    name      = "web"
    image     = "public.ecr.aws/nginx/nginx:stable"
    essential = true
    memory    = 128
    environment = [
      { name = "DB_PASSWORD", value = var.canary_password },
      { name = "APP_MODE", value = "production" },
    ]
  }])
}

resource "aws_ssm_parameter" "db_password" {
  name  = "/canary/app/db_password"
  type  = "String"
  value = var.canary_password
}

# Tags on an SSM parameter: the emulator can't tag a bucket (the provider
# calls S3 Control for that).
resource "aws_ssm_parameter" "tagged" {
  name  = "/canary/tagged"
  type  = "String"
  value = "not-a-secret"
  tags = {
    db_password = var.canary_password
    note        = var.canary_tag_hex
    description = var.canary_jwt
  }
}

# Awkward names (IMP-43).
resource "aws_iam_role" "path" {
  name               = "canary+a=b,c.d@e-f"
  path               = "/canary/team/"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "dup_dash" {
  name               = "canary-dup-a-b"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "dup_underscore" {
  name               = "canary-dup_a_b"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "count" {
  name               = "count"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "locals" {
  name               = "locals"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "for_each" {
  name               = "for_each"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "digit" {
  name               = "1st-role"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_iam_role" "case_a" {
  name               = "CanaryCase"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}

resource "aws_ssm_parameter" "case_upper" {
  name  = "/canary/Case"
  type  = "String"
  value = "upper"
}

resource "aws_ssm_parameter" "case_lower" {
  name  = "/canary/case"
  type  = "String"
  value = "lower"
}

resource "aws_iam_role" "long" {
  name               = "canary-long-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
  assume_role_policy = data.aws_iam_policy_document.trust.json
}
