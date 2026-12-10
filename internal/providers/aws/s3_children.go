// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/workers"
)

// s3NotConfigured are the error codes S3 answers with when a bucket has no
// configuration of the kind asked for. NotImplemented means the endpoint
// doesn't support the feature, so there is nothing to import either.
var s3NotConfigured = map[string]bool{
	"NoSuchLifecycleConfiguration":                   true,
	"NoSuchCORSConfiguration":                        true,
	"NoSuchWebsiteConfiguration":                     true,
	"ServerSideEncryptionConfigurationNotFoundError": true,
	"NoSuchPublicAccessBlockConfiguration":           true,
	"OwnershipControlsNotFoundError":                 true,
	"ObjectLockConfigurationNotFoundError":           true,
	"ReplicationConfigurationNotFoundError":          true,
	"NotImplemented":                                 true,
	// A bucket deleted since it was listed has nothing left to import.
	"NoSuchBucket": true,
}

// s3Probe reports whether a bucket has a part of its configuration that
// the AWS provider manages as a separate resource, imported by bucket name.
type s3Probe func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error)

// s3Probes are the probes of the children the catalogue names for
// aws_s3_bucket, by type.
var s3Probes = map[string]s3Probe{
	"aws_s3_bucket_versioning": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: bucket})
		return err == nil && out.Status != "", err
	},
	"aws_s3_bucket_server_side_encryption_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketEncryption(ctx, &s3.GetBucketEncryptionInput{Bucket: bucket})
		return err == nil && out.ServerSideEncryptionConfiguration != nil && len(out.ServerSideEncryptionConfiguration.Rules) > 0, err
	},
	"aws_s3_bucket_lifecycle_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: bucket})
		return err == nil && len(out.Rules) > 0, err
	},
	"aws_s3_bucket_cors_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: bucket})
		return err == nil && len(out.CORSRules) > 0, err
	},
	"aws_s3_bucket_website_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		_, err := svc.GetBucketWebsite(ctx, &s3.GetBucketWebsiteInput{Bucket: bucket})
		return err == nil, err
	},
	"aws_s3_bucket_logging": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketLogging(ctx, &s3.GetBucketLoggingInput{Bucket: bucket})
		return err == nil && out.LoggingEnabled != nil, err
	},
	"aws_s3_bucket_public_access_block": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetPublicAccessBlock(ctx, &s3.GetPublicAccessBlockInput{Bucket: bucket})
		return err == nil && out.PublicAccessBlockConfiguration != nil, err
	},
	"aws_s3_bucket_accelerate_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketAccelerateConfiguration(ctx, &s3.GetBucketAccelerateConfigurationInput{Bucket: bucket})
		return err == nil && out.Status != "", err
	},
	"aws_s3_bucket_request_payment_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketRequestPayment(ctx, &s3.GetBucketRequestPaymentInput{Bucket: bucket})
		// The bucket owner pays unless configured otherwise.
		return err == nil && out.Payer == s3types.PayerRequester, err
	},
	"aws_s3_bucket_object_lock_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetObjectLockConfiguration(ctx, &s3.GetObjectLockConfigurationInput{Bucket: bucket})
		return err == nil && out.ObjectLockConfiguration != nil && out.ObjectLockConfiguration.ObjectLockEnabled == s3types.ObjectLockEnabledEnabled, err
	},
	"aws_s3_bucket_replication_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketReplication(ctx, &s3.GetBucketReplicationInput{Bucket: bucket})
		return err == nil && out.ReplicationConfiguration != nil && len(out.ReplicationConfiguration.Rules) > 0, err
	},
	"aws_s3_bucket_notification": func(ctx context.Context, svc *s3.Client, bucket *string) (bool, error) {
		out, err := svc.GetBucketNotificationConfiguration(ctx, &s3.GetBucketNotificationConfigurationInput{Bucket: bucket})
		return err == nil && (out.EventBridgeConfiguration != nil || len(out.LambdaFunctionConfigurations) > 0 ||
			len(out.QueueConfigurations) > 0 || len(out.TopicConfigurations) > 0), err
	},
}

