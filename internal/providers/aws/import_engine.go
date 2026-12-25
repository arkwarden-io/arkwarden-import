// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
)

// Scope names the account and region this import covers, for the output
// layout: global for global services such as IAM. It remembers the
// account, and the region the SDK resolved for ProfileRegion, for the
// provider block (see ProviderBlock).
func (p *Provider) Scope(ctx context.Context) (account, region string, err error) {
	service := p.service(ctx)
	config, err := service.sdkConfig()
	if err != nil {
		return "", "", err
	}
	id, err := service.callerAccount(config)
	if err != nil {
		return "", "", fmt.Errorf("find the AWS account: %w", err)
	}
	region = p.region
	switch {
	case IsGlobalRegion(region):
		region = "global"
	case region == ProfileRegion:
		region = config.Region
		p.resolvedRegion = config.Region
	}
	p.account = aws.ToString(id)
	return p.account, region, nil
}

// PartialTypes names the types a region's listing can leave out while
// they exist: an Aurora global cluster is listed in the region of its
// primary cluster only (see RDSLister.listGlobalClusters), which a
// failover moves; and with ARKWARDEN_IMPORT_SQS_PREFIX set, the queues are
// listed by that prefix only (see SqsLister.List).
func (Provider) PartialTypes() []string {
	types := []string{"aws_rds_global_cluster"}
	if _, ok := sqsPrefix(); ok {
		types = append(types, "aws_sqs_queue")
	}
	return types
}

// TerraformEnv gives Terraform the credentials arkwarden-import lists with, as
// resolved from --profile or the environment: an SSO session's, or a
// role's assumed with an MFA code, which Terraform couldn't resolve
// without asking. They are the base credentials: with --assume-role, the
// provider block assumes the role itself (see ProviderBlock). Each call
// returns them fresh, with at least credentialsExpiryWindow left, and the
// importer asks before each plan, so a long root never hands Terraform
// expired ones.
// Without --regions, it also gives the region the profile or environment
// resolves to, which the provider block names too once Scope has run.
func (p *Provider) TerraformEnv(ctx context.Context) (map[string]string, error) {
	service := p.service(ctx)
	creds, err := service.baseCredentials()
	if err != nil {
		return nil, err
	}
	env := credentialsEnv(creds)
	if p.region == ProfileRegion {
		config, err := service.sdkConfig()
		if err != nil {
			return nil, err
		}
		env["AWS_REGION"] = config.Region
	}
	return env, nil
}

// credentialsEnv is creds as Terraform takes them from its environment.
func credentialsEnv(creds aws.Credentials) map[string]string {
	return map[string]string{
		"AWS_ACCESS_KEY_ID":     creds.AccessKeyID,
		"AWS_SECRET_ACCESS_KEY": creds.SecretAccessKey,
		// Empty unless temporary, so that a token from the environment
		// doesn't pair with other keys.
		"AWS_SESSION_TOKEN": creds.SessionToken,
		// The AWS provider prefers a profile to keys from the environment.
		"AWS_PROFILE":         "",
		"AWS_DEFAULT_PROFILE": "",
	}
}

// QueryConfig sets no argument of a list block: a list resource lists the
// region of the provider block, as the provider's other listers do.
func (*Provider) QueryConfig() map[string]string {
	return nil
}

// InQueryScope keeps, of what Terraform's list resources return, the
// resources whose identity has a region in a region's import, and those
// whose identity has none, such as an IAM role's, in the global one: its
// provider block names the partition's home region, whose regional resources that region's
// own import takes, as the other listers have it.
func (p *Provider) InQueryScope(identity map[string]string) bool {
	_, regional := identity["region"]
	return regional != IsGlobalRegion(p.region)
}

// ScopeOfService names the scope the selection file keeps the resources of
// service in, given the scope the call lists in (see Scope): the global
// services are listed once, in the global region, with --regions, and in
// the profile's region without; the services that only work in the home
// region likewise. Naming them by where they live keeps a selection file
// that discover wrote without --regions matching one that an import with it
// reads.
func (Provider) ScopeOfService(service, scope string) string {
	i := strings.LastIndex(scope, "/")
	if i < 0 {
		return scope
	}
	region := scope[i+1:]
	switch {
	case slices.Contains(GlobalServices, service):
		return scope[:i+1] + "global"
	case slices.Contains(EastOnlyServices, service):
		if region == "global" {
			region = GlobalPseudoRegion
		}
		return scope[:i+1] + HomeRegionOf(GlobalRegionOf([]string{region}))
	}
	return scope
}
