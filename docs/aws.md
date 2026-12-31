# AWS

`arkwarden-import aws` and `arkwarden-import discover aws` list the resources of one or more AWS accounts, region by region, and generate configuration for the `hashicorp/aws` provider. The [services reference](reference/services.md#aws) lists the services `--services` takes and the Terraform types each one lists.

```sh
arkwarden-import discover aws --profile prod --services=vpc,subnet,sg,s3 --regions=eu-west-2,eu-west-1
```

## Credentials

ArkWarden Import signs in the way the AWS CLI and SDKs do. `--profile` names a profile of the shared configuration and credentials files (`~/.aws/config`, `~/.aws/credentials`), with whatever it uses: keys, an IAM Identity Center (SSO) session, a role to assume, or a `credential_process`. Left at `default`, the SDK's default chain decides, so `AWS_PROFILE`, the `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` variables, web identity (OIDC in CI) and the instance or container role all work, without a configuration file.

When a profile assumes a role that needs an MFA code, ArkWarden Import asks for it on the terminal, once for every region of the import: the regions of one profile and role share the credentials, and the role is assumed once. Terraform gets the credentials ArkWarden Import resolved, through `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_SESSION_TOKEN`, so it never has to resolve an SSO session or ask for a code itself.

They are given again before each plan of a root, and temporary credentials are refreshed five minutes before they expire, so a root that plans for longer than a session lasts doesn't fail partway with expired ones; a role that needs MFA asks for a new code then. Run `terraform plan` on the generated roots later with credentials of your own.

The account is the one `sts:GetCallerIdentity` returns, asked once for each set of credentials. Each root's provider block names its region, the default one the import resolved when `--regions` isn't set, and the account in `allowed_account_ids`, so that a later plan with other credentials or another default region fails rather than reading other resources.

Throttled calls back off and retry, up to 10 attempts in the SDK's adaptive retry mode; `AWS_RETRY_MODE` and `AWS_MAX_ATTEMPTS` override that. `--rate-limit` caps the requests a second to each API and account. `--verbose` logs the headers of each request and response, never the bodies, with the signature, session token and cookies redacted.

## Permissions

Read-only access is enough: the AWS-managed `ReadOnlyAccess` policy, with an explicit deny on reading data. The [`permissions/aws`](https://github.com/arkwarden-io/arkwarden-import/tree/main/permissions/aws) configuration creates a role with both; see [Permissions](permissions.md#aws).

`--check-public-access` needs no more than these: it reads instances, security groups, subnets, route tables and network ACLs, to say which instances are open to everyone (see [Public access](usage.md#public-access)).

## Regions

Without `--regions`, the import covers the region the profile or the environment sets (`AWS_REGION`, the profile's `region`). With it, each region is imported into roots of its own: `<out>/aws/<account>/<region>/`. Every region of the account, and its global services, are listed before any root is generated, so that the roots refer to each other's resources (see [Tidying](output.md#tidying)). The global services and those only in us-east-1 are listed and generated first, one at a time; then `--parallel` regions go at once, each with its own Terraform, and the report keeps the order of `--regions` whichever finishes first.

The log says when each region starts and finishes listing (`aws: listed resources in region eu-west-1`) and generating its roots (`aws: generated the roots in region eu-west-1`). A region that fails stops the others of its account, and nothing of the account is generated if one fails to list.

Global services are imported once, not per region, into `<out>/aws/<account>/global/`, with the provider's region set to `us-east-1` (see [GovCloud and China](#govcloud-and-china) for the other partitions): `budgets`, `cloudfront`, `ecrpublic`, `iam`, `organization`, `route53` and `waf`. `wafv2_cloudfront`, the web ACLs that CloudFront uses, exists only in `us-east-1` and is imported there, with the regional services when `--regions` includes `us-east-1`. So is `dx_gateway`, the Direct Connect gateways: they are global, and every region answers with all of them, so they are imported once rather than into every region's root; `dx` lists each region's virtual interfaces and connections.

A custom `--layout` without `{region}` still gets `global/`, `us-east-1/` and each region's directory added when a run would otherwise put several of them in one root. A service AWS doesn't offer in a region is skipped there, with a log message.

`route53` lists each hosted zone with its records, then the health checks. When the records of a zone, the zones themselves or the health checks fail to list, what was listed is imported all the same and the service is reported as failed, so the import exits 1, or 3 with `--allow-partial`.

The other services that read parts of what they list one by one do the same when a part fails, other than for being deleted since it was listed:

| Service | Parts it reads one by one |
|---|---|
| `alb` | A load balancer's listeners, a listener's rules or certificates, a target group's targets. |
| `ecs` | A cluster's services. |
| `efs` | A file system's mount targets or policy. |
| `kms` | A key that can't be described, a key's grants. |
| `ecr` | A repository's policies. |
| `s3` | A bucket's location or policy. |
| `medialive` | One of its three lists. |
| `lambda` | A function's permissions or event invoke configs. |
| `sns` | A topic's subscriptions. |
| `cloudwatch` | A rule's targets. |
| `api_gateway` and `api_gatewayv2` | An API's stages, resources, routes, models, responses, documentation parts, integrations or authorizers. |
| `cloudformation` | A stack set's instances. |
| `cognito` | A user pool's clients. |
| `glue` | A database's tables. |
| `identitystore` | A group's memberships. |
| `ses` | A receipt rule set's rules. |
| `waf_regional` and `wafv2_regional` | A web ACL's associations. |
| `organization` | A policy's attachments. |

A service that lists several kinds of resource lists each kind on its own: a list that fails leaves out only its kind, what the others listed is imported, and the service is reported as failed in the same way. Only when every list of the service fails is nothing of it imported. This covers `alb`, `api_gateway`, `api_gatewayv2`, `auto_scaling`, `batch`, `cloudformation`, `cloudfront`, `cloudwatch`, `codecommit`, `codepipeline`, `cognito`, `docdb`, `dx`, `ecs`, `efs`, `elastic_beanstalk`, `elasticache`, `emr`, `glue`, `iam`, `identitystore`, `kms`, `lambda`, `organization`, `rds`, `redshift`, `route53`, `securityhub` (its members), `ses`, `sfn`, `transit_gateway`, `waf`, `waf_regional`, `wafv2_cloudfront`, `wafv2_regional` and `workspaces`. Four listings go with a list they depend on, so they are left out with it, or whole:

- `rds` leaves out the subnet groups when its DB clusters fail to list, as the subnet groups DocumentDB clusters use are told from the clusters, and would be imported twice.
- `organization` leaves out its tree of accounts and organizational units whole when part of it can't be listed, as a part of the tree left out would leave out everything below it.
- `sg` fails when its rules fail to list, as a VPC's default group is told from one someone changed by its rules.
- `ebs` fails when the instances that tell a root volume from another fail to list.

`eks` leaves out a cluster whose parts can't all be read, with all of them, as a cluster without some of its parts would plan to delete them, and keeps the other clusters.

## GovCloud and China

AWS GovCloud (US) is the `aws-us-gov` partition, with the regions `us-gov-west-1` and `us-gov-east-1`. The AWS China regions, `cn-north-1` and `cn-northwest-1`, are the `aws-cn` partition. Each has accounts, credentials and endpoints of its own: commercial credentials don't work there, and the other way round. ArkWarden Import follows the partition of the regions you give, and the rest is as for any account.

```sh
arkwarden-import discover aws --profile gov --regions=us-gov-west-1,us-gov-east-1 --services=vpc,subnet,sg,s3,iam
```

What differs:

- **Credentials.** Use a profile, SSO session or role of an account in that partition. Name the partition's regions with `--regions`, or set the profile's `region` to one. `--regions` can't mix partitions: ArkWarden Import stops, naming them, as no credentials span them. Import each partition on its own.
- **Global services.** `iam`, `organization`, `route53` and the other global services are listed once, in `<out>/aws/<account>/global/`, as in the commercial partition, through the endpoints of the account's partition (`iam.us-gov.amazonaws.com`, `iam.cn-north-1.amazonaws.com.cn`). Their root's provider block names the partition's home region, `us-gov-west-1` or `cn-north-1`, in place of `us-east-1`. The services that only work in the home region (`wafv2_cloudfront` and `dx_gateway`) are imported there.
- **Roles.** The default `--assume-role`, `arn:aws:iam::{account}:role/arkwarden-import-readonly`, becomes `arn:aws-us-gov:...` or `arn:aws-cn:...` with the partition's regions. Without `--regions`, name the role in full: `--assume-role 'arn:aws-us-gov:iam::{account}:role/arkwarden-import-readonly'`. A role name in an environment's `assume_role` (see [Configuration](configuration.md)) is made an ARN in the partition of the account's region.
- **ARNs and import IDs.** ArkWarden Import uses the ARNs and IDs the services return, so they name their own partition (`arn:aws-us-gov:...`), and the ARNs it builds itself, such as a Firehose stream's, take the partition of the region. The generated roots refer to resources by their attributes where they can, and the permission templates use `data.aws_partition`, so they work in any partition. In roots that environments share, `data.aws_partition` gives the partition and its DNS suffix (`amazonaws.com.cn` in China).
- **Services a partition doesn't offer.** Some services, or some of their types, aren't offered in GovCloud or China, such as ECR Public, which is only in `us-east-1` of the commercial partition. A service that fails with the service's own error is reported as failed, and the import exits 1, or 3 with `--allow-partial`. Leave it out with `--skip`.
- **Nothing is created.** ArkWarden Import only reads. It never creates a role, a service-linked role or any other resource in the account, in any partition.

The end-to-end tests run against emulators and the commercial partition. The partition handling above is covered by unit tests, and hasn't been run against a GovCloud or China account: if something fails there, [open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the message.

## Several accounts

`--accounts` imports the accounts it names, and `--organization` every active account of the organization the credentials belong to. Listing the organization's accounts needs `organizations:ListAccounts`, which the management account and a delegated administrator have. In each account, ArkWarden Import assumes the role `--assume-role` names, where `{account}` stands for the account ID. It defaults to `arn:aws:iam::{account}:role/arkwarden-import-readonly`, the role the permissions configuration creates:

```sh
arkwarden-import aws --organization --services=vpc,subnet,sg --regions=eu-west-2 --all \
  --assume-role 'arn:aws:iam::{account}:role/arkwarden-import-readonly' --parallel 4
```

Each account goes into roots of its own, so a custom `--layout` must contain `{account}`. `--parallel` imports that many accounts at once, each with its own Terraform; their regions count towards the same limit, so no more than `--parallel` regions run at once in all (see [Running in parallel](usage.md#running-in-parallel)). An account that fails, for example because the role can't be assumed, is reported, and the run goes on to the next. The generated provider block assumes the same role, from the credentials of whoever plans.

Without `--accounts` or `--organization`, an `--assume-role` ARN without `{account}` is assumed as it is, for the one account it names.

A role that a third party assumes often requires an external ID in its trust policy (`sts:ExternalId`). `--external-id` assumes every role with it, and the generated provider blocks' `assume_role` set it as `external_id`, so that their plans can assume the role too; an external ID is an identifier, not a secret.

`--role-session-name` names the sessions, as CloudTrail shows them and as a trust policy's `sts:RoleSessionName` condition may require: by default the listing's are `arkwarden-import`, and the roots' plans use Terraform's own, unless the flag is set, when `session_name` is set in the provider blocks as well. Both apply to the roles environments name with `assume_role` too, and both can be set under `providers: aws:` in the configuration file, as `external-id` and `role-session-name`.

A call that assumes no role, without `--accounts`, `--organization`, a role ARN in `--assume-role` or an environment's `assume_role`, ignores them and logs that it does.

## Resource Explorer

Listing every service in every region makes many calls, most of them for services a region doesn't use. `--resource-explorer` asks [AWS Resource Explorer](https://docs.aws.amazon.com/resource-explorer/latest/userguide/welcome.html) first, and skips a service in a region when the index has none of the service's resource types there. It is off by default, because the index can take hours to find new resources, and one it hasn't found yet would be left out.

ArkWarden Import only relies on the index when:

- the region has an active index, at least a day old;
- the region has a default view, or its index replicates to an aggregator index whose region has one;
- that view has no filter, and covers its own account only.

Otherwise it logs why and lists every service. Global services are always listed. So are services the index can't speak for: those with a type it doesn't support, such as launch configurations, those whose listers also find what other accounts share, such as subnets, VPCs and security groups, and those that list what AWS creates for the account. Types that can't exist without a parent, such as a load balancer's listeners, are looked up by their parent's type. When a region has more than 1,000 resources, ArkWarden Import searches for each service's types on their own.

It needs `resource-explorer-2:GetIndex`, `GetDefaultView`, `GetView`, `ListSupportedResourceTypes` and `Search`, which `ReadOnlyAccess` grants. Turning Resource Explorer on in an account, with an aggregator index and a default view, is done once, in its console.

## What the default selection leaves out

`discover` leaves out what AWS creates and manages itself, what another service manages, and what a CloudFormation stack manages. Each is in the selection file with the reason, and `include: true` takes it in. See [Choosing what to import](usage.md#choosing-what-to-import).

### Created and managed by AWS

| Left out | When |
|---|---|
| Default VPCs, with their subnets, route tables and internet gateways | Always. |
| The main route table of every other VPC | While it is as AWS created it: no tags, no routes but the local ones, no subnets of its own. |
| The default security group of every VPC, with its rules | While it is as AWS created it: no tags, no rules but the ones allowing all inbound traffic from the group itself and all outbound traffic. One that is tagged or whose rules were changed, as the terraform-aws-vpc module's, is imported with its rules. |
| The default network ACL of every VPC | While it is as AWS created it: no tags, no rules but the allow-all ones. One that is tagged or has rules of its own, as the terraform-aws-vpc module's, is imported. |
| The security groups EKS creates | Always. |
| The Auto Scaling groups and launch templates EKS creates for a managed node group (tagged `eks:nodegroup-name`) | The node group manages them. |
| The Elastic IP addresses an AWS service allocates for itself, such as an internet-facing load balancer's | The service allocates and releases them. They are told by the service EC2 names as managing them. |
| Service-linked roles | Always. |
| The roles IAM Identity Center creates for its permission sets (`AWSReservedSSO_...`), with their policies | Only it can change them. |
| The log groups Lambda creates for its functions (`/aws/lambda/...`) | While they have no retention and no KMS key. A group that sets either was made for the function, usually in Terraform, and is imported. |
| The SOA record and the apex NS record Route 53 creates with each hosted zone | Route 53 won't delete them. |
| Route 53 hosted zones, with their records, and health checks another service created, such as Cloud Map for a namespace | Route 53 can't change them. |
| The metric alarms a target tracking scaling policy creates (`TargetTracking-...`) | Always. |
| ACM certificates that failed, timed out validating, expired or were revoked | Always. |
| The default parameter, option and subnet groups of RDS and ElastiCache | Always. |
| The AWS managed FullAWSAccess service control policy, with its attachments | Always. |
| The KMS grants AWS services such as RDS and EBS make for themselves, to a service principal or a service-linked role | The reason names the grantee. Every argument of a grant forces a new one, and replacing it could break decryption. |
| The VPCs, subnets and transit gateways another account shares with this one through AWS RAM | The reason names the owner. That account manages them, and the configuration reads them through data sources. |
| `eni` (network interfaces): those AWS services manage (Lambda's, load balancers', NAT gateways', VPC endpoints', ECS tasks'), an instance's primary one, and those the Amazon VPC CNI plugin and the VPC resource controller of an EKS cluster attach to its nodes | `eni` lists only the interfaces people create. The EKS ones are told by their `node.k8s.amazonaws.com/instance_id` or `cluster.k8s.amazonaws.com/name` tag, or an `aws-K8S-` description. They are created and deleted as pods come and go. |
| `vpc_endpoint`: endpoints an AWS service creates for itself (GuardDuty runtime monitoring's, for one), and those deleting, deleted, rejected, failed or expired | `vpc_endpoint` lists only the endpoints the account manages. |

### Left out because of what they are

- **IAM access keys.** They are long-lived credentials whose secret the import can't read. `discover` lists them for the selection file. An import lists them, one `iam:ListAccessKeys` call per user, only when the selection file includes some.
- **Targets registered in a target group** by an Auto Scaling group, an ECS service or the AWS Load Balancer Controller of an EKS cluster. They register and deregister them as they scale and deploy, and Terraform would register or deregister live targets on apply and destroy. The reason names the group, service or cluster. The controller's target groups are told by the `elbv2.k8s.aws/cluster` tag it gives those it creates (a `TargetGroupBinding` to a target group made elsewhere has none).

    The other targets are read from the Auto Scaling groups and ECS services the `auto_scaling` and `ecs` listers listed. The import asks `autoscaling:DescribeAutoScalingGroups` and `ecs:ListClusters`, `ListServices` and `DescribeServices`, which `ReadOnlyAccess` grants, only when the region has registered targets of a target group none of those claims.
- **DynamoDB global table replicas** (version 2019.11.21). The table is imported once, as an `aws_dynamodb_table` with a `replica` block for each other region. Its replicas in those regions are left out, naming the region that imports it ("a replica of the global table in eu-west-1").

    AWS doesn't say in which region a global table was created, so that region is the first by name of the table's regions, which every region agrees on. The `dynamodb` lister reads the replicas with `dynamodb:DescribeTable`, which `ReadOnlyAccess` grants, once per table. Tables of the global tables of 2017 are separate tables in each region, and each region imports its own.

### How `discover` tells the default network apart

The `vpc`, `subnet`, `route_table` and `igw` listers record whether a VPC is the default one, and the VPC of each subnet, route table and internet gateway. The `sg` lister records whether a VPC's default security group is as AWS created it, from the groups and rules it lists, with no other call. It asks EC2 only for what the listing leaves open, such as the default VPCs when subnets are listed without the `vpc` service.

### Managed by CloudFormation

Every resource a CloudFormation stack manages is left out, nested stacks and CDK apps included, and the reason names the stack. Global resources are checked against the stacks of every enabled region.

- A stack's resource is matched by its physical ID and, where ArkWarden Import knows which Terraform types its CloudFormation type can be listed as, by type as well. So a hand-made IAM role named as a stack's instance profile or table is still imported.
- The types are the catalogue's `cloudformation_types`, in the [AWS catalogue files](https://github.com/arkwarden-io/arkwarden-import/tree/main/internal/catalogue/data/aws), together with the CloudFormation type of each entry with `cloud_control`. A Terraform type covers the types that hold parts of it under the same ID, such as `aws_s3_bucket_policy` for `aws_s3_bucket`.
- A CloudFormation type it doesn't know, such as a custom resource, leaves out whatever has its physical ID, so that nothing a stack manages is imported.
- The stacks Elastic Beanstalk (`awseb-e-...`), a stack set (`StackSet-...`) and Service Catalog (`SC-...`) deploy and manage are told by their names.

### What Auto Scaling and Kubernetes create

Auto Scaling, and the controllers that run in an EKS (or any Kubernetes) cluster, create resources and then manage them themselves: they replace, resize and delete them as they scale and as the cluster's objects change. Imported into Terraform, such a resource would have two owners, and the next apply would fight the controller, or destroy what it is about to replace. `discover` and the import leave out what carries one of the tags they give, naming the tag in the reason, as for [other tools' tags](usage.md#choosing-what-to-import):

| Tag | Set by, on |
| --- | --- |
| `aws:autoscaling:groupName` | Auto Scaling, on the instances it launches |
| `karpenter.sh/nodepool`, `karpenter.sh/nodeclaim`, `karpenter.k8s.aws/ec2nodeclass` (and `karpenter.sh/provisioner-name` before Karpenter 0.33) | Karpenter, on the instances, launch templates and instance profiles it creates |
| `elbv2.k8s.aws/cluster` | the AWS Load Balancer Controller, on the load balancers, target groups, listeners, rules and security groups it creates for services and ingresses |
| `kubernetes.io/service-name` | the Kubernetes cloud provider, on the load balancers it creates for `LoadBalancer` services |
| `kubernetes.io/created-for/pvc/name`, `ebs.csi.aws.com/cluster = true`, `efs.csi.aws.com/cluster = true` | the in-tree volume plugin and the EBS and EFS CSI drivers, on the volumes, snapshots and access points they create for persistent volume claims |
| `kubernetes.io/cluster/<name> = owned` | a cluster, on what it created and deletes with it |

`kubernetes.io/cluster/<name> = shared`, which marks the VPC and subnets a cluster uses, and `karpenter.sh/discovery`, which marks the subnets and security groups Karpenter looks for, don't say who manages what has them, and leave it in. Import the cluster, its node groups, the Auto Scaling groups and the Karpenter and controller configuration instead: they say what the controllers create. `--include-owned`, or `include: true` on an entry, imports such a resource all the same.

## Migrating a CloudFormation stack

`--cfn-stack` turns the default selection around: instead of leaving out what CloudFormation stacks manage, the import takes the resources of the stacks it names, and of the stacks nested in them, recursively, and nothing else. Name a live stack by name, or any stack by its stack ID (its ARN), which also finds a stack deleted in the last 90 days; repeat the flag for other stacks. A stack named by name is looked for in the one region of `--regions`, or the profile's.

`--cfn-stack` says what to import, so it needs neither `--all` nor a selection file, though it takes one, which then decides among the stacks' resources only. It reaches the account the credentials reach, or the one an `--assume-role` ARN names, not `--accounts` or `--organization`.

```sh
arkwarden-import discover aws --profile prod --cfn-stack app
arkwarden-import aws --profile prod --cfn-stack app --cfn-stack arn:aws:cloudformation:eu-west-2:123456789012:stack/old/1a2b3c4d
```

Before anything is listed, ArkWarden Import reads each stack, changing nothing: `cloudformation:DescribeStacks` once for each stack named and each stack nested in one, for its status, then `ListStackResources` and `GetTemplate` (the template after its transforms, the `Processed` stage) once for each stack, nested ones included, which `ReadOnlyAccess` grants. It imports in the stacks' regions, with the global services, such as IAM, in their own call as `--regions` would, and without `--services` lists only the services of the stacks' resource types.

It doesn't scan the region's other stacks, as the default selection does. Stack resources are matched with what is listed by their physical IDs and types, as for [what the default selection leaves out](#what-the-default-selection-leaves-out), from the listed data alone: a resource that shares its ID with another, such as a bucket policy, which has its bucket's, goes to the stack's resource of its type whose properties name the other, though its physical ID differs.

Everything else listed is excluded, as outside the import's scope, and no selection file rule brings it back. The log says, for each stack, how many resources it has, which can't be imported and which aren't retained.

Some resources can't be imported, and the report says why: custom resources (`Custom::*`, `AWS::CloudFormation::CustomResource`), which CloudFormation creates through a Lambda function or an SNS topic (see [Custom resources](#custom-resources)), and types ArkWarden Import knows no Terraform type for. Each keeps the stack from being safe to delete until `--cfn-ignore` acknowledges it, by its logical ID, or as `<stack>/<logical ID>` where several stacks have it; the report shows it as acknowledged.

Acknowledging accepts only that Terraform doesn't import it: the resource still needs `Retain`, which the copy of the template with `Retain` added gives it, so that deleting the stack never calls its handler, and the stack isn't safe to delete without it. A nested stack (`AWS::CloudFormation::Stack`) isn't imported as an `aws_cloudformation_stack`: its resources are imported with the rest. Wait conditions and the CDK's `AWS::CDK::Metadata` exist only in CloudFormation, so there is nothing to import.

ArkWarden Import warns about a stack Elastic Beanstalk, a stack set or Service Catalog deploys, as that service may change or create again what it holds, and about a nested stack named on its own, which its parent deletes with itself. Of a deleted stack, it imports what the stack retained (`DELETE_SKIPPED`).

For a stack to be deleted without destroying what is now in Terraform, every resource needs `DeletionPolicy: Retain` (or `RetainExceptOnCreate`) and `UpdateReplacePolicy: Retain`. The report says, resource by resource, what each lacks, CloudFormation's defaults included: `Delete` for most types, and `Snapshot` for an `AWS::RDS::DBCluster` and for an `AWS::RDS::DBInstance` outside a cluster, which deletes it after a final snapshot. `Snapshot`, which `AWS::DocDB::DBCluster`, `AWS::EC2::Volume`, `AWS::ElastiCache::CacheCluster`, `AWS::ElastiCache::ReplicationGroup`, `AWS::Neptune::DBCluster`, `AWS::Redshift::Cluster` and the RDS types take, keeps their data, not them.

A policy a function sets is reported as not evaluated. ArkWarden Import writes each stack's template to `<out>/.arkwarden-import/cloudformation/<region>/<stack>.template.json` (or `.yaml`, as the stack has it) and, where a resource lacks them, a copy with both policies set to `Retain`, `<stack>.retain.template.json`: `.arkwarden-import` is git-ignored and only you can read it, as a template may hold secret values. Nested stacks, and what exists only in CloudFormation, keep their policies, so that deleting the root stack deletes the nested stacks too.

The copy is of the processed template, without the `Transform` the stack was created with; if the template is under source control, add `Retain` there instead.

The [report](output.md#report) has a section for each stack (`cloudformation_stacks` in its JSON), with every resource's logical ID, type, physical ID, what became of it, the addresses it was imported at, and whether it is retained. It says a stack is safe to delete only when every resource was imported, or left out by the selection file or already in a `--managed-state` state, the gate of every root that imports some passed, so their plans change nothing, and every resource is retained; otherwise it lists what keeps it from being so.

Deleting a stack deletes those nested in it, so a stack is safe to delete only when they are too, and their blockers are its own. A nested stack that can't be read, as one a deleted parent deleted more than 90 days ago or one the role may not describe, is reported as unreadable, with the reason, and the run goes on; neither it nor a stack it is nested in is then safe to delete. The steps, which ArkWarden Import leaves to you:

1. Update the stack with the copy that has `Retain` added, `aws cloudformation update-stack --stack-name app --template-body file://<out>/.arkwarden-import/cloudformation/eu-west-2/app.retain.template.json`, with the capabilities and parameters the stack was created with, once a change set shows it changes only the policies.

    AWS advises updating a nested stack only through its root stack, so the report says to upload a nested stack's copy over the template its parent's `TemplateURL` names (`aws s3 cp`, to its S3 URI where that is a plain S3 URL, else to a placeholder), then update the root stack, which it names: with its own copy if it has one, else with `--use-previous-template` and `UsePreviousValue=true` for each of its parameters.

    CloudFormation then updates each nested stack whose template changed; create the root's change set with `--include-nested-stacks` to see their changes. A nested stack a deleted stack retained is no longer updated through it, and is updated itself.
2. Apply the generated roots, which import the resources and change nothing else.
3. Delete the stack: CloudFormation retains every resource, Terraform's now.

What the report can't see, it can't vouch for: drift between the stack and its resources, and a stack policy or termination protection that would stop the update or the deletion. Check the change set of step 1, and run `aws cloudformation detect-stack-drift` first if the stack may have drifted.

### Custom resources

A custom resource's handler runs when CloudFormation creates, updates or deletes it, so deleting the stack can undo what it did, unless the resource is retained. ArkWarden Import knows the custom resources the AWS CDK's own constructs create, and the report says, for each, what it does and what to do, naming what it acts on from the template:

| Type | CDK construct | What to do |
|---|---|---|
| `Custom::S3AutoDeleteObjects` | a bucket's `autoDeleteObjects` | Deleting it empties the bucket, retained or not. Take it out of the stack first (see below); `--cfn-ignore` doesn't acknowledge it |
| `Custom::ECRAutoDeleteImages` | a repository's `emptyOnDelete` | Deleting it deletes the repository's images. Take it out of the stack first, and remove the repository's `aws-cdk:auto-delete-images` tag |
| `Custom::SyntheticsAutoDeleteUnderlyingResources` | a canary's `cleanup` | Deleting it deletes the canary's Lambda function and layers. Take it out of the stack first |
| `Custom::DynamoDBReplica` | a table's `replicationRegions` | Deleting it deletes the replica table, items and all. ArkWarden Import imports the global table with its replicas, as `replica` blocks |
| `Custom::LogRetention` | a function's `logRetention` | Import the log group, with its retention |
| `Custom::CDKBucketDeployment` | `BucketDeployment` | Deploy the files another way: Terraform imports the bucket, not them |
| `Custom::AWS` | `AwsCustomResource` | Its `onDelete` call runs when it is deleted: manage what its calls set up in Terraform |
| `Custom::VpcRestrictDefaultSG` | a VPC's `restrictDefaultSecurityGroup` | Deleting it restores the default group's rules: manage them with `aws_default_security_group` |
| `Custom::AWSCDKOpenIdConnectProvider` | `iam.OpenIdConnectProvider` | Import the provider as `aws_iam_openid_connect_provider` by its ARN, the physical ID |
| `Custom::S3BucketNotifications` | a bucket's notifications | Deleting it clears them: import the bucket's `aws_s3_bucket_notification` |
| `Custom::CrossRegionExportWriter`, `Custom::CrossRegionExportReader` | `crossRegionReferences` | Replace the SSM parameters it writes with Terraform's own references |
| `Custom::CrossAccountZoneDelegation` | `CrossAccountZoneDelegationRecord` | Import the NS record into the parent account's Terraform |
| `Custom::DeleteExistingRecordSet`, `Custom::Trigger`, `Custom::AWSCDK-EKS-KubernetesObjectValue` | a record's `deleteExisting`, `Trigger`, a Kubernetes object's value | Nothing is left to manage |
| `Custom::AWSCDK-EKS-FargateProfile`, `Custom::AWSCDK-EKS-KubernetesResource`, `Custom::AWSCDK-EKS-KubernetesPatch`, `Custom::AWSCDK-EKS-HelmChart` | an `eks.Cluster`'s Fargate profiles, manifests, patches and charts | Manage them with `aws_eks_fargate_profile`, or the `kubernetes` and `helm` providers |

`eks.Cluster` creates its cluster through `Custom::AWSCDK-EKS-Cluster`, whose physical ID is the cluster's name: ArkWarden Import imports it as `aws_eks_cluster`, as it does an `AWS::EKS::Cluster`. Any other custom resource gets the general advice. Every one needs `Retain`, like the stack's other resources, so that deleting the stack doesn't call its handler, and, once dealt with, `--cfn-ignore` to acknowledge it, but for the three that destroy what the stack's resources hold.

Those must be gone from the stack before it is deleted: update the stack with the copy of its template that retains them, so that CloudFormation no longer calls their handlers; then take them out, with `autoDeleteObjects: false` (`emptyOnDelete: false`, `cleanup: Cleanup.NOTHING`) in the CDK app, or by removing them from the template, and update the stack again; and remove the bucket's `aws-cdk:auto-delete-objects` tag, or the repository's `aws-cdk:auto-delete-images` tag, which their handlers act on. The next import no longer finds them.

### The template in the roots

The roots hold each resource as it is live, which stays the source of truth, and the stack's template adds what the live configuration can't say: which values were parameters, and what the stack output. Once a root's files are final, before its [gate](output.md#report) runs, ArkWarden Import carries the template of each stack into the root, in `cloudformation_<stack>.tf`, with only edits that can't change a value, which the gate then checks with the rest, so the plan still changes nothing:

- A literal becomes `var.<parameter>` where the template sets that very argument to `Ref` of the parameter, the argument is one ArkWarden Import knows the property maps to (from its CloudFormation types and the provider's schema, not a guess), and the literal equals the parameter's value in the stack, as `DescribeStacks` gives it, as the same kind of value. The variable is typed from the parameter's type, its default is that value, and `AllowedValues` becomes a `validation` block.

    An `AWS::SSM::Parameter::Value<...>` parameter is read as `arkwarden-import cfn convert` writes it: its variable holds the SSM parameter's name, the stack's value as given, and an `aws_ssm_parameter` data source reads the value, so the literal becomes `data.aws_ssm_parameter.<parameter>.insecure_value` (`split()` at commas for a list) where it equals the value CloudFormation resolved (`DescribeStacks`' `ResolvedValue`).
- An output becomes an `output` when its whole value converts: each resource it refers to is in that root, each attribute is one the provider's schema has, and each parameter it reads has a variable, declared for it. `AWS::StackName` and `AWS::StackId` become the stack's name and ID, `AWS::Region`, `AWS::AccountId` and `AWS::Partition` data sources. An `Export` becomes a comment: another configuration reads the output from the root's state instead.
- The conditions are comments: the root holds what was deployed, whatever they said.

What can't be applied that way is reported, in the root's warnings in the report and in comments in the file, and left as it is: a parameter used inside `Fn::Sub` or `Fn::Join`, a `NoEcho` parameter, whose value CloudFormation doesn't give (the secret attributes it sets are sensitive variables already), a property whose live value differs from its parameter's, which is drift, an output that reads a secret or an SSM parameter through a dynamic reference (`{{resolve:...}}`), and an output with a condition, one that refers to a resource of another root or to nothing of the root's.

A variable is declared only when something refers to it. The parameters' values go into the variables' defaults, as a template's parameters aren't secret unless they are `NoEcho`; they aren't written into the report. A parameter whose name says it is a secret, such as `DbPassword` or `ApiToken`, but that isn't `NoEcho`, gets no variable: the root's warnings and the stack's file name the argument, which keeps what the root had. An SSM parameter type's resolved value goes into neither: the configuration reads it from Parameter Store, as the stack did. A nested stack's parameters aren't read, so its template contributes its outputs only. `--incremental`, which adds to a root rather than generating it, doesn't carry the template into it.

The stacks' resources stay in the roots unless `--modules` is set, by the flag or a configuration file, as the template is carried into their resource blocks, which a module call hides: what goes into a module call doesn't take the template's parameters and outputs.

### Translating a template on its own

`arkwarden-import cfn convert <template>` translates a template, JSON or YAML (`-` reads standard input), into Terraform files with no cloud account: its intent rather than live resources, for a stack not deployed yet or as a starting point. It writes `variables.tf` from the parameters, with their constraints as `validation` blocks, `locals.tf` from the mappings and conditions, `main.tf` from the resources, with `count` for a conditional one, `outputs.tf` and `data.tf` into `--out` (default `cfn-terraform`), and refuses to overwrite files there.

```sh
arkwarden-import cfn convert app.template.yaml --out app-terraform --stack-name app
```

Intrinsic functions become the expressions that compute the same values: `Ref` and `Fn::GetAtt` references, `Fn::Sub` template strings, `Fn::Join` `join()`, `Fn::If` conditionals, and so on. What has no Terraform equivalent (custom resources, nested stacks, macros and transforms such as `AWS::Serverless`, `Fn::ForEach`, unknown functions) is a diagnostic on standard error, and a comment in the files where it would have been; it exits 1 when something couldn't be converted (3 with `--allow-partial`).

A property left out on purpose, such as an S3 bucket's `BucketEncryption`, which the AWS provider manages with a resource of its own, is a warning, with the reason, and doesn't change the exit code; one the translator has no argument for is an error. Names come from a built-in table of common types and are otherwise derived from the CloudFormation names, and each derived name is reported, so check them against the provider's documentation. The translator is the Go module [`github.com/IgnatG/cfn2tf`](https://github.com/IgnatG/cfn2tf), which has no dependency on ArkWarden Import.

## Generated configuration

Terraform writes every argument a resource has. ArkWarden Import leaves out those at what AWS gives a resource that doesn't set them, where leaving them out changes no plan, so the configuration says what is particular to each resource. The catalogue lists them per type (see [Leaving out arguments](catalogue.md#leaving-out-arguments)), for example:

- an instance's zone when it has a subnet, the launch API's defaults (stop on shutdown, no detailed monitoring, default tenancy, the open capacity reservation preference, enclaves off, gp3's baseline IOPS and throughput), CPU options at the instance type's defaults or for a type that takes none (the lister compares them with `ec2:DescribeInstanceTypes`, which `ReadOnlyAccess` grants), and the credit option each burstable family launches with: `standard` for T2, `unlimited` for T3, T3a and T4g;
- a target group's stickiness when it is off, and its target group health at the thresholds AWS starts with; a listener's first action's order;
- a Lambda function's default architecture, ephemeral storage, tracing and logging to `/aws/lambda/<function>`, and its `code_sha256`, the hash of the code deployed;
- an on-demand DynamoDB table's capacity of 0, and point-in-time recovery, TTL and encryption with a key DynamoDB owns when they are off;
- a CloudFront cache behaviour's legacy `default_ttl` and `max_ttl` when it has a cache policy, and `minimum_protocol_version` with the default certificate;
- the default policies AWS writes: a KMS key's (`key-default-1`), an SNS topic's (`__default_policy_ID`), and a VPC endpoint's full access;
- the arguments only interface endpoints take, on a gateway endpoint;
- an ECS service's `iam_role` when its tasks use `awsvpc`, which a service with a network configuration runs, or when it is the service-linked role;
- an API Gateway v2 stage's `deployment_id` when the stage deploys itself;
- `arn`, which the provider computes, where it writes it back as an argument (SSM parameters, Kinesis streams).

A Lambda function whose code was deployed outside Terraform gets a placeholder `filename` and ignores changes to it and to `code_sha256`, which in provider 6 is what makes the provider update the code: to deploy it with Terraform, put the package at `filename`, set `code_sha256 = filebase64sha256(...)` of it, and remove the `ignore_changes`.

Of each Lambda layer, `lambda` imports the latest version and the older versions a listed function uses, not the history of every version published: they all come from the lists of layers and functions, with no call per layer. A layer version gets a placeholder `filename` too, and ignores changes to it and to `source_code_hash`.

A KMS key is generated as the type Terraform has for it: `aws_kms_key` for a key whose material KMS made, `aws_kms_external_key` for one whose material was imported, and `aws_kms_replica_key` or `aws_kms_replica_external_key` for a multi-Region replica, which `aws_kms_key` refuses to read. The lister tells them apart from `kms:DescribeKey`, which it calls for every key already.

An API Gateway deployment gets `create_before_destroy`, as the provider's documentation recommends, since a stage refers to it. It doesn't get the `triggers` the documentation also recommends: AWS doesn't keep them, so set on an imported deployment, they would replace it on the first plan. A comment says how to add them, at the cost of that one replacement.

A load balancer listener that forwards to one target group keeps both `target_group_arn` and the `forward` block the import reads: the provider can't tell which of the two was set, and the configuration without either plans an update.

## Policy documents

Terraform writes a policy, such as a role's trust policy or a bucket's policy, as a `jsonencode({...})` call, and so do the roots, by default. `--policy-style document` writes each as an `aws_iam_policy_document` data source in `data.tf` that the argument reads, the way the provider's documentation does:

```hcl
resource "aws_iam_role" "app" {
  assume_role_policy = data.aws_iam_policy_document.app_assume_role.json
  name               = "app"
}

data "aws_iam_policy_document" "app_assume_role" {
  statement {
    actions = ["sts:AssumeRole"]

    principals {
      type        = "Service"
      identifiers = ["ec2.amazonaws.com"]
    }
  }
}
```

It covers the policies of IAM roles (`assume_role_policy`), IAM policies, the inline policies of roles, users and groups, bucket, queue, topic, KMS key, secret, ECR, EFS, Backup vault, Glue and API Gateway policies, the access policies of OpenSearch domains, and a VPC endpoint's policy. A `Statement` becomes `statement` blocks, with its `Sid` as `sid`, `Action` and `NotAction` as `actions` and `not_actions`, `Resource` and `NotResource` as `resources` and `not_resources`, `Principal` and `NotPrincipal` as `principals` and `not_principals` blocks with a `type` and the `identifiers`, and `Condition` as `condition` blocks with the `test`, the `variable` and the `values`.

`Id` is `policy_id`. An `Effect` of `Allow` and a `Version` of `2012-10-17`, the data source's defaults, are left out, as in a policy a person writes; `Deny` and `2008-10-17` are set. References the imported policy has, such as a bucket's ARN, stay references, and so do strings with `${...}`. A policy variable such as `${aws:username}` is written `&{aws:username}`, which the data source turns back into `${aws:username}`.

A policy is written so only where the data source writes the same policy, which ArkWarden Import checks, as the provider's data source writes it, before it changes the file: the policy must have only the keys the data source has arguments for, a `Version` and an `Effect` it can write as they are, and strings or references it can carry over. Otherwise the argument stays a `jsonencode` call, and the report and the README say which and why, for example:

- a key the data source has no argument for, an `Effect` or a `Version` it would have to guess, an empty list or an empty `Sid`, or a `Sid` repeated, which the data source rejects;
- a `Principal` that is a string other than `"*"`;
- a condition value that isn't a string, such as `"aws:SecureTransport" = false`, which the data source would write as the string `"false"`;
- a string with `&{` of its own, which the data source would make `${`, or a template with `%{` directives;
- a reference where the policy has one value, which may be a list.

`Principal = "*"` and `Principal = { AWS = "*" }` are different policies, and each is written as its own: the first as `type = "*"`, the second as `type = "AWS"`. A policy that says one action as a string and another as a list of one is written the same way, as the data source writes both, with a string where a set has one element and the elements sorted otherwise; the elements are a set, so repeats go.

The text of the policy may then differ from what AWS has, in the order of its elements and in a list of one, which the provider's comparison of policies, and of IAM's, treats as the same policy, so the plan stays clean. Where a resource's argument doesn't compare policies that way, the plan shows a change and that resource keeps its `jsonencode` call.

Policies in the calls of modules, such as a role in the curated IAM role module, stay as the module takes them.

## Services at end of life

Cloud9 (`cloud9`) and Data Pipeline (`datapipeline`) are closed to new customers; MediaStore (`media_store`) and WAF Classic (`waf`, `waf_regional`) have reached end of support. What still exists in them can be imported. `media_store`, `waf` and `waf_regional` are opt-in: `--services='*'` leaves them out, so that every import doesn't ask their retired APIs in every region, and they are listed only when `--services` names them.

`cloud9` lists only EC2 environments, as `aws_cloud9_environment_ec2`: an SSH environment has no Terraform type, so it is skipped with a log message. `media_store` leaves out containers being deleted; the provider has deprecated `aws_media_store_container` and will remove it in a future version. `waf_regional` also lists which load balancers and API Gateway stages each web ACL protects, as `aws_wafregional_web_acl_association`.

## Tags

Tags come from the Resource Groups Tagging API of each region listed, and of `us-east-1` for the global services, for the selection file's rules, the picker and the report.

That API lists tags by ARN, so resources whose ID isn't an ARN are matched through the ARN of their type where the catalogue knows it; IAM has none there: the account's authorization details give the tags of roles and users at no extra call, and `iam:ListPolicyTags` and `iam:ListInstanceProfileTags` give those of customer-managed policies and instance profiles, one call each, which `ReadOnlyAccess` grants and an import that leaves those types out doesn't make.

Only the services of the listed resources are asked for, so a run of a few services doesn't read every tagged resource of the region. In the generated configuration, the tags all resources of a root share move to the provider's `default_tags`; `aws:` tags stay on the resources.

## Filtering

`--id` applies to every service, by the type without `aws_`:

```sh
arkwarden-import aws --services=vpc,subnet --regions=eu-west-2 --all --id=vpc=vpc-0a1b2c3d
arkwarden-import aws --services=s3 --regions=eu-west-2 --all --id=s3_bucket=my-logs,my-assets
```

`--tag` works for three services: EC2 instances (`ec2_instance`), EBS volumes (`ebs`) and API Gateway REST APIs (`api_gateway`). The first two pass it to the EC2 API; the third checks each REST API's tags. It applies to all three:

```sh
arkwarden-import aws --services=ec2_instance,ebs --regions=eu-west-2 --all \
  --tag Environment=prod
```

See [Filtering](usage.md#filtering) for the syntax.

`ARKWARDEN_IMPORT_SQS_PREFIX`, when set, makes the `sqs` service list only the queues whose names start with it. Its old name, `SQS_PREFIX`, is still read when the new one isn't set.

## Services listed through Cloud Control

Some services have no lister of their own: they list their types through the [Cloud Control API](https://docs.aws.amazon.com/cloudcontrolapi/latest/userguide/what-is-cloudcontrolapi.html), which lists the resources of any CloudFormation type. They are the catalogue's types with a `cloud_control` entry, grouped by service, such as `eventbridge`, `config` and `guardduty` (see [Catalogue](catalogue.md)). Adding a type that way takes a catalogue entry, not code.

A type whose Cloud Control identifier isn't what Terraform imports it by can't be listed that way: the catalogue ties the two together. `aws_transfer_server` (the identifier is the ARN, Terraform wants the server ID) is listed by the `transfer` lister, one `ListServers` call a page, which records the ARN and builds the server ID from it. `aws_bedrock_guardrail` (an ID and a version) is listed by the `bedrock` lister, one `ListGuardrails` call a page, which records the ARN and the version, the draft, and builds the ID and version from them.

`aws_backup_selection`, what a backup plan backs up, is imported by its plan's ID and its own, which the Cloud Control identifier joins in a form AWS doesn't document. So the `backup` lister lists the plans with `ListBackupPlans` and the selections of each with `ListBackupSelections`, one call a page, only when the import may keep the type, and the vaults with `ListBackupVaults`. The plan AWS creates for EFS automatic backups is left out with its selection. `aws_dlm_lifecycle_policy` is listed by the `dlm` lister, one `GetLifecyclePolicies` call a region, which tells a default policy from the others: the AWS provider doesn't read `default_policy` back, so importing one would change it, and the default selection leaves it out.

`aws_quicksight_analysis` (an account and an ID, and listing needs the account) is listed by the `quicksight` lister, which takes the account from STS, once for the run, and lists the analyses with `ListAnalyses`, one call a page, leaving out a deleted one. `aws_ssoadmin_permission_set` (a permission set and its instance, and listing needs the instance) is listed by the `ssoadmin` lister, which finds the region's IAM Identity Center instances with `ListInstances` and lists the permission sets of each with `ListPermissionSets`, which gives their ARNs, so nothing is read per permission set.

`aws_cognito_user_pool_domain` has no Cloud Control list at all: the `cognito` lister reads each user pool's domain from its description, one `DescribeUserPool` per pool, only when the import may keep the type.

## Types listed through Terraform

A type no service lists, and that has a list resource in the AWS provider, can be listed through Terraform with the `query` service: `--services=query --query-types=aws_flow_log`, or `--query-types=@catalogued` (see [Listing through Terraform](usage.md#listing-through-terraform)). Their tags are read from the Tagging API where it can tell which resource is meant. Each region's import takes the resources whose identity has a region, and the global import those without one, such as IAM's. Terraform reads them with the credentials the import uses, so the role needs the same read access as the provider's own plan.
