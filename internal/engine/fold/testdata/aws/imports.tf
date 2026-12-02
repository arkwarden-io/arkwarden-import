import {
  to = aws_cloudwatch_log_group.api
  id = "/app/api"
}

import {
  to = aws_cloudwatch_log_group.web
  id = "/app/web"
}

import {
  to = aws_cloudwatch_log_group.worker
  id = "/app/worker"
}

import {
  to = aws_sqs_queue.audit
  id = "https://sqs.eu-west-1.amazonaws.com/111111111111/audit"
}

import {
  to = aws_sqs_queue.billing
  id = "https://sqs.eu-west-1.amazonaws.com/111111111111/billing-events"
}

import {
  to = aws_sqs_queue.emails
  id = "https://sqs.eu-west-1.amazonaws.com/111111111111/emails"
}

import {
  to = aws_sqs_queue.orders
  id = "https://sqs.eu-west-1.amazonaws.com/111111111111/orders"
}
