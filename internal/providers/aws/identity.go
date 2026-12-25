// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// profileName matches a shared-configuration profile's name.
var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@+=,-]{0,127}$`)

// roleReference matches a role ARN, whose account is an account ID or
// {account}, or a role's name, which may have a path.
var roleReference = regexp.MustCompile(`^(arn:aws[a-z-]*:iam::([0-9]{12}|\{account\}):role/[\w+=,.@/-]+|[\w+=,.@][\w+=,.@/-]{0,511})$`)

// IdentityKeys are the keys of an environment's aws section, beside
// accounts, that name the identity its accounts are read with: profile,
// the shared-configuration profile whose credentials the import uses
// (as --profile does, SSO and MFA included), and assume_role, the role to
// assume in each account, as a role ARN or a role name in the account
// (as --assume-role does). Neither is a secret.
func IdentityKeys() []harvest.IdentityKey {
	return []harvest.IdentityKey{
		{Key: "profile", Match: profileName, Format: "a profile name"},
		{Key: "assume_role", Match: roleReference, Format: "a role name or ARN, whose account may be {account}", Check: checkRoleAccounts},
	}
}

// checkRoleAccounts returns why role, an ARN, can't be the role of the
// environment whose accounts are accounts: it is in an account other
// than the one the environment reads, or in one of several.
func checkRoleAccounts(role string, accounts []string) error {
	if !strings.HasPrefix(role, "arn:") || strings.Contains(role, "{account}") {
		return nil
	}
	fields := strings.SplitN(role, ":", 6)
	if len(fields) < 5 {
		return nil
	}
	if len(accounts) != 1 || accounts[0] != fields[4] {
		return fmt.Errorf("%s is in account %s, but the environment reads %s: use {account} in the ARN, or a role name", role, fields[4], strings.Join(accounts, ", "))
	}
	return nil
}

// UseIdentity makes the provider read with an environment's identity (see
// harvest.ProviderWithRootIdentity): its profile's credentials, and, where
// the root's provider block assumes no role, those of its assume_role,
// which it assumes once a run for each profile and role. A block that
// assumes another role than the environment's is an error, as Terraform
// would assume the block's.
func (p *Provider) UseIdentity(ctx context.Context, id harvest.RootIdentity) (map[string]string, error) {
	role := ""
	if name := id.Identity["assume_role"]; name != "" {
		role = RoleARN(name, id.Scope, id.Region)
		if id.RoleARN != "" && id.RoleARN != role {
			return nil, fmt.Errorf("the root's provider block assumes %s, but the environment's assume_role is %s: import it again, or change assume_role", id.RoleARN, role)
		}
	}
	p.region, p.profile, p.roleARN = id.Region, id.Identity["profile"], cmp.Or(role, id.RoleARN)
	p.externalID, _ = id.Settings["external-id"].(string)
	p.sessionName, _ = id.Settings["role-session-name"].(string)
	// The block assumes its role itself, from the profile's credentials,
	// or else the run's own, which Terraform has already.
	terraform := *p
	if id.RoleARN != "" {
		if p.profile == "" {
			return nil, nil
		}
		terraform.roleARN = ""
	}
	cfg, err := terraform.service(ctx).sdkConfig()
	if err != nil {
		return nil, err
	}
	if cfg.Credentials == nil {
		return nil, errors.New("no AWS credentials found")
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	if err != nil {
		return nil, err
	}
	return credentialsEnv(creds), nil
}

// RoleARN returns the role an environment's assume_role names in account:
// an ARN with {account} made account, an ARN as it is, or a role name in
// the account, in the partition region is in (see PartitionOfRegion).
func RoleARN(role, account, region string) string {
	if strings.HasPrefix(role, "arn:") {
		return strings.ReplaceAll(role, "{account}", account)
	}
	return "arn:" + PartitionOfRegion(region) + ":iam::" + account + ":role/" + role
}