// s3Ownership reads the object ownership of one bucket's ownership
// controls, once for all the probes that need it: "" when it has none,
// which leaves ACLs enabled as they were before ownership controls
// existed (ObjectWriter).
type s3Ownership func() (s3types.ObjectOwnership, error)

// s3OwnershipProbe is a probe of a child that depends on the bucket's
// object ownership, which it is given rather than asks for again. It
// returns the ID the child is imported by, or "" when the bucket has none.
type s3OwnershipProbe func(ctx context.Context, svc *s3.Client, bucket *string, ownership s3Ownership) (string, error)

// s3OwnershipProbes are the probes of the children the catalogue names for
// aws_s3_bucket that depend on its object ownership, by type: the
// ownership controls themselves, and its ACL, which is only worth reading
// where ACLs are enabled.
var s3OwnershipProbes = map[string]s3OwnershipProbe{
	"aws_s3_bucket_ownership_controls": func(_ context.Context, _ *s3.Client, bucket *string, ownership s3Ownership) (string, error) {
		value, err := ownership()
		if err != nil || value == "" {
			return "", err
		}
		return aws.ToString(bucket), nil
	},
	"aws_s3_bucket_acl": func(ctx context.Context, svc *s3.Client, bucket *string, ownership s3Ownership) (string, error) {
		// With BucketOwnerEnforced, ACLs are disabled: the bucket has the
		// owner's full control alone, which nothing can change and the
		// provider can't manage, so there is no call to make. With any other
		// ownership, or if it couldn't be read (the ownership controls
		// report that), the ACL is read.
		if value, err := ownership(); err == nil && value == s3types.ObjectOwnershipBucketOwnerEnforced {
			logging.Debugf("aws: s3: bucket %s has ACLs disabled (BucketOwnerEnforced): leaving out its ACL", aws.ToString(bucket))
			return "", nil
		}
		out, err := svc.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: bucket})
		if err != nil {
			return "", err
		}
		if s3DefaultACL(out) {
			logging.Debugf("aws: s3: bucket %s has the default ACL (full control for its owner alone): leaving it out", aws.ToString(bucket))
			return "", nil
		}
		// A canned ACL is imported by name, as "bucket,public-read", so that
		// it is written as acl = "public-read" and not as the grants it
		// stands for; any other, by the bucket alone, as its grants.
		if canned := s3CannedACL(out); canned != "" {
			return aws.ToString(bucket) + "," + canned, nil
		}
		return aws.ToString(bucket), nil
	},
}

// s3DefaultACL reports whether acl is the one a bucket has without any:
// FULL_CONTROL for its owner alone, which importing a separate resource
// would only restate.
func s3DefaultACL(acl *s3.GetBucketAclOutput) bool {
	if len(acl.Grants) != 1 || acl.Owner == nil {
		return false
	}
	grant := acl.Grants[0]
	return grant.Permission == s3types.PermissionFullControl && grant.Grantee != nil &&
		grant.Grantee.Type == s3types.TypeCanonicalUser && aws.ToString(grant.Grantee.ID) == aws.ToString(acl.Owner.ID)
}

// s3CannedACLGrants are the grants of the canned ACLs that give a group
// access to the bucket itself, besides the full control every canned ACL
// gives the bucket's owner, as "group permission", the group by the path of
// its URI after http://acs.amazonaws.com/groups/.
var s3CannedACLGrants = map[string][]string{
	"public-read":        {"global/AllUsers READ"},
	"public-read-write":  {"global/AllUsers READ", "global/AllUsers WRITE"},
	"authenticated-read": {"global/AuthenticatedUsers READ"},
	"log-delivery-write": {"s3/LogDelivery WRITE", "s3/LogDelivery READ_ACP"},
}

