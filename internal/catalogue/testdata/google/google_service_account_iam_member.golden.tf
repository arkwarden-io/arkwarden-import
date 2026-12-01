# google_service_account_iam_member, from data/google/iam.yaml

import {
  to = google_service_account_iam_member.deployer_ops_iam_serviceAccountUser
  id = "projects/acme-prod/serviceAccounts/deployer@acme-prod.iam.gserviceaccount.com roles/iam.serviceAccountUser group:ops@acme.example"
}

import {
  to = google_service_account_iam_member.deployer_shop_iam_workloadIdentityUser
  id = "projects/acme-prod/serviceAccounts/deployer@acme-prod.iam.gserviceaccount.com roles/iam.workloadIdentityUser principalSet://iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/gh/attribute.repository/acme/shop"
}

# projects/acme-prod/serviceAccounts/123456789012-compute@developer.gserviceaccount.com roles/iam.serviceAccountUser user:ana@acme.example: left out by default, would import as "projects/acme-prod/serviceAccounts/123456789012-compute@developer.gserviceaccount.com roles/iam.serviceAccountUser user:ana@acme.example": a grant on the Compute Engine or App Engine default service account, which Google Cloud creates and the import leaves out by default
