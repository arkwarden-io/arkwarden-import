// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// IamLister lists the IAM users, groups, customer-managed policies,
// roles and instance profiles of the account, with what hangs off them
// (service iam). IAM is global, so it runs once, in the global
// pseudo-region.
type IamLister struct {
	Service
	// parts gathers the users whose access keys failed to list, and the
	// policies and instance profiles whose tags failed to read.
	parts harvest.Parts
}

// List lists the account's IAM resources section by section: users,
// groups, policies, roles, instance profiles. Users, groups, policies and
// roles, with their inline policies, policy attachments and group
// memberships, all come from the account's authorization details, a few
// pages for the whole account rather than a few lists per user, group and
// role; only access keys are still listed user by user. The details and
// the instance profiles are each listed on their own: a list that fails
// leaves out only its kind, and the listing reads as partial (see
// listKinds), so that a failed list never passes for an empty one; both
// failing fails the service. Access keys that can't be listed are left out
// from the first failure on, which makes the listing partial as well; the
// one exception is a user deleted between the details that named it and the
// listing of its access keys (see iamGone). Users and roles come with their
// tags; the details and the lists of policies and instance profiles carry
// none, so those are read one call each (see iamTags), and one that fails
// to read, other than for want of permission, leaves the listing partial.
func (g *IamLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *IamLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := iam.NewFromConfig(config)
	g.Resources = nil

	return listKinds(&g.parts,
		// Users, groups, policies and roles come from one list, whose
		// failure leaves all four out: none of them is read without it.
		kindList{"authorization details", func() error {
			details, err := g.getAuthorizationDetails(client)
			if err != nil {
				return err
			}
			g.addUsers(client, details.users)
			g.addGroups(details.groups)
			g.addPolicies(client, details.policies)
			g.addRoles(details.roles)
			return nil
		}},
		kindList{"instance profiles", func() error { return g.getInstanceProfiles(client) }},
	)
}

// iamTags reads the tags of n resources of one type, one call each, a few
// at a time, and returns them in the resources' order: none for a resource
// whose tags it can't read, which it gathers as a failure of what(i), or
// for one deleted since it was listed, or one it isn't allowed to read the
// tags of, which is no failure: its tags are unread, and it says so. Other
// errors fail. Types the import leaves out whatever is listed are not read
// at all.
func (g *IamLister) iamTags(typ string, n int, what func(i int) string, read func(i int) ([]iamtypes.Tag, error)) [][]iamtypes.Tag {
	tags := make([][]iamtypes.Tag, n)
	if !g.Wants(typ) {
		return tags
	}
	failures := make([]harvest.Parts, n)
	var denied atomic.Int32
	inParallel(n, resourceParallel, func(i int) {
		var err error
		tags[i], err = read(i)
		if isAccessDenied(err) {
			// A role that may list the resources but not read their tags has
			// them unread: no resource is left out, so the listing isn't partial.
			denied.Add(1)
			tags[i] = nil
			return
		}
		failures[i].Add(awsCodes, "tags of "+what(i), err)
	})
	if n := denied.Load(); n > 0 {
		logging.Warnf("aws: iam: not allowed to read the tags of %d %s, so selection rules and owner detection don't see them", n, typ)
	}
	for i := range failures {
		g.parts.Merge(&failures[i])
	}
	return tags
}

// iamGone reports whether err says that the user whose access keys were
// being listed no longer exists: it was deleted after the details that
// named it, so there is nothing of it left to import.
func iamGone(err error) bool {
	var gone *iamtypes.NoSuchEntityException
	return errors.As(err, &gone)
}

// eachIamPage calls visit with every page of pages, in order, and stops
// at the first error, its own or visit's. A paginator does not move on
// after an error, so asking it again would request the same page forever.
func eachIamPage[O any](ctx context.Context, pages pager[O, iam.Options], visit func(page O) error) error {
	for page, err := range pagesOf(ctx, pages) {
		if err != nil {
			return err
		}
		if err := visit(page); err != nil {
			return err
		}
	}
	return nil
}

// add records one IAM resource. Nil attributes are recorded as none, an
// empty map, as later steps add to a resource's attributes.
func (g *IamLister) add(id, name, resourceType string, attributes map[string]string) {
	if attributes == nil {
		attributes = map[string]string{}
	}
	g.Resources = append(g.Resources, harvest.Record(id, name, resourceType, "aws", attributes))
}

// iamAuthorizationDetails is every page of the account's authorization
// details put together: its users, groups, customer-managed policies and
// roles, each with its inline policies and policy attachments.
type iamAuthorizationDetails struct {
	users    []iamtypes.UserDetail
	groups   []iamtypes.GroupDetail
	policies []iamtypes.ManagedPolicyDetail
	roles    []iamtypes.RoleDetail
}

