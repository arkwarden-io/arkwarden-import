# google_pubsub_subscription_iam_member, from data/google/iam.yaml

import {
  to = google_pubsub_subscription_iam_member.orders-worker_worker_pubsub_subscriber
  id = "projects/acme-prod/subscriptions/orders-worker roles/pubsub.subscriber serviceAccount:worker@acme-prod.iam.gserviceaccount.com"
}

# projects/acme-prod/subscriptions/gcf-fn-europe-west2-orders roles/pubsub.subscriber serviceAccount:worker@acme-prod.iam.gserviceaccount.com: left out by default, would import as "projects/acme-prod/subscriptions/gcf-fn-europe-west2-orders roles/pubsub.subscriber serviceAccount:worker@acme-prod.iam.gserviceaccount.com": a grant on a subscription Eventarc or Cloud Functions creates
