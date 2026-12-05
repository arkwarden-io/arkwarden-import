# The role's GitHub Actions trust: subjects match exactly, and a pattern, or
# a pull request's workflow, is refused: the role reads configuration that
# can hold secrets.
# Planned against a mock provider, so it needs no AWS account.

mock_provider "aws" {
  # A policy the provider accepts; the tests read the statements given.
  mock_data "aws_iam_policy_document" {
    defaults = {
      json = "{\"Version\":\"2012-10-17\",\"Statement\":[]}"
    }
  }

  mock_data "aws_partition" {
    defaults = {
      partition = "aws"
    }
  }

  mock_data "aws_iam_openid_connect_provider" {
    defaults = {
      arn = "arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com"
    }
  }
}

run "exact_subjects_match_exactly" {
  command = plan

  variables {
    github_oidc_subjects = [
      "repo:acme/infra:ref:refs/heads/main",
      "repo:acme/infra:ref:refs/tags/v1.2.0",
      "repo:acme/infra:environment:production",
    ]
  }

  assert {
    condition = alltrue([
      for s in data.aws_iam_policy_document.trust.statement : alltrue([
        for c in s.condition : c.test == "StringEquals" && toset(c.values) == toset(["repo:acme/infra:ref:refs/heads/main", "repo:acme/infra:ref:refs/tags/v1.2.0", "repo:acme/infra:environment:production"])
        if c.variable == "token.actions.githubusercontent.com:sub"
      ])
    ])
    error_message = "The exact subjects aren't matched with StringEquals."
  }

  assert {
    condition     = [for s in data.aws_iam_policy_document.trust.statement : s.sid] == ["AllowGitHubActions"]
    error_message = "The trust policy should have one statement, with exact subjects."
  }
}

run "owner_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:*:*"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "repository_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/*:ref:refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "branch_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/infra:ref:refs/heads/*"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "environment_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/infra:environment:prod?"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "other_claim_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/infra:job_workflow_ref:acme/infra/.github/workflows/import.yml@refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

# GitHub's immutable subjects name the owner and the repository with their
# IDs, as repo:<owner>@<owner ID>/<repository>@<repository ID>:...
run "immutable_subjects_accepted" {
  command = plan

  variables {
    github_oidc_subjects = [
      "repo:acme@123456/infra@456789:ref:refs/heads/main",
      "repo:acme@123456/infra@456789:environment:production",
    ]
  }

  assert {
    condition = alltrue([
      for s in data.aws_iam_policy_document.trust.statement : alltrue([
        for c in s.condition : c.test == "StringEquals" && toset(c.values) == toset(["repo:acme@123456/infra@456789:ref:refs/heads/main", "repo:acme@123456/infra@456789:environment:production"])
        if c.variable == "token.actions.githubusercontent.com:sub"
      ])
    ])
    error_message = "The immutable subjects aren't matched exactly."
  }
}

run "immutable_owner_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@*/infra@456789:ref:refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_repository_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/*:ref:refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_id_not_a_number_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/infra@45678?:ref:refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_owner_id_alone_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/infra:ref:refs/heads/main"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_branch_wildcard_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/infra@456789:ref:refs/heads/*"]
  }

  expect_failures = [var.github_oidc_subjects]
}

# The role reads configuration that can hold secrets (Lambda environment
# variables, SSM String parameters, Glue connections): a pull request's
# workflow runs code its author proposes, so it, and every workflow of a
# repository, are refused, as aws-drift refuses them.
run "pull_request_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/infra:pull_request"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_pull_request_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/infra@456789:pull_request"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "repository_pattern_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme/infra:*"]
  }

  expect_failures = [var.github_oidc_subjects]
}

run "immutable_repository_pattern_refused" {
  command = plan

  variables {
    github_oidc_subjects = ["repo:acme@123456/infra@456789:*"]
  }

  expect_failures = [var.github_oidc_subjects]
}