// s3CannedACL returns the canned ACL (see s3CannedACLGrants) that has the
// grants of acl and no others, or "" if there is none.
func s3CannedACL(acl *s3.GetBucketAclOutput) string {
	if acl.Owner == nil {
		return ""
	}
	owner := false
	var groups []string
	for _, g := range acl.Grants {
		if g.Grantee == nil {
			return ""
		}
		switch g.Grantee.Type {
		case s3types.TypeCanonicalUser:
			if aws.ToString(g.Grantee.ID) != aws.ToString(acl.Owner.ID) || g.Permission != s3types.PermissionFullControl || owner {
				return ""
			}
			owner = true
		case s3types.TypeGroup:
			groups = append(groups, strings.TrimPrefix(aws.ToString(g.Grantee.URI), "http://acs.amazonaws.com/groups/")+" "+string(g.Permission))
		default:
			return ""
		}
	}
	slices.Sort(groups)
	for canned, want := range s3CannedACLGrants {
		if owner && slices.Equal(groups, slices.Sorted(slices.Values(want))) {
			return canned
		}
	}
	return ""
}

// s3ListProbe lists the names of the configurations of one kind a bucket
// has, of which a bucket may have many: each is a resource of its own,
// imported as "bucket:name".
type s3ListProbe func(ctx context.Context, svc *s3.Client, bucket *string) ([]string, error)

// s3ListPages follows the continuation tokens of a configuration list S3
// pages: page asks for the page at token (nil for the first) and returns
// the names on it, whether the answer is truncated, and the token of the
// next page. A truncated answer without a token, which leaves the rest of
// the list out, and a token that comes back as it was asked, which would
// be asked for forever, are errors, so that neither passes for a full
// list.
func s3ListPages(page func(token *string) (names []string, truncated bool, next *string, err error)) ([]string, error) {
	var names []string
	err := paginateByMarker(func(token *string) (*string, error) {
		got, truncated, next, err := page(token)
		if err != nil {
			return nil, err
		}
		names = append(names, got...)
		if !truncated {
			return nil, nil
		}
		if aws.ToString(next) == "" {
			return nil, errors.New("the list is truncated but gives no continuation token to read the rest with")
		}
		return next, nil
	})
	return names, err
}

// s3ListProbes are the probes of the children the catalogue names for
// aws_s3_bucket that a bucket has any number of, by type. Each is listed
// by the continuation token S3 answers truncated listings with (see
// s3ListPages).
var s3ListProbes = map[string]s3ListProbe{
	"aws_s3_bucket_inventory": func(ctx context.Context, svc *s3.Client, bucket *string) ([]string, error) {
		return s3ListPages(func(token *string) ([]string, bool, *string, error) {
			out, err := svc.ListBucketInventoryConfigurations(ctx, &s3.ListBucketInventoryConfigurationsInput{Bucket: bucket, ContinuationToken: token})
			if err != nil {
				return nil, false, nil, err
			}
			var names []string
			for _, c := range out.InventoryConfigurationList {
				names = append(names, aws.ToString(c.Id))
			}
			return names, aws.ToBool(out.IsTruncated), out.NextContinuationToken, nil
		})
	},
	"aws_s3_bucket_metric": func(ctx context.Context, svc *s3.Client, bucket *string) ([]string, error) {
		return s3ListPages(func(token *string) ([]string, bool, *string, error) {
			out, err := svc.ListBucketMetricsConfigurations(ctx, &s3.ListBucketMetricsConfigurationsInput{Bucket: bucket, ContinuationToken: token})
			if err != nil {
				return nil, false, nil, err
			}
			var names []string
			for _, c := range out.MetricsConfigurationList {
				names = append(names, aws.ToString(c.Id))
			}
			return names, aws.ToBool(out.IsTruncated), out.NextContinuationToken, nil
		})
	},
	"aws_s3_bucket_intelligent_tiering_configuration": func(ctx context.Context, svc *s3.Client, bucket *string) ([]string, error) {
		return s3ListPages(func(token *string) ([]string, bool, *string, error) {
			out, err := svc.ListBucketIntelligentTieringConfigurations(ctx, &s3.ListBucketIntelligentTieringConfigurationsInput{Bucket: bucket, ContinuationToken: token})
			if err != nil {
				return nil, false, nil, err
			}
			var names []string
			for _, c := range out.IntelligentTieringConfigurationList {
				names = append(names, aws.ToString(c.Id))
			}
			return names, aws.ToBool(out.IsTruncated), out.NextContinuationToken, nil
		})
	},
}