// iamPageSize is the most items IAM answers a list with; without it, IAM
// answers 100 at a time.
const iamPageSize = 1000

// getAuthorizationDetails reads the account's authorization details, all
// pages of them, leaving out the AWS managed policies, which exist in every
// account and are not imported. A page mixes users, groups, policies and
// roles, so all pages are read before anything is recorded, to record them
// kind by kind. Each page holds the most IAM allows, iamPageSize.
func (g *IamLister) getAuthorizationDetails(client *iam.Client) (iamAuthorizationDetails, error) {
	var details iamAuthorizationDetails
	input := &iam.GetAccountAuthorizationDetailsInput{Filter: []iamtypes.EntityType{
		iamtypes.EntityTypeUser,
		iamtypes.EntityTypeGroup,
		iamtypes.EntityTypeLocalManagedPolicy,
		iamtypes.EntityTypeRole,
	}, MaxItems: aws.Int32(iamPageSize)}
	pages := iam.NewGetAccountAuthorizationDetailsPaginator(client, input, stopOnDuplicateToken)
	err := eachIamPage(g.Context(), pages, func(page *iam.GetAccountAuthorizationDetailsOutput) error {
		details.users = append(details.users, page.UserDetailList...)
		details.groups = append(details.groups, page.GroupDetailList...)
		details.policies = append(details.policies, page.Policies...)
		details.roles = append(details.roles, page.RoleDetailList...)
		return nil
	})
	return details, err
}

// addUsers records every user by its user name, which Terraform imports
// it by, each followed by its inline policies (as <user>:<policy>), its
// policy attachments (as <user>/<policy ARN>), its group memberships (as
// <user>/<group>) and its access keys, the one list read user by user. A
// user deleted before its access keys are listed is logged and its keys
// left out. When the access keys of a user fail to list, for any other
// reason, the users stay, with no access keys from that user on, and the
// failure goes to the lister's parts: the next users' lists would most
// likely fail the same way, so they aren't asked.
func (g *IamLister) addUsers(client *iam.Client, users []iamtypes.UserDetail) {
	keysFailed := false
	for _, user := range users {
		name := aws.ToString(user.UserName)
		g.add(name, name, "aws_iam_user", withIamTags(map[string]string{"force_destroy": "false"}, user.Tags))
		for _, policy := range user.UserPolicyList {
			inline := aws.ToString(policy.PolicyName)
			// A user name may hold an @, as an email address does; the
			// name leaves it out.
			g.add(name+":"+inline, strings.ReplaceAll(name+"_"+inline, "@", ""), "aws_iam_user_policy", nil)
		}
		for _, policy := range user.AttachedManagedPolicies {
			arn := aws.ToString(policy.PolicyArn)
			g.add(name+"/"+arn, name+"_"+aws.ToString(policy.PolicyName), "aws_iam_user_policy_attachment",
				map[string]string{"user": name, "policy_arn": arn})
		}
		for _, group := range user.GroupList {
			id := name + "/" + group
			g.add(id, id, "aws_iam_user_group_membership", map[string]string{
				"user":     name,
				"groups.#": "1",
				"groups.0": group,
			})
		}
		// One call per user, for keys the default selection leaves out.
		if keysFailed || !g.Wants("aws_iam_access_key") {
			continue
		}
		if err := g.listUserAccessKeys(client, name); err != nil {
			if iamGone(err) {
				logging.Warnf("aws: iam: access keys of user %s: it no longer exists; leaving them out: %v", name, err)
			} else {
				keysFailed = g.parts.Add(awsCodes, "access keys of user "+name, err)
			}
		}
	}
}

// listUserAccessKeys records the access keys of user by key ID.
func (g *IamLister) listUserAccessKeys(client *iam.Client, user string) error {
	pages := iam.NewListAccessKeysPaginator(client, &iam.ListAccessKeysInput{UserName: aws.String(user)}, stopOnDuplicateToken)
	return eachIamPage(g.Context(), pages, func(page *iam.ListAccessKeysOutput) error {
		for _, key := range page.AccessKeyMetadata {
			id := aws.ToString(key.AccessKeyId)
			g.add(id, id, "aws_iam_access_key", map[string]string{"user": user})
		}
		return nil
	})
}

// addGroups records every group, each followed by its inline policies (as
// <group>:<policy>) and its policy attachments (as <group>/<policy ARN>),
// AWS managed or not.
func (g *IamLister) addGroups(groups []iamtypes.GroupDetail) {
	for _, group := range groups {
		name := aws.ToString(group.GroupName)
		g.add(name, name, "aws_iam_group", nil)
		for _, policy := range group.GroupPolicyList {
			inline := aws.ToString(policy.PolicyName)
			g.add(name+":"+inline, name+"_"+inline, "aws_iam_group_policy", nil)
		}
		for _, policy := range group.AttachedManagedPolicies {
			arn := aws.ToString(policy.PolicyArn)
			g.add(name+"/"+arn, name+"_"+aws.ToString(policy.PolicyName), "aws_iam_group_policy_attachment",
				map[string]string{"group": name, "policy_arn": arn})
		}
	}
}

