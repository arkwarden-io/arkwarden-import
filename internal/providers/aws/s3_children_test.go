// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// s3Answers are fake S3 answers by query parameter (?versioning, ...):
// configured, not configured, or failing.
var s3Answers = map[string]string{
	"versioning":          `<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>`,
	"encryption":          `<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`,
	"lifecycle":           `<Error><Code>NoSuchLifecycleConfiguration</Code></Error>`,
	"cors":                `<Error><Code>NoSuchCORSConfiguration</Code></Error>`,
	"website":             `<Error><Code>NoSuchWebsiteConfiguration</Code></Error>`,
	"logging":             `<BucketLoggingStatus></BucketLoggingStatus>`,
	"publicAccessBlock":   `<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls></PublicAccessBlockConfiguration>`,
	"ownershipControls":   `<OwnershipControls><Rule><ObjectOwnership>BucketOwnerEnforced</ObjectOwnership></Rule></OwnershipControls>`,
	"accelerate":          `<AccelerateConfiguration></AccelerateConfiguration>`,
	"requestPayment":      `<RequestPaymentConfiguration><Payer>BucketOwner</Payer></RequestPaymentConfiguration>`,
	"object-lock":         `<Error><Code>NotImplemented</Code></Error>`,
	"replication":         `<Error><Code>ReplicationConfigurationNotFoundError</Code></Error>`,
	"notification":        `<NotificationConfiguration></NotificationConfiguration>`,
	"inventory":           `<ListInventoryConfigurationsResult><InventoryConfiguration><Id>daily</Id></InventoryConfiguration><InventoryConfiguration><Id>weekly</Id></InventoryConfiguration><IsTruncated>false</IsTruncated></ListInventoryConfigurationsResult>`,
	"metrics":             `<ListMetricsConfigurationsResult><MetricsConfiguration><Id>EntireBucket</Id></MetricsConfiguration><IsTruncated>false</IsTruncated></ListMetricsConfigurationsResult>`,
	"intelligent-tiering": `<ListBucketIntelligentTieringConfigurationsOutput><IsTruncated>false</IsTruncated></ListBucketIntelligentTieringConfigurationsOutput>`,
}

func s3Answer(call apiCall) string {
	for param, answer := range s3Answers {
		if call.Query.Has(param) {
			return answer
		}
	}
	return `<Error><Code>Unexpected</Code></Error>`
}

func TestChildImports(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, s3Answer)
	p := &Provider{region: "us-east-1"}
	bucket := harvest.RecordBare("artifacts", "artifacts", "aws_s3_bucket", "aws")

	children, err := p.ChildImports(ctx, bucket)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, c := range children {
		if _, listed := s3ListProbes[c.Address.Type]; !listed && c.Observed.ID != "artifacts" {
			t.Errorf("%s imports %q, want the bucket name", c.Address.Type, c.Observed.ID)
		}
		got = append(got, c.Address.Type+" "+c.Observed.ID)
	}
	want := []string{
		"aws_s3_bucket_versioning artifacts", "aws_s3_bucket_server_side_encryption_configuration artifacts",
		"aws_s3_bucket_public_access_block artifacts", "aws_s3_bucket_ownership_controls artifacts",
		"aws_s3_bucket_inventory artifacts:daily", "aws_s3_bucket_inventory artifacts:weekly", "aws_s3_bucket_metric artifacts:EntireBucket",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestChildImportsReportsErrors(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(call apiCall) string {
		if call.Query.Has("versioning") {
			return `<Error><Code>AccessDenied</Code></Error>`
		}
		return s3Answer(call)
	})
	p := &Provider{region: "us-east-1"}

	children, err := p.ChildImports(ctx, harvest.RecordBare("artifacts", "artifacts", "aws_s3_bucket", "aws"))

	if err == nil || !strings.Contains(err.Error(), "aws_s3_bucket_versioning") {
		t.Errorf("want the versioning error, got %v", err)
	}
	if len(children) != 6 {
		t.Errorf("want the other children still listed, got %d", len(children))
	}
}

