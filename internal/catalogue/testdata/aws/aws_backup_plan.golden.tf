# aws_backup_plan, from data/aws/backup.yaml

import {
  to = aws_backup_plan.daily
  id = "22222222-2222-4222-8222-222222222222"
}

# 11111111-1111-4111-8111-111111111111: left out by default, would import as "11111111-1111-4111-8111-111111111111": the backup plan AWS creates for EFS automatic backups
