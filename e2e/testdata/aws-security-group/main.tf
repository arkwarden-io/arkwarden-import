# Resources the security group end-to-end test creates in an account of
# the emulator of its own, which takes a 12-digit access key ID as the
# account. Endpoint and region come from the environment the test sets.
#
# The rules of web have a Name tag, as those of the security-group module
# do, so that the group maps onto the module; those of plain don't, so that
# it stays in the root.

terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

provider "aws" {
  access_key = "909090909090"
  secret_key = "test"
}

locals {
  tags = { Project = "arkwarden-import-e2e" }
}

resource "aws_vpc" "main" {
  cidr_block = "10.90.0.0/16"
  tags       = local.tags
}

resource "aws_security_group" "web" {
  name        = "arkwarden-import-e2e-web"
  description = "HTTPS from the private network"
  vpc_id      = aws_vpc.main.id
  tags        = local.tags
}

resource "aws_vpc_security_group_ingress_rule" "https" {
  security_group_id = aws_security_group.web.id
  cidr_ipv4         = "10.0.0.0/8"
  description       = "HTTPS from the private network"
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
  tags              = merge(local.tags, { Name = "https" })
}

resource "aws_vpc_security_group_ingress_rule" "self" {
  security_group_id            = aws_security_group.web.id
  referenced_security_group_id = aws_security_group.web.id
  ip_protocol                  = "-1"
  tags                         = merge(local.tags, { Name = "self", Tier = "web" })
}

resource "aws_vpc_security_group_egress_rule" "https" {
  security_group_id = aws_security_group.web.id
  cidr_ipv4         = "10.0.0.0/8"
  from_port         = 443
  to_port           = 443
  ip_protocol       = "tcp"
  tags              = merge(local.tags, { Name = "https" })
}

resource "aws_security_group" "plain" {
  name        = "arkwarden-import-e2e-plain"
  description = "SSH from the private network"
  vpc_id      = aws_vpc.main.id
}

resource "aws_vpc_security_group_ingress_rule" "ssh" {
  security_group_id = aws_security_group.plain.id
  cidr_ipv4         = "10.0.0.0/8"
  from_port         = 22
  to_port           = 22
  ip_protocol       = "tcp"
}
