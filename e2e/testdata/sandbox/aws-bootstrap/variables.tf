variable "region" {
  description = "The sandbox's region: AWS_REGION. IAM is global; the roles are made through this one."
  type        = string
  default     = "eu-west-2"
}

variable "github_repository" {
  description = "The repository whose sandbox environment signs in as the roles, as owner/name, for the gh commands the outputs print."
  type        = string
  default     = "arkwarden-io/arkwarden-import"
}

variable "github_subject" {
  description = "The subject of the GitHub OIDC tokens the roles trust: the sandbox environment's jobs. The repository uses immutable subjects, with the owner's and the repository's IDs."
  type        = string
  default     = "repo:arkwarden-io@364751523/arkwarden-import@1483232484:environment:sandbox"

  validation {
    condition     = can(regex("^repo:[A-Za-z0-9_.-]+@[0-9]+/[A-Za-z0-9_.-]+@[0-9]+:environment:[^*?]+$", var.github_subject))
    error_message = "Name one environment of one repository, with the owner's and the repository's IDs and no wildcard: repo:<owner>@<ID>/<repository>@<ID>:environment:<name>."
  }
}

variable "cleanup_ref" {
  description = "The only ref the sandbox-cleanup environment's tokens are trusted from: the scheduled clean-up deploys from main alone, and the role checks the token's ref, so that a branch's copy of the workflow can't use the environment even if its deployment branches aren't limited to main."
  type        = string
  default     = "refs/heads/main"
}

variable "cleanup_workflow" {
  description = "The workflow file, in the repository, that the sandbox-cleanup environment's tokens are trusted in, as it is on cleanup_ref (the token's job_workflow_ref): another workflow that names the environment is refused."
  type        = string
  default     = ".github/workflows/sandbox-leftovers.yml"
}

variable "create_github_oidc_provider" {
  description = "Whether to create the account's GitHub Actions OIDC provider. An account has one: leave false when it already has."
  type        = bool
  default     = false
}

variable "github_cleanup_subject" {
  description = "The subject of the GitHub OIDC tokens the fixture role also trusts: the sandbox-cleanup environment's jobs, the scheduled clean-up (sandbox-leftovers.yml), which deploys from main alone and needs no approval."
  type        = string
  default     = "repo:arkwarden-io@364751523/arkwarden-import@1483232484:environment:sandbox-cleanup"

  validation {
    condition     = can(regex("^repo:[A-Za-z0-9_.-]+@[0-9]+/[A-Za-z0-9_.-]+@[0-9]+:environment:[^*?]+$", var.github_cleanup_subject))
    error_message = "Name one environment of one repository, with the owner's and the repository's IDs and no wildcard: repo:<owner>@<ID>/<repository>@<ID>:environment:<name>."
  }
}