// addPolicies records the customer-managed policies by ARN, with their
// tags, which the details leave out: ListPolicyTags, one call a policy.
func (g *IamLister) addPolicies(client *iam.Client, policies []iamtypes.ManagedPolicyDetail) {
	tags := g.iamTags("aws_iam_policy", len(policies),
		func(i int) string { return "policy " + aws.ToString(policies[i].Arn) },
		func(i int) ([]iamtypes.Tag, error) {
			var tags []iamtypes.Tag
			pages := iam.NewListPolicyTagsPaginator(client, &iam.ListPolicyTagsInput{PolicyArn: policies[i].Arn}, stopOnDuplicateToken)
			err := eachIamPage(g.Context(), pages, func(tagPage *iam.ListPolicyTagsOutput) error {
				tags = append(tags, tagPage.Tags...)
				return nil
			})
			return tags, err
		})
	for i, policy := range policies {
		g.add(aws.ToString(policy.Arn), aws.ToString(policy.PolicyName), "aws_iam_policy", withIamTags(nil, tags[i]))
	}
}

// addRoles records every role, each followed by its inline policies (as
// <role>:<policy>) and its policy attachments (as <role>/<policy ARN>), AWS
// managed or not. Service-linked roles are recorded too; the catalogue
// leaves them out of the default selection.
func (g *IamLister) addRoles(roles []iamtypes.RoleDetail) {
	for _, role := range roles {
		name := aws.ToString(role.RoleName)
		g.add(name, name, "aws_iam_role", withIamTags(nil, role.Tags))
		for _, policy := range role.RolePolicyList {
			inline := aws.ToString(policy.PolicyName)
			g.add(name+":"+inline, name+"_"+inline, "aws_iam_role_policy", nil)
		}
		for _, policy := range role.AttachedManagedPolicies {
			arn := aws.ToString(policy.PolicyArn)
			g.add(name+"/"+arn, name+"_"+aws.ToString(policy.PolicyName), "aws_iam_role_policy_attachment",
				map[string]string{"role": name, "policy_arn": arn})
		}
	}
}

// getInstanceProfiles records every instance profile by name, iamPageSize
// to a page, each page with the tags of its profiles, which the list leaves
// out: ListInstanceProfileTags, one call a profile.
func (g *IamLister) getInstanceProfiles(client *iam.Client) error {
	pages := iam.NewListInstanceProfilesPaginator(client, &iam.ListInstanceProfilesInput{MaxItems: aws.Int32(iamPageSize)}, stopOnDuplicateToken)
	return eachIamPage(g.Context(), pages, func(page *iam.ListInstanceProfilesOutput) error {
		tags := g.iamTags("aws_iam_instance_profile", len(page.InstanceProfiles),
			func(i int) string {
				return "instance profile " + aws.ToString(page.InstanceProfiles[i].InstanceProfileName)
			},
			func(i int) ([]iamtypes.Tag, error) {
				var tags []iamtypes.Tag
				pages := iam.NewListInstanceProfileTagsPaginator(client, &iam.ListInstanceProfileTagsInput{InstanceProfileName: page.InstanceProfiles[i].InstanceProfileName}, stopOnDuplicateToken)
				err := eachIamPage(g.Context(), pages, func(tagPage *iam.ListInstanceProfileTagsOutput) error {
					tags = append(tags, tagPage.Tags...)
					return nil
				})
				return tags, err
			})
		for i, profile := range page.InstanceProfiles {
			name := aws.ToString(profile.InstanceProfileName)
			g.add(name, name, "aws_iam_instance_profile", withIamTags(map[string]string{"name": name}, tags[i]))
		}
		return nil
	})
}

// withIamTags adds an IAM resource's tags to attributes as tags.<key>
// (a user's and a role's come with the authorization details at no extra
// call, a policy's and an instance profile's from calls of their own), so
// that the default selection sees them before generating anything, such
// as a ManagedBy tag (see engine.OwnerTags.OwnedBy). It returns
// attributes, or a new map when that is nil.
func withIamTags(attributes map[string]string, tags []iamtypes.Tag) map[string]string {
	if attributes == nil {
		attributes = map[string]string{}
	}
	for _, tag := range tags {
		attributes["tags."+aws.ToString(tag.Key)] = aws.ToString(tag.Value)
	}
	return attributes
}
