resource "aws_dlm_lifecycle_policy" "daily_snapshots" {
  default_policy     = null
  description        = "Daily snapshots"
  execution_role_arn = "arn:aws:iam::123456789012:role/dlm"
  state              = "ENABLED"
  policy_details {
    copy_tags       = false
    create_interval = 0
    extend_deletion = false
    policy_type     = "EBS_SNAPSHOT_MANAGEMENT"
    resource_type   = ""
    resource_types  = ["VOLUME"]
    retain_interval = 0
    schedule {
      name = "Daily"
      archive_rule {
        archive_retain_rule {
          retention_archive_tier {
            count         = 0
            interval      = 6
            interval_unit = "MONTHS"
          }
        }
      }
      create_rule {
        interval = 24
      }
      retain_rule {
        count    = 14
        interval = 0
      }
    }
  }
}
