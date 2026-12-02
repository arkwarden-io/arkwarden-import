output "queue_arns" {
  value = [aws_sqs_queue.billing.arn, aws_sqs_queue.emails.arn, aws_sqs_queue.orders.arn]
}

output "ssh_rule" {
  value = "${aws_security_group_rule.ssh.id}-${aws_cloudwatch_log_group.api.name}"
}
