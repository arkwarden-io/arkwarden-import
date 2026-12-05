# aws_s3_bucket_acl, from data/aws/s3.yaml

import {
  to = aws_s3_bucket_acl.assets
  id = "assets"
}

import {
  to = aws_s3_bucket_acl.logs
  id = "logs,log-delivery-write"
}

# Left out of generated configuration: region, tags_all, *.tags_all, access_control_policy when acl

# Generated configuration, without the arguments the catalogue omits:
resource "aws_s3_bucket_acl" "logs" {
  acl    = "log-delivery-write"
  bucket = "logs"
}

resource "aws_s3_bucket_acl" "assets" {
  bucket = "assets"
  access_control_policy {
    grant {
      permission = "READ"
      grantee {
        type = "Group"
        uri  = "http://acs.amazonaws.com/groups/global/AllUsers"
      }
    }
    owner {
      id = "79a59df900b949e55d96a1e698fbacedfd6e09d98eacf8f8d5218e7cd47ef2be"
    }
  }
}
