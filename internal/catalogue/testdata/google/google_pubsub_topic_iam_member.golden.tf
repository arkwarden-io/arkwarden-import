# google_pubsub_topic_iam_member, from data/google/iam.yaml

import {
  to = google_pubsub_topic_iam_member.orders_shop_pubsub_publisher
  id = "projects/acme-prod/topics/orders roles/pubsub.publisher serviceAccount:shop@acme-prod.iam.gserviceaccount.com"
}

# projects/acme-prod/topics/eventarc-europe-west2-trigger-1 roles/pubsub.publisher serviceAccount:shop@acme-prod.iam.gserviceaccount.com: left out by default, would import as "projects/acme-prod/topics/eventarc-europe-west2-trigger-1 roles/pubsub.publisher serviceAccount:shop@acme-prod.iam.gserviceaccount.com": a grant on a topic Eventarc or Artifact Analysis creates