// The buckets of a configuration share one S3 client, and no more than
// s3ProbeParallel probes of a bucket run at once.
func TestChildImportsShareAClientAndBoundTheProbes(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	running, most := 0, 0
	ctx := useFakeAPI(t, func(call apiCall) string {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		defer func() {
			mu.Lock()
			running--
			mu.Unlock()
		}()
		time.Sleep(5 * time.Millisecond)
		return s3Answer(call)
	})
	p := &Provider{region: "us-east-1"}
	for _, name := range []string{"a", "b"} {
		if _, err := p.ChildImports(ctx, harvest.RecordBare(name, name, "aws_s3_bucket", "aws")); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	if most > s3ProbeParallel {
		t.Errorf("%d probes ran at once, want at most %d", most, s3ProbeParallel)
	}
	mu.Unlock()
	run := p.service(ctx).configs()
	run.mu.Lock()
	defer run.mu.Unlock()
	if len(run.s3Children) != 1 {
		t.Errorf("%d S3 clients for one configuration, want 1", len(run.s3Children))
	}
}

func TestChildImportsOnlyForBuckets(t *testing.T) {
	t.Parallel()
	p := &Provider{region: "us-east-1"}
	children, err := p.ChildImports(t.Context(), harvest.RecordBare("q", "q", "aws_sqs_queue", "aws"))
	if err != nil || children != nil {
		t.Errorf("got %v, %v; want none", children, err)
	}
}

// Every child the catalogue names for a bucket has a probe, and every
// probe is for one of them; the bucket leaves out the arguments the
// children carry.
func TestS3ProbesAreTheCataloguedChildren(t *testing.T) {
	t.Parallel()
	entry, ok := awsCatalogue().Entry("aws_s3_bucket")
	if !ok {
		t.Fatal("aws_s3_bucket isn't in the catalogue")
	}
	for _, child := range entry.Children {
		_, isProbe := s3Probes[child]
		_, isList := s3ListProbes[child]
		_, isOwned := s3OwnershipProbes[child]
		if !isProbe && !isList && !isOwned {
			t.Errorf("%s has no probe", child)
		}
	}
	for child := range s3ListProbes {
		if !slices.Contains(entry.Children, child) {
			t.Errorf("%s isn't a catalogued child of aws_s3_bucket", child)
		}
	}
	for child := range s3Probes {
		if !slices.Contains(entry.Children, child) {
			t.Errorf("%s isn't a catalogued child of aws_s3_bucket", child)
		}
	}
	for child := range s3OwnershipProbes {
		if !slices.Contains(entry.Children, child) {
			t.Errorf("%s isn't a catalogued child of aws_s3_bucket", child)
		}
	}
	for _, name := range []string{"versioning", "server_side_encryption_configuration", "policy", "acl"} {
		if !slices.Contains(entry.Omit, name) {
			t.Errorf("%s not omitted from aws_s3_bucket", name)
		}
	}
}

// A bucket with more configurations of a kind than one answer holds has
// them all listed, and one with a notification configuration, or deleted
// since it was listed, is told so.
func TestChildImportsListEveryPageAndHandleGoneBuckets(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(call apiCall) string {
		switch {
		case call.Query.Has("metrics") && call.Query.Get("continuation-token") == "":
			return `<ListMetricsConfigurationsResult><MetricsConfiguration><Id>a</Id></MetricsConfiguration><IsTruncated>true</IsTruncated><NextContinuationToken>page2</NextContinuationToken></ListMetricsConfigurationsResult>`
		case call.Query.Has("metrics"):
			return `<ListMetricsConfigurationsResult><MetricsConfiguration><Id>b</Id></MetricsConfiguration><IsTruncated>false</IsTruncated></ListMetricsConfigurationsResult>`
		case call.Query.Has("notification"):
			return `<NotificationConfiguration><EventBridgeConfiguration></EventBridgeConfiguration></NotificationConfiguration>`
		case call.Query.Has("inventory"):
			return `<Error><Code>NoSuchBucket</Code></Error>`
		}
		return s3Answer(call)
	})
	p := &Provider{region: "us-east-1"}

	children, err := p.ChildImports(ctx, harvest.RecordBare("artifacts", "artifacts", "aws_s3_bucket", "aws"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range children {
		if c.Address.Type == "aws_s3_bucket_metric" || c.Address.Type == "aws_s3_bucket_notification" || c.Address.Type == "aws_s3_bucket_inventory" {
			got = append(got, c.Address.Type+" "+c.Observed.ID)
		}
	}
	want := []string{"aws_s3_bucket_notification artifacts", "aws_s3_bucket_metric artifacts:a", "aws_s3_bucket_metric artifacts:b"}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A configuration list that is truncated but gives no continuation token to
// read the rest with, or that gives the token it was asked with again,
// fails that child instead of passing for a full list or being asked for
// forever; the bucket's other children are still listed.
func TestChildImportsFailOnListsThatCannotBeFollowed(t *testing.T) {
	t.Parallel()
	for name, metrics := range map[string]func(call apiCall) string{
		"no token": func(apiCall) string {
			return `<ListMetricsConfigurationsResult><MetricsConfiguration><Id>a</Id></MetricsConfiguration><IsTruncated>true</IsTruncated></ListMetricsConfigurationsResult>`
		},
		"repeated token": func(apiCall) string {
			return `<ListMetricsConfigurationsResult><MetricsConfiguration><Id>a</Id></MetricsConfiguration><IsTruncated>true</IsTruncated><NextContinuationToken>again</NextContinuationToken></ListMetricsConfigurationsResult>`
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var metricCalls atomic.Int32
			ctx := useFakeAPI(t, func(call apiCall) string {
				if call.Query.Has("metrics") {
					metricCalls.Add(1)
					return metrics(call)
				}
				return s3Answer(call)
			})
			p := &Provider{region: "us-east-1"}

			children, err := p.ChildImports(ctx, harvest.RecordBare("artifacts", "artifacts", "aws_s3_bucket", "aws"))

			if err == nil || !strings.Contains(err.Error(), "aws_s3_bucket_metric") {
				t.Errorf("want the error of the metrics list, got %v", err)
			}
			if got := metricCalls.Load(); got > 2 {
				t.Errorf("asked for the metrics %d times, want it to stop after 2", got)
			}
			for _, c := range children {
				if c.Address.Type == "aws_s3_bucket_metric" {
					t.Errorf("listed %s %s from a list known to be incomplete", c.Address.Type, c.Observed.ID)
				}
			}
			if len(children) != 6 {
				t.Errorf("want the other children still listed, got %d", len(children))
			}
		})
	}
}

// s3ACLAnswer is a bucket's ACL: owner owner1 with the grants given.
func s3ACLAnswer(grants string) string {
	return `<AccessControlPolicy><Owner><ID>owner1</ID></Owner><AccessControlList>` + grants + `</AccessControlList></AccessControlPolicy>`
}

const (
	s3OwnerFullControl = `<Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser"><ID>owner1</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant>`
	s3AllUsersRead     = `<Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="Group"><URI>http://acs.amazonaws.com/groups/global/AllUsers</URI></Grantee><Permission>READ</Permission></Grant>`
)

// s3GroupGrant is a grant of permission to a group of S3's, by the path of
// its URI after http://acs.amazonaws.com/groups/.
func s3GroupGrant(group, permission string) string {
	return `<Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="Group"><URI>http://acs.amazonaws.com/groups/` + group + `</URI></Grantee><Permission>` + permission + `</Permission></Grant>`
}

// A bucket's ACL is imported only where it isn't the default, the owner's
// full control alone, and ACLs aren't disabled by BucketOwnerEnforced,
// which it is not even asked for: by the grants, or by name when they are
// those of a canned ACL. The ownership controls are asked for once,
// however many children need them.
func TestChildImportsACL(t *testing.T) {
	t.Parallel()
	enforced := `<OwnershipControls><Rule><ObjectOwnership>BucketOwnerEnforced</ObjectOwnership></Rule></OwnershipControls>`
	preferred := `<OwnershipControls><Rule><ObjectOwnership>BucketOwnerPreferred</ObjectOwnership></Rule></OwnershipControls>`
	none := `<Error><Code>OwnershipControlsNotFoundError</Code></Error>`
	denied := `<Error><Code>AccessDenied</Code></Error>`
	tests := []struct {
		name      string
		ownership string
		acl       string
		// wantID is the ID the ACL is imported by, "" if it isn't.
		wantID      string
		wantACLCall bool
		wantErr     string
	}{
		{"ACLs disabled", enforced, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead), "", false, ""},
		{"default ACL", preferred, s3ACLAnswer(s3OwnerFullControl), "", true, ""},
		{"public read", preferred, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead), "artifacts,public-read", true, ""},
		{"public read in another order", preferred, s3ACLAnswer(s3AllUsersRead + s3OwnerFullControl), "artifacts,public-read", true, ""},
		{"public read and write", preferred, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead + s3GroupGrant("global/AllUsers", "WRITE")), "artifacts,public-read-write", true, ""},
		{"authenticated read", preferred, s3ACLAnswer(s3OwnerFullControl + s3GroupGrant("global/AuthenticatedUsers", "READ")), "artifacts,authenticated-read", true, ""},
		{"log delivery", preferred, s3ACLAnswer(s3OwnerFullControl + s3GroupGrant("s3/LogDelivery", "WRITE") + s3GroupGrant("s3/LogDelivery", "READ_ACP")), "artifacts,log-delivery-write", true, ""},
		{"public read and more", preferred, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead + s3GroupGrant("global/AuthenticatedUsers", "READ")), "artifacts", true, ""},
		{"public read without the owner", preferred, s3ACLAnswer(s3AllUsersRead), "artifacts", true, ""},
		{"no ownership controls", none, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead), "artifacts,public-read", true, ""},
		{"no ownership controls, default ACL", none, s3ACLAnswer(s3OwnerFullControl), "", true, ""},
		{"ownership unreadable", denied, s3ACLAnswer(s3OwnerFullControl + s3AllUsersRead), "artifacts,public-read", true, "aws_s3_bucket_ownership_controls"},
		{"another account's full control", preferred, s3ACLAnswer(strings.Replace(s3OwnerFullControl, "owner1", "owner2", 2)), "artifacts", true, ""},
		{"no grants", preferred, s3ACLAnswer(""), "artifacts", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			calls := map[string]int{}
			ctx := useFakeAPI(t, func(call apiCall) string {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case call.Query.Has("ownershipControls"):
					calls["ownershipControls"]++
					return tt.ownership
				case call.Query.Has("acl"):
					calls["acl"]++
					return tt.acl
				}
				return s3Answer(call)
			})
			p := &Provider{region: "us-east-1"}

			children, err := p.ChildImports(ctx, harvest.RecordBare("artifacts", "artifacts", "aws_s3_bucket", "aws"))

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error %v, want one with %q", err, tt.wantErr)
			}
			gotID := ""
			for _, c := range children {
				if c.Address.Type == "aws_s3_bucket_acl" {
					gotID = c.Observed.ID
				}
			}
			if gotID != tt.wantID {
				t.Errorf("the ACL is imported by %q, want %q", gotID, tt.wantID)
			}
			if calls["ownershipControls"] != 1 {
				t.Errorf("%d calls for the ownership controls, want 1", calls["ownershipControls"])
			}
			if wantCalls := map[bool]int{false: 0, true: 1}[tt.wantACLCall]; calls["acl"] != wantCalls {
				t.Errorf("%d calls for the ACL, want %d", calls["acl"], wantCalls)
			}
		})
	}
}
