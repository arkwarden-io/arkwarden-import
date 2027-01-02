# Resources TestAWSNeverWrites (never_writes_aws_test.go) creates in an account
# of the emulator of its own: a queue to import, and the versioned state bucket
# and lock table of its root's backend.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.75.0"
    }
  }
}

provider "aws" {
  access_key = "585858585858"
  secret_key = "test"

  # The emulator's S3 is reached by path.
  s3_use_path_style = true
}

# Applied again with another team, it changes the queue's tag out of band.
variable "team" {
  type    = string
  default = "web"
}

resource "aws_sqs_queue" "orders" {
  name = "arkwarden-import-e2e-readonly-orders"
  tags = { team = var.team }
}

resource "aws_s3_bucket" "state" {
  bucket = "arkwarden-import-e2e-readonly-state"
}

resource "aws_s3_bucket_versioning" "state" {
  bucket = aws_s3_bucket.state.id
  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_dynamodb_table" "locks" {
  name         = "arkwarden-import-e2e-readonly-locks"
  billing_mode = "PAY_PER_REQUEST"
  hash_key     = "LockID"

  attribute {
    name = "LockID"
    type = "S"
  }
}
