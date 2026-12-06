# google_cloud_tasks_queue, from data/google/serverless.yaml

import {
  to = google_cloud_tasks_queue.emails
  id = "projects/acme-prod/locations/europe-west2/queues/emails"
}

# Left out where the plan stays the same, as the default: rate_limits.max_concurrent_dispatches=1000, rate_limits.max_dispatches_per_second=500, retry_config.max_attempts=100, retry_config.max_backoff=3600s, retry_config.max_doublings=16, retry_config.max_retry_duration=0s, retry_config.min_backoff=0.100s
