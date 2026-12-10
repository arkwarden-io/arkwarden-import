# What ArkWarden Diagram's own Google Cloud sandbox workflow (sandbox-google.yml in
# the ArkWarden Diagram repository) needs in the project, off unless
# diagram_enabled is set: ArkWarden Diagram applies and destroys the Google
# Cloud plans its emit gate generates, in this project, as a service
# account of its own, which only that repository's sandbox environment
# can sign in as. Nothing here changes arkwarden-import's own pool, provider or
# service accounts, which keep their conditions, and none of arkwarden-import's
# service accounts trusts it.
#
# - arkwarden-diagram-github, a workload identity pool of its own, with a provider
#   that accepts the GitHub OIDC tokens of one subject: the ArkWarden Diagram
#   repository's sandbox environment, by the repository's and its owner's
#   immutable IDs, in a job of that workflow file on main that a person
#   started (workflow_dispatch). No other repository, fork, branch,
#   environment, workflow or trigger gets in, whatever its name;
# - arkwarden-diagram-ci-sandbox, a service account that creates and destroys the
#   plans' resources, with the predefined roles that manage their kinds of
#   resources in the project, and nothing else. No role of it can change a
#   workload identity pool, a service account's IAM policy or disable an
#   API, and it can change the project's IAM policy only for the six roles
#   its plans grant their own service accounts (see
#   diagram_grantable_roles).
#
# What the service account can still do, because Google Cloud can't limit
# it (README, "ArkWarden Diagram's sandbox in the second Google Cloud project"):
# - Service Account User, Creator and Deleter hold for every service
#   account in the project, arkwarden-import's too: no IAM condition can name
#   them (a service account has no resource name in a condition), and a
#   tag condition (resource.matchTag) is not used because Google's
#   documentation does not say that iam.serviceAccounts.actAs and
#   iam.serviceAccounts.delete evaluate a service account's tags: a
#   condition that silently did not apply would look like a guard and be
#   none. So the sandbox project must hold no service account with Editor
#   or Owner (the README's first step, and the workflow's preflight checks
#   it on every run).
# - The condition on Project IAM Admin limits which roles a request grants
#   or revokes (iam.googleapis.com/modifiedGrantsByRole), and nothing
#   else: it names no recipient, so any of the six roles can be granted to
#   any principal, allUsers and allAuthenticatedUsers included unless the
#   project's organisation policy (iam.allowedPolicyMemberDomains) stops it
#   (none can in a project outside an organisation); and a request that
#   changes only the audit configuration modifies no role, so it passes the
#   condition. Google Cloud has no supported attribute to close either.

