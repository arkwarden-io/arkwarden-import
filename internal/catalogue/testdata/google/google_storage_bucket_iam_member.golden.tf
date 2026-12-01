# google_storage_bucket_iam_member, from data/google/iam.yaml

import {
  to = google_storage_bucket_iam_member.acme-logs_ops_storage_objectViewer
  id = "b/acme-logs roles/storage.objectViewer group:ops@acme.example"
}

import {
  to = google_storage_bucket_iam_member.acme-logs_sink_storage_objectCreator_expires_2027
  id = "b/acme-logs roles/storage.objectCreator serviceAccount:sink@acme-prod.iam.gserviceaccount.com expires_2027"
}

# b/acme-logs roles/storage.legacyBucketOwner projectOwner:acme-prod: left out by default, would import as "b/acme-logs roles/storage.legacyBucketOwner projectOwner:acme-prod": the legacy project role Cloud Storage grants every bucket (projectOwner, projectEditor, projectViewer); select it to import it
# b/acme-prod_cloudbuild roles/storage.objectViewer user:ana@acme.example: left out by default, would import as "b/acme-prod_cloudbuild roles/storage.objectViewer user:ana@acme.example": a grant on the bucket Cloud Build creates, as <project>_cloudbuild, for the sources gcloud builds submit uploads
# b/gcf-v2-sources-123-europe-west2 roles/storage.admin user:ana@acme.example: left out by default, would import as "b/gcf-v2-sources-123-europe-west2 roles/storage.admin user:ana@acme.example": a grant on a bucket Cloud Functions, Cloud Run or Dataproc creates for its own use
# b/acme-logs roles/storage.objectViewer deleted:user:bob@acme.example?uid=1: left out by default, would import as "b/acme-logs roles/storage.objectViewer deleted:user:bob@acme.example?uid=1": a grant to a deleted principal, which no longer has it; select it to import it
