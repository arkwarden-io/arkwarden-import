# Resources the end-to-end test of --with-dependencies
# (selection_dependencies_test.go) creates in an account of the emulator of
# its own, which takes a 12-digit access key ID as the account: a VPC with
# two subnets and an internet gateway, and a VPC nothing is in. The
# endpoint and region come from the environment the test sets.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  access_key = "141414141414"
  secret_key = "test"
}

resource "aws_vpc" "shop" {
  cidr_block = "10.61.0.0/16"
  tags       = { Name = "arkwarden-import-e2e-deps-shop" }
}

resource "aws_vpc" "idle" {
  cidr_block = "10.62.0.0/16"
  tags       = { Name = "arkwarden-import-e2e-deps-idle" }
}

resource "aws_subnet" "a" {
  vpc_id            = aws_vpc.shop.id
  cidr_block        = "10.61.1.0/24"
  availability_zone = "us-east-1a"
  tags              = { Name = "arkwarden-import-e2e-deps-a" }
}

resource "aws_subnet" "b" {
  vpc_id            = aws_vpc.shop.id
  cidr_block        = "10.61.2.0/24"
  availability_zone = "us-east-1b"
  tags              = { Name = "arkwarden-import-e2e-deps-b" }
}

resource "aws_internet_gateway" "shop" {
  vpc_id = aws_vpc.shop.id
  tags   = { Name = "arkwarden-import-e2e-deps-shop" }
}