locals {
  diagram = var.diagram_enabled ? 1 : 0

  # The one subject the provider and the service account's binding accept:
  # the sandbox environment's, in the repository's immutable form, which
  # carries the owner's and the repository's IDs (the repository uses
  # immutable subjects: gh api repos/<repository>/actions/oidc/customization/sub).
  diagram_subject = "repo:${split("/", var.diagram_repository)[0]}@${var.diagram_repository_owner_id}/${split("/", var.diagram_repository)[1]}@${var.diagram_repository_id}:environment:${var.diagram_environment}"

  # The ArkWarden Diagram service account's roles: the narrowest predefined roles
  # that create and delete the kinds of resources the four plans hold
  # (scripts/emit-plans.ts in the ArkWarden Diagram repository). Google Cloud
  # can't limit a role to names under a prefix, so they apply to the
  # whole project, which is why the sandbox should have a project of its
  # own, as the fixture's do.
  diagram_roles = toset([
    # Reading and using services (a plan reads a service's state, and a
    # service agent is generated through it). Enabling is the custom role
    # below, which can't disable: Service Usage Admin could turn off the
    # APIs the sign-in uses (sts, iamcredentials).
    "roles/serviceusage.serviceUsageConsumer",
    # Networks, subnetworks, routers and NAT, addresses, the load balancer
    # (forwarding rules, proxies, URL maps, backend services and buckets,
    # network endpoint groups), but not firewall rules or certificates.
    "roles/compute.networkAdmin",
    # Firewall rules, Cloud Armor security policies, TLS policies and
    # managed certificates.
    "roles/compute.securityAdmin",
    # The virtual machine and its disk.
    "roles/compute.instanceAdmin.v1",
    # The private service connection Cloud SQL and Memorystore use.
    "roles/servicenetworking.networksAdmin",
    # The GKE cluster and its node pool.
    "roles/container.admin",
    # Cloud Run services and, as the plans grant roles/run.invoker on
    # them, their IAM policies: Cloud Run Developer can't.
    "roles/run.admin",
    # The function, whose Cloud Run service Cloud Functions creates and
    # deletes itself.
    "roles/cloudfunctions.developer",
    # The managed zone and its record set.
    "roles/dns.admin",
    # Topics and subscriptions, without the IAM policies on them.
    "roles/pubsub.editor",
    # Buckets and their IAM policies: no narrower predefined role creates
    # and deletes them.
    "roles/storage.admin",
    # Cloud SQL instances, databases and users.
    "roles/cloudsql.admin",
    # BigQuery datasets: Data Editor can't delete a dataset.
    "roles/bigquery.dataOwner",
    # The Memorystore instance.
    "roles/redis.admin",
    # The Firestore database.
    "roles/datastore.owner",
    # Secrets (the plans create none with a version) and their key.
    "roles/secretmanager.admin",
    "roles/cloudkms.admin",
    # The log bucket's configuration.
    "roles/logging.configWriter",
    # The alert policy and its notification channel.
    "roles/monitoring.alertPolicyEditor",
    "roles/monitoring.notificationChannelEditor",
    # Service accounts: create, read and delete them, but neither create
    # keys for them nor change who may use them, as serviceAccountAdmin
    # could.
    "roles/iam.serviceAccountCreator",
    "roles/iam.serviceAccountDeleter",
    "roles/iam.serviceAccountViewer",
    # Attaching the plans' service accounts to the virtual machine, the
    # nodes, Cloud Run, the function and the build. Google Cloud can't
    # limit it to service accounts by name, so it holds for every service
    # account in the project, arkwarden-import's too (see the README).
    "roles/iam.serviceAccountUser",
    # Reading what planning reads: the project, and its IAM policy.
    "roles/iam.securityReviewer",
    "roles/viewer",
  ])

  # The roles the plans grant their own service accounts in the project's
  # IAM policy (log, metric and Artifact Registry reading, and Cloud SQL
  # client and instance user). The ArkWarden Diagram account may change the
  # project's IAM policy for these alone: a request that grants or
  # revokes any other role is refused, so it can't grant itself or
  # anyone else more, or take anyone's roles away.
  diagram_grantable_roles = [
    "roles/artifactregistry.reader",
    "roles/cloudsql.client",
    "roles/cloudsql.instanceUser",
    "roles/logging.logWriter",
    "roles/monitoring.metricWriter",
    "roles/monitoring.viewer",
  ]

  # What the token's job_workflow_ref is: the workflow file at the
  # branch the provider accepts, nothing before or after it.
  diagram_workflow_ref = "${var.diagram_repository}/${var.diagram_workflow}@${var.diagram_workflow_branch}"
}

# Enabling the APIs the plans ask for (google_project_service, which the
# plans set to stay enabled on destroy), but not disabling one.
resource "google_project_iam_custom_role" "diagram_service_enabler" {
  count = local.diagram

  role_id     = "arkwardenDiagramServiceEnabler"
  title       = "ArkWarden Diagram service enabler"
  description = "Enable APIs, and nothing else: no disabling, so the APIs the sign-in uses stay on."
  project     = var.project_id
  permissions = ["serviceusage.services.enable"]
}

resource "google_iam_workload_identity_pool" "diagram" {
  count = local.diagram

  workload_identity_pool_id = var.diagram_pool_id
  display_name              = "ArkWarden Diagram GitHub"
  description               = "GitHub Actions jobs of the ArkWarden Diagram sandbox environment."

  depends_on = [google_project_service.enabled]
}

