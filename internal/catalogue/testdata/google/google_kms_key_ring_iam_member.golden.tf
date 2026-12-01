# google_kms_key_ring_iam_member, from data/google/iam.yaml

import {
  to = google_kms_key_ring_iam_member.app_security_cloudkms_admin
  id = "acme-prod/europe-west2/app roles/cloudkms.admin group:security@acme.example"
}

# acme-prod/europe-west2/app roles/cloudkms.serviceAgent serviceAccount:service-1@gcp-sa-cloudkms.iam.gserviceaccount.com: left out by default, would import as "acme-prod/europe-west2/app roles/cloudkms.serviceAgent serviceAccount:service-1@gcp-sa-cloudkms.iam.gserviceaccount.com": a service agent role, which Google Cloud grants a service's agent itself; select it to import it
