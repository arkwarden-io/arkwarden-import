# aws_backup_selection, from data/aws/backup.yaml

import {
  to = aws_backup_selection.databases
  id = "22222222-2222-4222-8222-222222222222|44444444-4444-4444-8444-444444444444"
}

# 33333333-3333-4333-8333-333333333333: left out by default, would import as "11111111-1111-4111-8111-111111111111|33333333-3333-4333-8333-333333333333": a selection of the backup plan AWS creates for EFS automatic backups

# Left out of generated configuration: region, tags_all, *.tags_all, condition when !condition.string_equals and !condition.string_like and !condition.string_not_equals and !condition.string_not_like, not_resources=[]

# Generated configuration, without the arguments the catalogue omits:
resource "aws_backup_selection" "databases" {
  iam_role_arn = "arn:aws:iam::123456789012:role/backup"
  name         = "databases"
  plan_id      = "22222222-2222-4222-8222-222222222222"
  resources    = ["arn:aws:rds:eu-west-2:123456789012:db:orders"]
}
