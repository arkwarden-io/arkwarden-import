terraform {
  required_version = ">= 1.5.0"

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "= 8.12.0"
    }
    time = {
      source  = "hashicorp/time"
      version = "= 0.14.2"
    }
  }

  # The state lives in a Cloud Storage bucket in the first sandbox
  # project, which state.sh creates and passes to terraform init: Cloud
  # Shell's home directory doesn't last. Both projects' workspaces share
  # it.
  backend "gcs" {}
}
