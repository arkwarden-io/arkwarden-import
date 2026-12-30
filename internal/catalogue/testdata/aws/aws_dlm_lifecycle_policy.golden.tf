# aws_dlm_lifecycle_policy, from data/aws/dlm.yaml

import {
  to = aws_dlm_lifecycle_policy.daily_snapshots
  id = "policy-0123456789abcdef0"
}

# policy-0fedcba9876543210: left out by default, would import as "policy-0fedcba9876543210": a default policy, whose default_policy the provider doesn't read, so that importing it would change it

# Left out of generated configuration: region, tags_all, *.tags_all, policy_details.copy_tags=false when !default_policy, policy_details.create_interval=0 when !default_policy, policy_details.extend_deletion=false when !default_policy, policy_details.resource_type= when !default_policy, policy_details.retain_interval=0 when !default_policy, policy_details.schedule.*.count=0, policy_details.schedule.*.interval=0, policy_details.schedule.archive_rule.archive_retain_rule.retention_archive_tier.count=0, policy_details.schedule.archive_rule.archive_retain_rule.retention_archive_tier.interval=0

# Generated configuration, without the arguments the catalogue omits:
resource "aws_dlm_lifecycle_policy" "daily_snapshots" {
  default_policy     = null
  description        = "Daily snapshots"
  execution_role_arn = "arn:aws:iam::123456789012:role/dlm"
  state              = "ENABLED"
  policy_details {
    policy_type    = "EBS_SNAPSHOT_MANAGEMENT"
    resource_types = ["VOLUME"]
    schedule {
      name = "Daily"
      archive_rule {
        archive_retain_rule {
          retention_archive_tier {
            interval      = 6
            interval_unit = "MONTHS"
          }
        }
      }
      create_rule {
        interval = 24
      }
      retain_rule {
        count = 14
      }
    }
  }
}