# Accepts the tokens of one job: the ArkWarden Diagram repository's sandbox
# environment, by the repository's and its owner's immutable IDs, running
# the sandbox workflow file as it is on the main branch, started by hand
# (workflow_dispatch), and no others.
resource "google_iam_workload_identity_pool_provider" "diagram" {
  count = local.diagram

  workload_identity_pool_id          = google_iam_workload_identity_pool.diagram[0].workload_identity_pool_id
  workload_identity_pool_provider_id = "github-actions"
  display_name                       = "GitHub Actions"
  description                        = "GitHub's OIDC tokens for the ${var.diagram_environment} environment of ${var.diagram_repository}."

  attribute_mapping = {
    "google.subject"                = "assertion.sub"
    "attribute.repository_id"       = "assertion.repository_id"
    "attribute.repository_owner_id" = "assertion.repository_owner_id"
    "attribute.environment"         = "assertion.environment"
    "attribute.event_name"          = "assertion.event_name"
  }
  attribute_condition = join(" && ", [
    "assertion.repository_id == '${var.diagram_repository_id}'",
    "assertion.repository_owner_id == '${var.diagram_repository_owner_id}'",
    "assertion.environment == '${var.diagram_environment}'",
    "assertion.sub == '${local.diagram_subject}'",
    "assertion.job_workflow_ref == '${local.diagram_workflow_ref}'",
    "assertion.event_name == 'workflow_dispatch'",
  ])

  oidc {
    issuer_uri = local.github_issuer
  }
}

# Creates and destroys what the ArkWarden Diagram plans hold.
resource "google_service_account" "diagram" {
  count = local.diagram

  account_id   = "arkwarden-diagram-ci-sandbox"
  display_name = "ArkWarden Diagram CI sandbox"
  description  = "ArkWarden Diagram sandbox: creates and destroys what its Google Cloud plans hold."

  depends_on = [google_project_service.enabled]
}

resource "google_project_iam_member" "diagram_service_enabler" {
  count = local.diagram

  project = var.project_id
  role    = google_project_iam_custom_role.diagram_service_enabler[0].id
  member  = google_service_account.diagram[0].member
}

resource "google_project_iam_member" "diagram" {
  # checkov:skip=CKV_GCP_117:roles/viewer is the read-only access planning needs, granted on purpose
  # checkov:skip=CKV_GCP_49:serviceAccountUser, Creator and Deleter can't be limited to the plans' service accounts by name, and the sandbox project holds nothing else
  # checkov:skip=CKV_GCP_41:serviceAccountUser at the project is what attaching the plans' service accounts takes, in a project of its own
  for_each = var.diagram_enabled ? local.diagram_roles : toset([])

  project = var.project_id
  role    = each.value
  member  = google_service_account.diagram[0].member
}

# Changing the project's IAM policy, for the roles above alone.
resource "google_project_iam_member" "diagram_iam" {
  count = local.diagram

  project = var.project_id
  role    = "roles/resourcemanager.projectIamAdmin"
  member  = google_service_account.diagram[0].member

  condition {
    title       = "arkwarden-diagram-sandbox-grantable-roles"
    description = "Only the roles the ArkWarden Diagram plans grant their own service accounts."
    expression  = "api.getAttribute('iam.googleapis.com/modifiedGrantsByRole', []).hasOnly([${join(", ", formatlist("'%s'", local.diagram_grantable_roles))}])"
  }
}

# The sandbox environment's jobs, of that workflow, may impersonate the
# service account: the binding names the environment's one subject, as
# the fixture's does, and the provider has already refused every other
# token.
resource "google_service_account_iam_member" "diagram_github" {
  count = local.diagram

  service_account_id = google_service_account.diagram[0].name
  role               = "roles/iam.workloadIdentityUser"
  member             = "principal://iam.googleapis.com/${google_iam_workload_identity_pool.diagram[0].name}/subject/${local.diagram_subject}"
}
