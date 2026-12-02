resource "aws_sqs_queue" "billing" {
  name                       = "billing-events"
  message_retention_seconds  = 345600
  visibility_timeout_seconds = 30
  tags                       = merge(local.tags, { Name = "billing-events", Team = "payments" })
}

resource "aws_sqs_queue" "emails" {
  name                       = "emails"
  message_retention_seconds  = 86400
  visibility_timeout_seconds = 30
  tags                       = merge(local.tags, { Name = "emails", Team = "growth" })
}

resource "aws_sqs_queue" "orders" {
  name                       = "orders"
  message_retention_seconds  = 345600
  visibility_timeout_seconds = 60
  tags                       = merge(local.tags, { Name = "orders", Team = "payments" })
}

resource "aws_sqs_queue" "audit" {
  name                       = "audit"
  message_retention_seconds  = 345600
  visibility_timeout_seconds = 30
  tags                       = merge(local.tags, { Name = "audit", Team = "security" })

  lifecycle {
    prevent_destroy = true
  }
}

resource "aws_cloudwatch_log_group" "api" {
  name              = "/app/api"
  retention_in_days = 30
  kms_key_id        = aws_kms_key.logs.arn
}

resource "aws_cloudwatch_log_group" "web" {
  name              = "/app/web"
  retention_in_days = 14
  kms_key_id        = aws_kms_key.logs.arn
}

resource "aws_cloudwatch_log_group" "worker" {
  name              = "/app/worker"
  retention_in_days = 14
  kms_key_id        = aws_kms_key.logs.arn
}

resource "aws_kms_key" "logs" {
  description = "logs"
}

resource "aws_security_group_rule" "http" {
  type              = "ingress"
  from_port         = 80
  to_port           = 80
  protocol          = "tcp"
  cidr_blocks       = ["10.0.0.0/8"]
  security_group_id = aws_security_group.web.id
}

resource "aws_security_group_rule" "https" {
  type              = "ingress"
  from_port         = 443
  to_port           = 443
  protocol          = "tcp"
  cidr_blocks       = ["10.0.0.0/8"]
  security_group_id = aws_security_group.web.id
}

resource "aws_security_group_rule" "ssh" {
  type              = "ingress"
  from_port         = 22
  to_port           = 22
  protocol          = "tcp"
  cidr_blocks       = ["10.1.0.0/16"]
  security_group_id = aws_security_group.web.id
}

resource "aws_security_group" "web" {
  name = "web"
}

resource "aws_s3_bucket" "logs" {
  bucket = "acme-logs"
}

resource "aws_s3_bucket" "assets" {
  bucket = "acme-assets"
}
