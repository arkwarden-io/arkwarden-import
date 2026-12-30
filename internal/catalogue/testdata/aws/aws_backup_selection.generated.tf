resource "aws_backup_selection" "databases" {
  iam_role_arn  = "arn:aws:iam::123456789012:role/backup"
  name          = "databases"
  not_resources = []
  plan_id       = "22222222-2222-4222-8222-222222222222"
  resources     = ["arn:aws:rds:eu-west-2:123456789012:db:orders"]
  condition {
  }
}