// s3ProbeParallel is how many probes of one bucket run at once.
const s3ProbeParallel = 4

// s3ChildrenClient returns the S3 client ChildImports asks with for
// service's configuration: one per configuration of the run, kept with it
// (see runConfigs), rather than one per bucket, so that the client's
// adaptive retry, which slows down once S3 throttles, remembers it from
// one bucket to the next.
func s3ChildrenClient(service *Service) (*s3.Client, error) {
	config, err := service.sdkConfig()
	if err != nil {
		return nil, err
	}
	run, key := service.configs(), service.cacheKey()
	run.mu.Lock()
	defer run.mu.Unlock()
	if c, ok := run.s3Children[key]; ok {
		return c, nil
	}
	c := s3.NewFromConfig(config)
	run.s3Children[key] = c
	return c, nil
}

// ChildImports lists, for an S3 bucket, the separate resources that hold
// the parts of its configuration it has: of the types the catalogue names
// as its children, which carry the settings of the arguments it omits from
// aws_s3_bucket. Other resources have none.
func (p *Provider) ChildImports(ctx context.Context, r harvest.Resource) ([]harvest.Resource, error) {
	entry, ok := p.catalogue().View(r.Address.Type)
	if r.Address.Type != "aws_s3_bucket" || !ok || len(entry.Children) == 0 {
		return nil, nil
	}
	svc, err := s3ChildrenClient(p.service(ctx))
	if err != nil {
		return nil, err
	}
	bucket := r.Observed.ID
	// The probes ask about one bucket each, so they run at once, a few at
	// a time, as the importer asks about several buckets at once too, and
	// their answers are read in the catalogue's order, which the output
	// keeps.
	ownership := sync.OnceValues(func() (s3types.ObjectOwnership, error) {
		out, err := svc.GetBucketOwnershipControls(ctx, &s3.GetBucketOwnershipControlsInput{Bucket: &bucket})
		if err != nil || out.OwnershipControls == nil || len(out.OwnershipControls.Rules) == 0 {
			return "", err
		}
		return out.OwnershipControls.Rules[0].ObjectOwnership, nil
	})
	configured := make([]bool, len(entry.Children))
	imports := make([]string, len(entry.Children))
	named := make([][]string, len(entry.Children))
	probeErrs := make([]error, len(entry.Children))
	wg := workers.New(s3ProbeParallel)
	for i, child := range entry.Children {
		probe, isProbe := s3Probes[child]
		list, isList := s3ListProbes[child]
		owned, isOwned := s3OwnershipProbes[child]
		switch {
		case isProbe:
			wg.Go(func() {
				name := bucket
				configured[i], probeErrs[i] = probe(ctx, svc, &name)
			})
		case isOwned:
			wg.Go(func() {
				name := bucket
				imports[i], probeErrs[i] = owned(ctx, svc, &name, ownership)
			})
		case isList:
			wg.Go(func() {
				name := bucket
				named[i], probeErrs[i] = list(ctx, svc, &name)
			})
		default:
			probeErrs[i] = errors.New("no way to tell whether a bucket has one")
		}
	}
	wg.Wait()
	var children []harvest.Resource
	var errs []error
	for i, child := range entry.Children {
		var apiErr smithy.APIError
		switch err := probeErrs[i]; {
		case errors.As(err, &apiErr) && s3NotConfigured[apiErr.ErrorCode()]:
		case err != nil:
			errs = append(errs, fmt.Errorf("%s: %w", child, err))
		case configured[i]:
			children = append(children, harvest.RecordBare(bucket, bucket, child, "aws"))
		case imports[i] != "":
			children = append(children, harvest.RecordBare(imports[i], bucket, child, "aws"))
		default:
			for _, name := range named[i] {
				children = append(children, harvest.RecordBare(bucket+":"+name, bucket+"_"+name, child, "aws"))
			}
		}
	}
	return children, errors.Join(errs...)
}
