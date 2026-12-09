# A resource the Google Cloud incremental test adds to what testdata/google
# creates in floci-gcp once the first import is done, for --incremental to
# add to the root.

terraform {
  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "8.12.0"
    }
  }
}

provider "google" {
  project = "arkwarden-import-e2e"
  region  = "us-central1"

  add_terraform_attribution_label = false
}

resource "google_pubsub_topic" "added" {
  name = "arkwarden-import-e2e-added"
}
