# google_logging_project_sink, from data/google/observability.yaml

import {
  to = google_logging_project_sink.audit
  id = "projects/acme-prod/sinks/audit"
}

# projects/acme-prod/sinks/_Default: left out by default, would import as "projects/acme-prod/sinks/_Default": Cloud Logging creates it in every project, to route logs to the _Default bucket; select it to import it
# projects/acme-prod/sinks/_Required: left out by default, would import as "projects/acme-prod/sinks/_Required": Cloud Logging creates it in every project, to route its required logs, and it can't be changed
