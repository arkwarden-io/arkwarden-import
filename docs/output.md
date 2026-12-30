# Output

## Layout

Roots go under the `--out` directory, `<out>` below, which is `infrastructure` unless set. By default each root is one state boundary: `<out>/<provider>/<account>/<region>/`, with `global` for global services such as IAM. Azure uses the subscription and the resource group instead (`all` for the whole subscription), and Google Cloud the project and the region (`global` for what belongs to no region, and for every subnetwork, which goes with its network); see each cloud's page.

`<provider>` is the command that imported it, `aws`, `azure` or `google`, whatever the Terraform provider: Azure roots use `azurerm`, and Google roots `google-beta` with `--beta`. `--layout` can change that, with `{account}` and `{region}` as well as `{out}`, `{provider}` and `{service}`. A layout starts with `{out}/`, so the roots stay under `--out`, and uses no other placeholders.

Where an import has several roots, such as `global` and each region, each goes in a directory of its own under the layout's, with or without a trailing slash. With `--env-tags` or `environments:`, a layout of its own needs `{env}`.

A root with more than `--split-threshold` resources (1,500 by default) is split by service, so plans of a big estate stay cheap: Terraform plans a root as one graph, and the clean-up plans it again after every step, so the time it takes grows faster than the root does (in a test with 2,500 resources, seven roots took 12 minutes where two took 21). The root then becomes a root for each service under the same directory, `<out>/<provider>/<account>/<region>/<service>/`, as `--layout={out}/{provider}/{account}/{region}/{service}/` would put them.

As with that layout, what a root uses of another root's resources it reads through a data source, or a variable with a default (see [Tidying](#tidying)). Each root of the default layout is counted on its own, so a small region next to a big one stays whole, and with `--env-tags` each environment's root is. `--split-threshold=0` never splits; a `--layout` of your own is never split, and neither are the roots of the configuration file's [environments](configuration.md#environments).

The report lists each root it split, with the roots it became (`split_roots` in `report.json`). An `--incremental` import leaves what an earlier import generated in its root, and counts only what it adds.

With `--env-tags=Environment` (any tag or label keys, first match wins), each environment gets roots of its own, with their own state: `<out>/envs/<env>/<provider>/<account>/<region>/`, or wherever `{env}` is in `--layout`. A resource without the tag, such as a bucket's versioning or a subnet's route table association, goes with the tagged resource whose ID its import ID contains, a child import with its parent, and anything else to `shared`. With `--default-env=<env>`, such as `--default-env=dev`, that anything else goes to `<env>` instead, in each account, subscription and project the run imports; without it, `shared`.

Environment names, tag values and `--default-env` alike, are directory names: in lower case, with other characters made dashes, so `Prod`, `PROD` and `prod` are one environment, `envs/prod/`. `--default-env` goes with `--env-tags` or `{env}` in `--layout`, and not with `environments:` in the configuration file. References to what another root manages read it through a data source, where its type has one. Identical shapes in different environments share one generated local module, called from each root. Environments are opt-in: an earlier import's roots keep their paths, so `--incremental` never generates a resource twice.

With `environments:` in the [configuration file](configuration.md#environments), environments go by account, subscription or project instead, with tags only where several environments share one, and their roots go to the same places: `<out>/envs/<env>/<provider>/<account>/<region>/`, or wherever `{env}` is in `--layout`. An account, subscription or project no environment names keeps the layout without environments.

A root an earlier import generated into the same `--out` never moves, as its state key comes from its path: it keeps the resources the environments would now put under `envs/<env>/`, and the report names it, under Kept where they were (`kept_roots` in `report.json`). With `--regenerate`, it hands them over to the roots of their environments instead, where removed blocks can take them all (see [Environments](configuration.md#environments)).

The roots each stack (provider, region and `{service}`) has in the configuration file's environments then merge into one root they share, `<out>/<provider>/<region>/` by default, with what differs between the environments in `vars/<env>/terraform.tfvars`, their import IDs in `vars/<env>/imports.tfvars` and their backends in `vars/<env>/backend.hcl`; the roots they had are kept under `<out>/.arkwarden-import/premerge/`. A stack whose merged root wouldn't plan as each environment's own root did keeps them. The report lists both, under Environments merged and Environments kept apart (`merges` in `report.json`, and `merged_into` on each directory merged); see [Merging environments](configuration.md#merging-environments).

## Files

Each output directory gets:

| File | Contents |
|---|---|
| `versions.tf` | `required_version` from the oldest Terraform release the configuration works with, within its major release: 1.5, which brought import blocks (`>= 1.5, < 2.0`), or the release a later feature it uses came with, such as write-only arguments (1.11), or the lowest version a module it calls requires. And the provider pinned to its newest minor release line, such as `~> 6.67`, unless a module it calls accepts only older releases, or the provider's newest releases can't import. Two provider releases are held back for that reason: AWS provider 6.74.0 and later, and azurerm 5.16.0 and later, generate configuration Terraform rejects. So the AWS provider is pinned to the patch releases of 6.73 (`~> 6.73.0`) and azurerm to those of 5.15 (`~> 5.15.0`) until a release that imports again is out (the caps are in `internal/importer/provider_caps.json`, which the schema-metadata workflows read too). The report says which held it back. While the [hold on HashiCorp releases](versions.md) lasts, a provider constraint also stops at the provider's last release before 5 December 2026 (`~> 8.12, <= 8.12.0`), whatever else the constraint says. With `--match`, the constraints are those your repository's roots require where they fit this (see [Matching an existing repository](usage.md#matching-an-existing-repository)) |
| `providers.tf` | The provider configuration |
| `imports.tf` | One `import` block per resource. Delete it after the first `terraform apply` |
| `moves.tf` | Only for a root generated again with `--regenerate` whose resources have other addresses than before: a `moved` block for each, from where the root's state has it. A resource that goes to another root of the run, or that is of another name of its type now, such as an `aws_alb` that is an `aws_lb`, gets a `removed` block, with `destroy = false`, instead (see [Roots between which resources move](#roots-between-which-resources-move)). Delete it with `imports.tf` after `terraform apply` |
| `network.tf`, `s3.tf`, `iam.tf`, ... | The configuration Terraform generated for the resources, a file per service: the network's resources (VPCs, subnets, route tables and their routes, gateways, security groups and their rules) together in `network.tf`, the others in their service's file. Where one inventory API lists every type (Azure Resource Graph, Google Cloud Asset Inventory), a family of types shares a file instead: every `azurerm_storage_*` type in `storage.tf`, `azurerm_key_vault_*` in `key_vault.tf`, `azurerm_log_analytics_*` in `log_analytics.tf`, Google's managed zones and record sets in `dns.tf`, `google_storage_*` in `gcs.tf`, `google_pubsub_*` in `pubsub.tf`, and service accounts, custom roles and the project's IAM members in `iam.tf`; a type of no family gets its own file, such as `backend_service.tf`. What the [`query` service](usage.md#listing-through-terraform) lists through Terraform goes with its family too, or else with the service that lists the most types of its family, such as `aws_s3_bucket_inventory` in `s3.tf` with the buckets, and a type of no listed family in its own file, such as `flow_log.tf`. A module call goes with the first resource it took |
| `variables.tf` | Only if there are secrets or values of other roots: a `sensitive` variable, with no default, for each secret value (see [Secrets](#secrets)). Set the variables before planning, from your secret store (AWS Secrets Manager, Azure Key Vault, Google Secret Manager) or with `TF_VAR_<name>`, keeping the values out of version control. Write-only arguments (`*_wo`) stay unset. Also a variable, with its value as the default, for each ID, ARN or DNS name of a resource another root manages that no data source reads (see [Tidying](#tidying)) |
| `.terraform.lock.hcl` | The provider version, with its checksums for every platform, the same for every directory of one import. Commit it (see [Provider and Terraform releases](versions.md#commit-the-lock-file)) |
| `rejected.hcl` | Only if some resources couldn't be imported: their `import` block and generated configuration, under the errors Terraform reported. Terraform doesn't load this file. Fix a resource and move its import block into `imports.tf` and its resource into the configuration, or leave it out. A resource that reads secret variables names them: declare them in `variables.tf` when you move it back. Rejected resources make the import exit non-zero unless `--allow-partial` is set (see [Provider errors](provider-errors.md)) |

An import never uses a `.terraform` directory a root already has: it keeps Terraform's working files for that root in a private directory of the run, so run `terraform init` there yourself if it isn't initialised.

Each directory also gets a `README.md` with what was imported and the steps left to take (with what it has that is no longer in the cloud, when `--incremental` adds to it), and the output directory gets a `.gitignore` for state, plans, `.terraform/` and `.tfvars` files. One it already has keeps its lines in their order, and gets the entries it lacks at its end. Resource labels are described under [Resource labels](#resource-labels).

## Applying the roots

ArkWarden Import writes configuration and no state. You don't create or edit a state file first: the import blocks in `imports.tf` tell Terraform to read each resource into the state on the first `terraform apply`. Take each root under management in its own directory:

1. Decide where its state goes. With a `backend` in the [configuration file](configuration.md), each root gets a `backend.tf` with a state key of its own (a later import keeps one you changed, but `--regenerate` replaces it and names it); if the storage doesn't exist yet, `arkwarden-import bootstrap` writes a root that creates it. Without a backend, there is no `backend.tf`, and Terraform keeps the state in `terraform.tfstate` in the root's directory, which the output's `.gitignore` keeps out of version control.
2. If the root has `variables.tf` with `sensitive` variables, set them (see [Secrets](#secrets)): from your secret store or with `TF_VAR_<name>`. The root's README lists them.
3. Run `terraform init` and `terraform plan` with credentials that can read the resources, and write to the backend if there is one. The plan imports every resource and changes nothing. For a root generated again whose `moves.tf` moves resources, the plan says each of those "has moved to" its new address, rather than destroying it and creating it again. Where the README's checks list updates to arguments the provider keeps only in state, such as a Google Cloud resource's `labels` and `terraform_labels`, the plan shows those updates too.
4. Run `terraform apply`. It writes the resources into the state and changes nothing in the cloud. Where the plan has no updates, read access is enough. The Google Cloud provider is the exception: it applies the updates of `labels` and `terraform_labels` by updating each labelled resource to the labels it already has, so apply with credentials that may update those resources, such as your deployment identity.
5. Delete `imports.tf`, and `moves.tf` if the root has one: the resources are in the state, at their addresses.

The roots can be applied in any order, but for roots between which resources move (see below). What one root reads of another's resources, through a data source or a variable with a default (see [Tidying](#tidying)), already exists in the cloud. Roots that call generated local modules refer to `<out>/modules/` by a relative path, so keep the output directory together, as it is, when you commit it.

Some resources need a decision first:

- **Resources already in another state.** Import with `--managed-state` pointing at that state, and they are left out, so no resource ends up in two states (see [Choosing what to import](usage.md#choosing-what-to-import)). Importing them again into a new state would give them two owners.
- **Rejected resources.** `rejected.hcl` holds what Terraform couldn't import or generate valid configuration for, with its errors. Terraform doesn't load the file, so the root plans and applies without them. Fix a resource and move its blocks into `imports.tf` and the configuration before applying, or leave it out. [Provider errors](provider-errors.md) maps the common errors to their fixes.
- **New resources later.** Run the import again with `--incremental` to add them to the roots (see [Usage](usage.md#choosing-what-to-import)). Once you have deleted a root's `imports.tf`, also pass `--managed-state`, such as `backend`, so that the import knows what the root has.

### Roots between which resources move

With `--regenerate`, a resource can go from one root to another, such as when `--env-tags` or `--layout` changes. If the run generates both roots, the root it leaves gets a `removed` block for it in `moves.tf`, with `destroy = false`, and the root it goes to imports it; if the run generates only the root it goes to, it stays where it is, and is left out of the other.

A root left with no resources keeps only `versions.tf`, `providers.tf`, `moves.tf` and its README. A root environments share that the run leaves with no resources, in any environment, keeps only what each environment plans it with, and `moves.tf` (see [Merging environments](configuration.md#merging-environments)). Both READMEs list these resources under Moves, and so do the report and `report.json` (`departed`).

Apply the root the resource leaves first: its plan says Terraform will forget the resource, not destroy it, and its apply removes it from that root's state. Then plan and apply the root it goes to, which imports it. Applied first, the new root would import a resource the old root's state still has, and both would manage it.

A handover can fail halfway, when one of the two roots fails. Where it can, the run generates the root a resource goes to first: if it doesn't import the resource, the root the resource leaves is left as it was, so it keeps the resource. If the root the resource leaves fails after the new root imported it, both roots now have it: generate the failed root again with `--regenerate` before applying either.

If the two roots are generated the other way round, as when each hands resources over to the other, or the run generates them at the same time, and the new root fails, the old root's `removed` block would make its state forget a resource no root imports: don't apply the old root until the new root, generated again, imports it. The run warns of each such resource, and the report and `report.json` (`incomplete_handovers`) list them, with the root that failed.

`removed` blocks with `lifecycle` need Terraform 1.7 or OpenTofu 1.10, so a root that has them requires 1.10 or later, as its README says. Only those roots do: the root a resource goes to, and a root whose `moves.tf` has only `moved` blocks, keep the release their configuration needs.

## What stays yours

An import writes what the cloud says about each resource. What the cloud doesn't say can't be in the configuration, so it stays yours to manage, after the import as before it:

| What | In the output | What to do |
|---|---|---|
| A Lambda function's or layer's code package | A placeholder `filename`, such as `lambda/<function>.zip`, that `lifecycle { ignore_changes }` ignores, with a comment | Keep deploying the code as you do, or follow the comment to deploy it with Terraform |
| Secret values the cloud returns, such as a password in an environment variable or a token in user data | A `sensitive` variable without a default in `variables.tf` (see [Secrets](#secrets)) | Set it before each plan, from your secret store or with `TF_VAR_<name>`, and keep it out of version control |
| Values the cloud never returns, such as a database's master password, and write-only arguments (`*_wo`) | Nothing | Nothing for the import: the resource keeps what it has. Set the argument only to change the value |
| Arguments the provider keeps only in state, such as an Auto Scaling group's `force_delete` or a database's `apply_immediately` | Nothing; the first plan may set them in the state alone, and the README's checks list it | Set them in the configuration if you want other than the provider's default |
| Resources Terraform couldn't import or generate valid configuration for | `rejected.hcl`, with Terraform's errors | Fix them and move them into the root, or leave them out (see [Applying the roots](#applying-the-roots)) |
| Resources the import leaves out: what the cloud manages itself, what another state or tool manages, and types Terraform can't import, such as an AWS VPC's main route table or a Dataproc cluster | The report, with the reason for each | Manage them where they are managed; the selection file can include most of them (see [Choosing what to import](usage.md#choosing-what-to-import)) |

## Resource labels

The label of each resource block (the `NAME` in `resource "TYPE" "NAME"`) follows the [HashiCorp style guide](https://developer.hashicorp.com/terraform/language/style): lower case words joined by underscores, made from what a person knows the resource by rather than from its ID.

- **The name in the cloud:** a resource's name, or on AWS its `Name` tag where it has one; on Google Cloud, the resource's own name or display name (`google_pubsub_topic.orders`, not its full name), a record set's zone, name within the zone and type, and an IAM grant's member and role (`google_project_iam_member.deployer_run_invoker`). Words of a camelCase name stay apart (`AllowHttpApi` becomes `allow_http_api`), and a name that repeats itself, such as a cluster's name in front of a service named after the cluster, says it once.
- **Something human for what has no name:** an API Gateway route by its route key (`GET /hello` becomes `get_hello`), a stage by its name, an integration by the function or host it calls, a load balancer listener by its protocol and port (`http_80`), a VPC endpoint by its service (`s3`), a KMS key by its alias, an SNS subscription by its endpoint and protocol, a Route 53 record by its name in the zone and its type (`www_cname`), an Azure subnet's route table or security group association by the subnet (`app`).
- **What it belongs to, by its name:** where a resource is known by another's ID, the label uses that resource's name: a route table association or a route table without a `Name` tag after its subnet, an Elastic IP after its instance.
- **Without what the root already says:** a label drops the words of its resource type (`aws_sqs_queue.orders`, not `orders_queue`), the abbreviation the cloud's own naming guidance gives the type where the name holds it as a word (`azurerm_key_vault.app_prod` for `kv-app-prod`, not `kv_app_prod`; Azure and Google only, AWS has none), and the prefix most of the root's names share, such as a project's name (`aws_ecs_service.web`, not `shop_prod_web`). A resource whose type the root has no other of is labelled `main`, or `this` with `--match` where your repository's roots do (see [Matching an existing repository](usage.md#matching-an-existing-repository)), and a module call built around it is named after its type (`module "vpc"`).

Labels are unique per type: a label two resources would share gets `_2`, `_3` and so on, in import ID order, so the same resources get the same labels on every run whatever order they are listed in.

`--incremental` and `--resume` match resources by their import IDs, not their labels, and an incremental import never takes a label the root uses, nor labels a new resource `main` when the root already has one of its type.

`--regenerate` keeps the label a resource had while its name gives it still, so a root's `main` stays `main` when a second resource of its type appears, and gives no resource an address another had or a moved block names.

## Secrets

ArkWarden Import never writes a secret value into its output: not into the configuration, the report, the README or its logs. Terraform leaves out the values the provider marks sensitive, such as a `SecureString` SSM parameter's `value`, but writes all the others, and providers don't mark the values of maps and JSON documents.

So ArkWarden Import looks through every string of the configuration Terraform generated, nested maps, lists and JSON documents included, such as a Lambda function's environment variables, an ECS container definition, an App Service's app settings and connection strings, or a Cloud Run container's env and a VM's metadata. A value is a secret when:

- it has the format of a credential, wherever it is: a private key, a token with a known prefix (GitHub, GitLab, Slack, Stripe, Google API keys, ...), a JSON Web Token, an AWS access key ID with its secret access key in the same value (an ID alone is an identifier, not a credential), a password in a URL (one with a `/` in it, or an `@` in the user name, too) or a connection string, a long or random `code`, `key`, `sig` or `subscription-key` parameter in a URL's query, an Azure storage or shared access key, a SAS signature, an `Authorization` header's Basic or Bearer credentials, a Slack, Discord, Microsoft Teams or Zapier webhook URL;
- or, as the value of a key someone named, such as an environment variable, its name says it is one (`SECRET`, `TOKEN`, `PASSWORD`, `PASSWD`, `PWD`, `API_KEY`, `PRIVATE_KEY`, `ACCESS_KEY`, `CLIENT_SECRET`, `CONNECTION_STRING`, `CREDENTIAL`, `AUTHORIZATION`, `BEARER`, `COOKIE`, ...), unless the name ends in what identifies or configures a secret rather than holds it (`SECRET_ARN`, `TOKEN_URL`, `ACCESS_KEY_ID`, `TOKEN_TTL_SECONDS`). Every such value that isn't empty is a secret, however short or common (`admin`, `abc12`, `default`), and spaces and digits don't stop it being one, as a passphrase or a PIN has them. The exceptions are values that are clearly settings or references: `true`, `false`, `yes`, `no`, `on`, `off`, `enabled`, `disabled`, `required`, `optional`, `none`, `null`; the numbers `0` and `1`, and a number whose name says it counts or limits something by the word it starts or ends with (`MAX_TOKENS`, `MIN_PASSWORD_LEN`; under a name that says password, secret or PIN, only up to three digits); an ARN, a reference to a secret store, a path, or a URL without credentials. A number in a JSON document, such as `{"db_password": 84629137}`, counts too;
- or it is random enough to be a key: 20 or more characters of hex or mixed-case base64, unless its name says it is a digest, a version or an ID (`SOURCE_HASH`, `IMAGE_TAG`);
- or it is a script an instance runs, such as user data (decoded from base64, as a launch template keeps it) or a Compute Engine startup script, and the script holds a credential or, on one of its lines, sets a name that says it is a secret to a value written in the script (`export DB_PASSWORD='...'`, `API_TOKEN=... ./run.sh`, `--api-token ...`, `password: ...`, `mysql -p'...'`), rather than one it reads, as `DB_PASSWORD=$(aws secretsmanager ...)` does. The whole script then moves into the variable. In a list of arguments (`args`, `command`, `entrypoint`), the entry after a flag that names a secret is the value (`["--password", "..."]` and `["--client-secret", "..."]`; mysql's `-p` followed by an entry of its own asks for the password, so that entry is the database), and only that entry moves.

Until those secrets are moved out of `generated.tf`, the root's directory is private to the user running ArkWarden Import (mode 0700 on Linux and macOS); it gets its mode back once they are, and stays private should the import fail before then. A root that fails to generate, or whose G6 secrets check fails (see [Verification gate](#verification-gate)), keeps none of the files the import wrote, so `--allow-partial` leaves it out of the output: only its checkpoint under `.arkwarden-import/` stays, so that a later run generates it again.

A root an earlier import generated is left as it was instead (see [Choosing what to import](usage.md#choosing-what-to-import)).

So is a root `--incremental` adds to, should adding fail or the root then fail G6. On Windows, where a mode restricts nothing, the directory gets an access list instead that grants access to your user, SYSTEM and Administrators only and inherits nothing from the folder above, so what Terraform writes into it is private too, even at the root of a drive such as `D:\` or on a shared folder; once the secrets are out, the directory gets its own access list back, with what it inherits.

ARNs, IDs and UUIDs, URLs without credentials, paths, booleans, references to secrets kept elsewhere (`@Microsoft.KeyVault(...)`, `{{resolve:...}}`, Secret Manager names), and, unless their name says they are secret, short values, numbers and text with spaces are left as they are.

A short secret (fewer than 6 characters) or a common word such as `default` is taken out of its place only. ArkWarden Import doesn't search other text for it, because that would damage unrelated output: if a provider's error message or another argument repeats it, it stays there. Tags and labels have the credential formats and the names looked at, as the export of an inventory has, inside a JSON document in a string too (an ECS container definition's `tags`, as an object or a list of key and value pairs), but not the shape of a value: a tag named `db_password` or `ApiToken` is a secret, and one named `Owner` or `token_type`, or holding a hash or an ID, is not. That is a limit, and the only one: a secret pasted as the value of a tag whose name only mentions one (`token_type`, `SECRET_ARN`), and that isn't in a credential format, stays in the code, as does any other value with no credential format under a name that doesn't say it is a secret (the entropy check reads environment variables and metadata, not tags). A value in a credential format never stays, whichever tag, environment variable, container definition, app setting, metadata item, label or script holds it. Look at such tags before you commit. Each secret becomes a reference to a new `sensitive` variable without a default, named after the resource and the key (`var.aws_lambda_function_api_webhook_secret`), listed in `variables.tf`, the README and the report.

A value inside a JSON string is replaced in place (`${jsonencode(var.name)}`, which escapes whatever the variable is set to) where it reads the same, and a value the string repeats is one variable (a short or common value only where every repeat of it is a secret); otherwise the whole string moves into the variable. ArkWarden Import's own plans read the values from a private temporary file outside the output, deleted when the directory is done, or when the import is interrupted or terminated (a run killed outright leaves one, which the next run removes after a day), so they stay clean.

An AWS access key ID used as a tag key isn't a secret, but gets a warning in the README and the report.

The gate reads each root. Once the report, the checkpoints, the selection file, the drift report and the roots' files are written, ArkWarden Import reads those too, and replaces any credential of the formats above with `(sensitive value)`, in JSON documents string by string, so that they stay valid, and says in the log which file held one and of what format, never the value. A credential it finds in a `.tf` file it doesn't edit: the import fails, naming the file. Log lines, the text a command prints and the documents `export` writes are looked through the same way: a log or terminal line has a credential replaced, and an export document that holds one isn't written. The saved inventory under `.arkwarden-import/inventory` is the exception: it is the cloud's own listing, as sensitive as state, so it is private to your user (mode 0600) and kept out of version control, and `export` filters it before anything leaves the machine.

A sensitive argument the cloud never returns, such as a database's master password, is left out instead: the imported object holds no value for it, so the configuration plans clean without it, where a variable would make the plan set a password, and turn off one the service manages. Only an argument the provider's schema requires, or one the imported object holds a value for, becomes a variable.

The AWS provider marks every SSM parameter's `value` sensitive, but only a `SecureString`'s is secret: a `String` or `StringList` parameter's value is written into the configuration as it is (as `value`, which plans clean after import, where `insecure_value` would plan an update), unless it looks like a secret all the same, such as a parameter named `/app/db_password`.

## Tidying

Terraform writes every argument of a resource it generates configuration for, in alphabetical order.

ArkWarden Import tidies that into what a person would write, in this order, and keeps each step only if a new plan has each resource plan the change it had before, the same actions on the same attributes, not only the same totals (the layout, which changes nothing Terraform reads, needs none): defaults and empty values go, literals become references and data sources, shared tags and repeated identifiers become locals, clusters become module calls, and the result is laid out as HashiCorp's style guide has it.

Every plan reads each imported resource from the cloud again, so steps that follow each other, such as references, data sources, shared tags and repeated identifiers, are checked together by one plan, and one at a time only when that plan differs; a step that changes nothing needs no plan.

Optional arguments that only repeat a default go: arguments set to `null`, optional arguments set to the provider's default, whatever it is (`false`, `0` and `""` as much as an IAM role's `path = "/"` or `max_session_duration = 3600`), and nested blocks left with nothing set (`ttl {}`).

The providers' schemas don't say what their defaults are, so the plan decides: ArkWarden Import leaves every candidate out at once, validates, which needs no cloud, and puts back what that rejects, such as one of two required alternatives, then plans and puts back the arguments of each resource whose plan would change, all of a resource's if its plan changes again. A few plans settle a whole directory. Computed arguments set to a value keep it: leaving one out never shows in the plan, so it could hide a real setting.

The defaults the provider or the cloud gives those are in the [catalogue](catalogue.md) (`defaults`, by provider version where a major release changed them), such as a Google Cloud bucket's `storage_class = "STANDARD"`, a subscription's seven days of message retention, or a firewall rule's priority 1000; they go too, where the plan stays the same.

The providers' code does say what their schemas don't, and ArkWarden Import carries that: each argument's default and which arguments exclude or need each other, read out of the AWS, AzureRM and Google providers at one release (see [Catalogue](catalogue.md#schema-metadata)).

Where the root uses that release, an argument set to its default goes without a validation having to allow it, an argument set to anything else stays without a plan having to show that, and of two arguments that can't be set together (a subnet's `availability_zone` and `availability_zone_id`) one goes right after the plan that generates the configuration, instead of after a validation reports them, the same one the repair would take.

Where the root uses another release of the same major version, the defaults still go, but conflicting arguments wait for validation to report them; where it uses another major version, the defaults only add candidates, which the plan decides as above. A default the plan shows changing a resource goes back, whatever the metadata says, and the final plan checks every resource.

Empty values (`""`, `[]`, `{}`) of optional arguments go too, and so do nested blocks that set nothing but zero values (`access_logs { bucket = "", enabled = false }`), even where the provider computes the argument: an explicit `dns_servers = []` or `access_policy = []` would remove what a separate resource, such as `azurerm_virtual_network_dns_servers`, sets, and left out, the argument keeps what the cloud has. The catalogue's `keep_empty` keeps the few whose empty value the provider documents as a setting of its own.

Literals that are another imported resource's ID or ARN become references: `vpc_id = aws_vpc.main.id`, `role_arn = aws_iam_role.app.arn`. An argument named after a resource type refers to that resource by name, for example `bucket = aws_s3_bucket.logs.bucket`. Values several resources share are skipped, unless one is the others' parent (a bucket and its configuration resources). So are references that would make resources depend on each other in a loop.

The other values that identify a resource in the same directory become references too:

- **Short IDs and names**, where the argument names the resource's type, ignoring a suffix such as `_id` or `_name`: `rest_api_id = aws_api_gateway_rest_api.shop.id`, `log_group = aws_cloudwatch_log_group.fn.name`, an alarm dimension's `QueueName = aws_sqs_queue.orders.name`. An argument that takes IDs (`_id`, `_arn`) also refers to the one resource whose ID it is when the ID looks generated (six characters or more, with letters and digits): `parent_id = aws_api_gateway_rest_api.shop.root_resource_id`.
- **Attributes the provider computes** to identify a resource, preferring the one the argument names: `target_key_id = aws_kms_key.main.key_id`, `zone_id = aws_route53_zone.shop.zone_id`, a load balancer's `dns_name`, a distribution's `domain_name` and a bucket's `bucket_regional_domain_name`, as a CloudFront origin names it. An ECS service's `task_definition = "web:3"` becomes `"${aws_ecs_task_definition.web.family}:${aws_ecs_task_definition.web.revision}"`, as the provider reads it back.
- **IDs inside longer strings**, matched only as whole segments between `/` and `:`, the longest first: `target = "integrations/${aws_apigatewayv2_integration.orders.id}"`, `source_arn = "${aws_apigatewayv2_api.http.execution_arn}/*/*"`. Names, strings with spaces such as descriptions, and the IDs of resource groups and projects, which start every ID in them, stay as they are.
- **An Azure resource's `location`**, when it is its resource group's and the resource is in that group: `location = azurerm_resource_group.app.location`.
- **The Azure tenant**, as a Key Vault's `tenant_id = data.azurerm_client_config.current.tenant_id`, with the data source in `data.tf`.

A Google self link refers to its resource on either host Google's APIs use, as a private DNS zone's `network_url` names its network on `compute.googleapis.com`.

A value several resources have stays a literal, unless the argument names one's type or another argument of the same block refers to one (a Route 53 alias's `zone_id` follows its `name`). Tags and labels never become references, nor do region-wide settings whose ID is the region. The references are kept only if a new plan shows no extra changes. That is checked by resource: where a resource then plans differently, it keeps only the references of whole IDs and ARNs, or none, and the others keep theirs.

A resource the import listed but the selection left out, such as a default VPC or a default security group, is read through a data source instead: `security_groups = [aws_security_group.web.id, data.aws_security_group.sg_0abc1234.id]`, with the `data` blocks in `data.tf`. This only happens when the resource type has a data source that reads it by its ID, and the result is checked by plan in the same way. Resources another root of the same import manages are read the same way.

That includes the roots of the account's other regions: with `--regions`, AWS lists the global services, us-east-1 and every region before it generates any root, so a region's roots refer to the global root's IAM roles and policies, and the global root to regional resources, such as a CloudFront distribution's ACM certificate in us-east-1. A Google Cloud project's regions and its global root refer to each other the same way. Another account's, subscription's or project's roots are left out, as its resources are read with other credentials.

Where no data source can read what another root manages, such as a regional VPC, load balancer or KMS key in the global root, whose provider is in another region, or a role's ARN, the value becomes a variable in `variables.tf` that says where it comes from, with the value as its default: `role = var.app_role_arn`, with `description = "The ARN of aws_iam_role.app, which the root aws/123456789012/global manages. The default is its value when this root was imported."`.

That covers IDs, ARNs (an IAM role's, after its path; a KMS key's), names where the argument names the type (`iam_instance_profile = var.ci_profile_name`), and a load balancer's DNS name or a bucket's regional domain name, as a CloudFront origin's `domain_name`. To keep roots in step, set the variables from the other root, for example from its outputs or state. A Google network, which is global, is read by a data source in the regional roots instead, whose routers name it by its self link: `network = data.google_compute_network.main.self_link`, with `name` and `project`.

What AWS manages in every account is read by name: the managed CloudFront cache, origin request and response headers policies (`cache_policy_id = data.aws_cloudfront_cache_policy.caching_disabled.id`, with `name = "Managed-CachingDisabled"`), and the AWS-managed EBS key, where an instance's, volume's or launch template's `kms_key_id` is a key no root manages (`data.aws_kms_alias.ebs.target_key_arn`, with `name = "alias/aws/ebs"`). The plan keeps a lookup only where it reads the same value.

A root reads its own AWS account, Azure subscription or Google Cloud project, and its own region, from data sources, as a merged root does (see [Configuration](configuration.md)), where the import knows which it lists in: `function_name = "arn:aws:lambda:${local.aws_region}:${local.aws_account_id}:function:app"`, and `owner_id = local.aws_account_id` where the account is the whole value, with `aws_account_id = data.aws_caller_identity.current.account_id` and `aws_region = data.aws_region.current.region` in `locals.tf` and the data sources in `data.tf`.

Only the parts of ARNs, URLs, resource paths (`projects/...`, `/subscriptions/...`), hosts and emails count, and whole values: `eu-west-2a` keeps its zone, and names such as `logs-eu-west-2`, `app-prod-orders` or the log group `/app/eu-west-2` keep the region or project they happen to hold. The global root reads its account only, as its provider is in us-east-1, not a region of its own. Tags, object keys, import IDs, variable defaults and data sources' arguments keep their literals, and a root whose values hold none of them gets no data source or local.

Repeated values move into `locals.tf`:

- **Shared tags:** the tags most tagged resources in a directory share, key and value, become `local.tags`: those more than half of the resources with tags of their own have. Resources the import found with other tags, such as ones another team or tool manages, don't stop the move. On AWS they are applied through the provider's `default_tags`, and each resource keeps only its other tags and its own value of a shared tag, which wins over the provider's.

    AWS records every tag in `tags_all`, so `default_tags` must not tag a resource that doesn't have the tags, such as an untagged IAM user: those resources use a second configuration of the provider, `provider = aws.without_default_tags`, the same but for `default_tags`. If a plan shows that `default_tags` changes anything all the same, the resources that have the tags set `tags = local.tags`, or `merge(local.tags, { ... })` with their other tags, instead.

    On Google Cloud, labels shared the same way become `local.labels`, applied through the provider's `default_labels` (`google.without_default_labels` for the resources without them); `goog-` labels stay on the resources. On Azure, where azurerm has no such setting, each resource and module call that has the shared tags sets `tags = local.tags`, or `merge(local.tags, { ... })` with its other tags and its own values; `hidden-` tags stay on the resources. The move is kept only if a new plan shows no extra changes.
- **Repeated identifiers:** IDs and ARNs used three or more times (`vpc_id = "vpc-0abc1234"`) become locals named after the argument that uses them (`local.vpc_id`).

AWS resources don't repeat `region` (the provider's) or the computed `tags_all`, at the top or in nested blocks such as an instance's `root_block_device`. Google Cloud resources left in the root don't repeat the provider's `project` and `region`, where the provider gives them its own (curated modules take the project as an input, which refers to the project where the root manages it: `project_id = google_project.main.project_id`), or `deletion_policy` at its default (`DELETE`, or `PREVENT` for a project), which is the provider's setting for `terraform destroy`, not the resource's.

Literal values have the type of the argument they set, as the provider's schema or the module's variable has it: `port = 80` for a number, `name = "80"` for a string, `enabled = true` for a bool.

Clusters of resources move into module calls: see [Modules](modules.md).

S3 buckets are imported split, as the AWS provider recommends: each part of a bucket's configuration it has (versioning, encryption, lifecycle, CORS, website, logging, public access block, ownership controls, ACL, transfer acceleration, requester pays, object lock, replication, policy) is its own resource, and the bucket's deprecated inline arguments are left out.

A bucket's ACL is imported (as `aws_s3_bucket_acl`, by `<bucket>,<canned ACL>`, such as `my-bucket,public-read`, when it is a canned ACL, and by the bucket name otherwise) only when it isn't the default, full control for the bucket owner alone, and not for a bucket with `BucketOwnerEnforced` ownership, whose ACLs are disabled, which costs no call of its own: the ownership controls the other parts need are read once, and `s3:GetBucketAcl` is asked for only where ACLs are enabled.

Security group rules are imported as `aws_vpc_security_group_ingress_rule` and `aws_vpc_security_group_egress_rule` resources of their own, by their `sgr-` IDs, as the AWS provider recommends; the groups leave out their inline `ingress` and `egress`.

Some configuration can't be read back from the cloud (see [What stays yours](#what-stays-yours)). A Lambda function deployed from a zip package gets `filename = "lambda/<function>.zip"` as a placeholder, which `lifecycle { ignore_changes = [filename, code_sha256] }` tells Terraform to ignore: Terraform manages the function's settings, and the code stays deployed as it is. A Lambda layer version gets `filename = "lambda/layers/<layer>.zip"`, ignored with its `source_code_hash`. A comment in the block says how to have Terraform deploy the code instead. An import whose resource Terraform finds gone, such as a KMS key scheduled for deletion, is left out with that reason.

Generated local modules declare the attributes of their object variables `optional()`, so their calls set only the attributes that have values.

With `--policy-style document` (AWS), the policies of the roots' resources, such as a role's trust policy and a bucket's policy, are written as `aws_iam_policy_document` data sources in `data.tf`, and the argument reads the data source's `json`, as a person writes them (see [Policy documents](aws.md#policy-documents)). By default they stay the `jsonencode({...})` calls Terraform writes. The step runs after the modules, for the policies of the resources the root keeps, and is checked by plan like the others: a resource whose plan changes with its data source keeps its `jsonencode` call.

With `--fold for_each` (all three clouds), three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names and retention, are written as one resource with a `for_each`, as a person writes them (see [Folding similar resources](#folding-similar-resources)). By default every resource stays its own block.

Last, the blocks are laid out as [HashiCorp's style guide](https://developer.hashicorp.com/terraform/language/style) has them. A resource's block starts with its meta-arguments (`count`, `for_each`, `provider`), then the arguments that identify it (`name`, and on Azure `resource_group_name` and `location`), the references to the resources it belongs to or uses (`vpc_id = aws_vpc.main.id`), its other arguments, and its `tags` or `labels`; then its nested blocks, `lifecycle` and `depends_on` last. One blank line separates the arguments from the nested blocks, in nested blocks too, and the nested blocks of a resource from each other. Blocks that hold nothing are written on one line, `allow {}`.

### Folding similar resources

`--fold for_each` writes resources that are alike as one, after the other steps, once the plan shows that it changes nothing:

```hcl
locals {
  sqs_queues = {
    billing = { name = "billing-events", message_retention_seconds = 345600 }
    emails  = { name = "emails", message_retention_seconds = 86400 }
    orders  = { name = "orders", message_retention_seconds = 345600 }
  }
}

resource "aws_sqs_queue" "sqs_queues" {
  for_each = local.sqs_queues

  name                      = each.value.name
  message_retention_seconds = each.value.message_retention_seconds
}
```

Resources fold when there are three or more of one type in one file, their arguments and nested blocks are the same, and what differs is literal values at the same places: a string, a number, a boolean, a list of literals, or a key of a `tags` object, alone or in `merge(local.tags, {...})`.

What they share, references included, stays literal in the resource; what differs goes to a local named after the type, in `locals.tf`, with the resource's old label as the key, so the keys are stable between runs; a value that is the key itself reads `each.key`. The resource is named after the type in the plural, `sqs_queues`.

The import blocks, and every reference to the resources, such as `aws_sqs_queue.orders.arn`, now point at the instance, `aws_sqs_queue.sqs_queues["orders"].arn`. A root generated again over state it already imported gets a `moved` block for each resource that is now at another address, as for any other, so state follows and a plan shows the moves alone.

What isn't proven alike stays as it is, and the report says why: a resource with `count`, `for_each`, `depends_on`, `lifecycle`, a provisioner or a connection; one that reads a sensitive variable or calls `sensitive()`, or has an argument that may hold a secret, such as `password` or `token`; resources that refer to each other, whose blocks differ in the arguments they set, their nested blocks or what a reference points at, or whose values differ in type, such as lists of other lengths; and a group whose plan shows any change when it is folded. Without `terraform` able to plan the root, nothing is folded.

The step is a package, `internal/engine/fold`, that takes the `.tf` files of a directory and returns the files it rewrote, the `moved` blocks (in `moves.tf`) and what it left; the import run calls it, and anything else that has a directory of files can.

#### Folding a directory

`arkwarden-import fold <directory>` folds the `.tf` files of a directory you already have, with no import: the same step, run on files. It rewrites them in place, with the `locals.tf` and, because state has to follow, the `moves.tf` of `moved` blocks the step makes (never import blocks), and prints a summary. `--dry-run` writes nothing. `--json` prints one JSON document, which `--dry-run` prints the same:

```json
{
  "groups": [{"address": "aws_sqs_queue.sqs_queues", "type": "aws_sqs_queue", "name": "sqs_queues", "file": "main.tf", "keys": ["billing", "emails", "orders"], "fields": ["message_retention_seconds"]}],
  "moves": [{"from": "aws_sqs_queue.billing", "to": "aws_sqs_queue.sqs_queues[\"billing\"]"}],
  "notes": [],
  "files": ["locals.tf", "main.tf", "moves.tf"]
}
```

`files` are the files the fold changes or adds, relative to the directory; its arrays are `[]` when empty, and nothing folding is not an error (exit 0, `"groups": []`). `--only` folds the groups at the addresses given, as a dry run prints them, such as `--only aws_sqs_queue.sqs_queues`: the groups are named over all the files and then filtered, so an address means the same with or without it, and one that is no group is an error. Errors, such as a directory that is missing or a file that doesn't parse, exit non-zero with the reason on stderr.

A directory that is a symbolic link is refused, nothing is written outside the directory, and `.tf` files that are links are neither read nor changed: a note says so, and a link where the fold would write `locals.tf` or `moves.tf` is an error. Each resource folded has a `moved` block, which is harmless where there is no state.

## Report

The `_reports/` directory of the output, which sorts first and holds no root, records the import:

| File | Contents |
|---|---|
| `report.json` | The whole report, as `--format json` prints it (`schema_version` 1, and the import's `exit_code`). Its JSON Schema, which a release also publishes, is [`schemas/report-v1.schema.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/schemas/report-v1.schema.json). The versions used: ArkWarden Import (`tool`), Terraform or OpenTofu (`engine`), the `provider` (constraint and locked version), and the curated modules with a newer release than the one called (`modules`) or not called at all (`unused_modules`). What the listers found, by type and directory, and what became of it: imported (each at its address in the root, such as `module.app.aws_iam_role.this` for a resource moved into a module call), left out (with Terraform's errors), not importable, or lost to a failed directory or service. Also the secret variables to set, and, after `--incremental`, what the roots have that is no longer in the cloud (`not_in_cloud`, see [Choosing what to import](usage.md#choosing-what-to-import)), and the roots that keep their directories although `environments:` would lay their resources out elsewhere (`kept_roots`, see [Layout](#layout)), how whole the listing of each scope was (`listings`: the kinds of filter that narrowed it, never their values, and the types it listed in full, which the [inventory export](export.md#whether-the-listing-was-complete) reads), and warnings about the run itself (`warnings`), such as environments that couldn't apply. The cloud names of what was imported that the vendor's rule would refuse or that are off your naming convention, with counts by cloud of the names judged (`names`, see [Names](#names)). What the scanners of the [verification gate](#verification-gate) found (`findings`): each with its root (and, for a root environments share, the `environment`), the scanner, rule, severity, place and message, and, where it is about a resource the root imports, the resource's `address`, `type` and import `id`, with the `scope` and `service` of its entry in the selection file (see [Findings by resource](#findings-by-resource)). Which of those scanners ran, with the release each says it is, whether or not it found anything (`scanners`). What your `--policy` rules in `package inventory` said about the selection file's entries before anything was read (`policy`: `fail_on`, whether the import `stopped`, the counts and each finding by resource, rule, level and message; see [Policy before import](usage.md#policy-before-import)). How many Terraform plans generating each directory ran, by step (`plans`, see [Plans per root](#plans-per-root)). With AWS `--cfn-stack`, the stacks (`cloudformation_stacks`): each resource by its logical ID, what became of it and where it was imported, whether it is retained, the stack's template, and whether the stack is safe to delete, with what keeps it from being so (see [Migrating a CloudFormation stack](aws.md#migrating-a-cloudformation-stack)) |
| `report.md` | The same, for people |
| `drift.json` | Written by `arkwarden-import drift`, not by an import: what changed in the cloud since each root was applied, with each change's decision (`accept` or `keep`), what decided it (`decision_source`) and outcome (`written`, `kept`, `rejected_by_plan`, `rejected_by_check`, `manual`, `secret`, `not_assessable` or `absorbed`), the roots it couldn't check and why (`schema_version` 1; printed on stdout with `--format json`). See [Drift](drift.md) |
| `drift.md` | The same, for people |
| `drift-rejected.diff` | Written by `arkwarden-import drift` when an accepted change's edit was refused (`rejected_by_plan` or `rejected_by_check`): each refused edit as a diff of the root's files, with the reason, to inspect why. Not there when none was refused. See [Drift](drift.md) |
| `verify.json` | Written by `arkwarden-import verify`, not by an import: each root's checks, as `verify --format json` prints them, the changes its plan has besides importing the resources (`changes`, each an address with its actions and, for an update, the arguments it changes), and why a root couldn't be checked. Its JSON Schema, which a release also publishes, is [`schemas/verify-v1.schema.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/schemas/verify-v1.schema.json). `arkwarden-import export --command verify` reads it. A verify run that can't write it, such as in a read-only output directory, warns and still exits with the code of its checks |

`report.md`'s "Managed and unmanaged" section counts, by type and by account and region, what Terraform manages (by the state `--managed-state` reads, by tags, or, with `--incremental`, in a root of the output already), what other tools such as CloudFormation manage, what the cloud manages itself or the default selection leaves out for another reason (`managed`, `other_tool` and `cloud` in `report.json`), and what none of them does (see [Audit](audit.md)).

With `--report-tags owner,team`, the report also counts what was discovered, imported and managed by the value of each tag key, including resources without the tag, so you can see which owners still have resources outside infrastructure as code.

Whatever `--report-tags` says, the report also names each resource's owner, as the first of the `--owner-keys` tags it has says (`owner`, `Owner`, `team` and `Team` by default): `owner` on each imported and left out resource of `report.json`, `owned_by` on each excluded one (its `owner` is what manages it), and `owners`, a count like the ones by tag, with `""` for the resources with none; `report.md` has a "By owner" section.

With an [`ownership` section](configuration.md#ownership-import-only-what-is-yours), `report.json` also has `team` and `team_hint` on imported, left out and excluded resources. An excluded one's `owner` is `team` or `unclear`, and the counts have `other_team` and `owner_unclear`. `ours` lists the section's `ours`.

A resource an [ignore list](usage.md#ignoring-resources) names is excluded with the reason `ignored in ArkWarden Cloud` and the `owner` `selection`, so it isn't counted against coverage.

The [`inventory`](export.md#who-owns-a-resource) and the OCSF inventory exports carry the owner too (`owned_by`, and OCSF's `owner`). Both are left out when no listed resource has an owner. Owners come only from the tags the listing returned, so they cost no request. It counts the resources whose tags discover could read (see Choosing what to import). Reports hold no timestamps or absolute paths, so importing an unchanged estate produces the same files.

With `--format json`, the whole report, as `report.json` has it, is also printed to stdout; logs always go to stderr.

### Plans per root

Each plan of a root imports, and so reads from the cloud, every resource the root imports, so plans are most of what generating a root costs.

`plans` on each directory of `report.json` counts them by the step that ran them, in the order the steps ran, with the plans that failed:

| Step | The plans it runs |
|---|---|
| `generate` | The plan that generates the configuration, and the one that imports again what a resource's other import ID falls back on. |
| `prepare` | Once sorting or other edits changed the configuration before anything reads it. |
| `repair` | After repairing the configuration or leaving out what still had errors. |
| `secrets` | |
| `tidy` | Each edit is kept only if a plan shows nothing else changed. |
| `finish` | |
| `refine` | With AWS `--cfn-stack`. |
| `gate` | |
| `merge` | For the root of an environment whose stack is merged into a root environments share: the merged root's gate plans as the environment, once per round of the merge, whether or not the stack merges. |

`shows` counts the plans read back with `terraform show`, which read nothing from the cloud. A step that ran no plan isn't listed. `report.md` lists the total of each directory with each step's, under Terraform plans. A root generated in an earlier run that `--resume` kept has the counts of that run.

### Findings by resource

`report.md`'s "Findings by resource" section lists what G5's scanners, and your policies (see [Your own policies](#your-own-policies)), found in each root, by the resource each finding is about, then by scanner, so you can see which imported resources break which rule before you apply. It flags them and changes nothing: trivy's, checkov's and your policies' findings describe the infrastructure as it is, and never fail the import.

A finding is about the resource the scanner names (checkov's and trivy's results name it, trivy naming a resource in a module call by the call and the line of the module's file, which ArkWarden Import turns into the resource's address in the call), or else the block of the root at the line it gives (tflint's), or, for a policy, the resource its result names (see the example below); a finding in an `import` block is about the resource it imports.

ArkWarden Import then looks the address up among the root's import blocks for the resource's type, import ID and selection entry. A finding about a module call of several resources stays about the call, and one about no resource, such as tflint's about a variable or the provider, about the root alone.

A root environments share (see [Merging environments](configuration.md#merging-environments)) has findings for each environment its gate plans it as, such as `` `aws_s3_bucket.logs` in `aws/eu-west-2` as prod ``, each about the resource of that environment's import IDs (`environment` in `report.json`); they replace those of the roots it merges, which are set aside. The section lists up to 200 findings, in a fixed order, and says how many more there are; `findings` in `report.json` has them all:

```sh
# the imported resources with findings, and how many each has
jq -r '[.findings[]? | select(.id) | "\(.root) \(.address) \(.id)"] | group_by(.) | .[] | "\(length) \(.[0])"' infrastructure/_reports/report.json
```

The selection file stays as you wrote it: to leave a resource out because of a finding, set its entry's `include: false` yourself.

`arkwarden-import verify` lists each root's findings the same way, all of them, after the roots' results, under `Findings by resource:`, and, with `--format json`, as `findings` of each root, with the fields `report.json` gives them but for `scope` and `service`, which only an import's listing knows. It finds the resources in the roots' import blocks, or a merged root's `imports.tfvars`, so a finding is about a resource only before you delete them.

### Names

`report.md`'s "Names" section, and `names` in `report.json`, list the imported resources whose cloud name, the name in the cloud and not the Terraform label, breaks a rule. It is an inventory and nothing more: ArkWarden Import never renames anything, the Terraform it generates is the same, and renaming a cloud resource usually replaces it. [ArkWarden Refactor](https://github.com/arkwarden-io/arkwarden-refactor) is what checks the names of new resources.

- `invalid`: resources whose name the vendor's published rule for their type would refuse today, with the reasons (a length, a character rule, or a prefix or suffix the vendor reserves). The rules are those of [`@arkwarden/nomenclature`](https://github.com/arkwarden-io/arkwarden-nomenclature): Microsoft's naming rules for Azure, Google's API reference for Google Cloud and AWS's API models for AWS. A name that predates the rule, such as a legacy S3 bucket, is listed too: the cloud accepted it then.
- `off_convention`: with a `naming:` block in the [selection file](usage.md#choosing-what-to-import), resources whose name is off that convention, and what it should look like. Without one it is `[]`, and so are the convention counts.
- `clouds`: for each cloud with imported resources, how many names were `judged` against the vendor's rule and how many were `not_judged`, and the same for the convention. A name is not judged where the vendor publishes no rule for the type that can be checked (an AWS resource named by its `Name` tag, such as an instance or a VPC, has none; some rules are stated in words only), where the plan didn't show the name, or where the resource is in `naming.exempt`. An unknown is never reported as valid or invalid.

The names come from the plan the verification gate already runs for each root, so judging them makes no cloud request, and a root whose gate didn't plan has none. Only resources of `azurerm_`, `google_` and `aws_` types are counted.

```sh
# the imported resources the vendor would refuse the name of
jq -r '.names.invalid[] | "\(.address) \(.name): \(.reasons | join("; "))"' infrastructure/_reports/report.json
```

## Verification gate

After generating a directory, ArkWarden Import runs its verification gate on it and records the results in the directory's README and in `report.json`:

| Check | Passes when |
|---|---|
| G1 format | `terraform fmt` has nothing to change |
| G2 validate | `terraform validate` passes |
| G3 plan | The plan imports every resource and changes nothing else. The secret variables of values the provider marks sensitive get placeholder values for this plan, so the arguments they set may change, and so may arguments the provider keeps only in state (for example a Secrets Manager secret's `recovery_window_in_days`, or a Google Cloud resource's `labels` and `terraform_labels`, which an import leaves empty). Those of the secrets ArkWarden Import found get their values `--incremental` plans only what it adds, and skips G3 for a root that configures a provider otherwise than that plan did (see [How it checks](usage.md#how-it-checks)). |
| G4 standards | The directory, and the local modules it calls, follow the output standard. Terraform and providers are pinned (`required_version` within one major release, providers with `~>`). Registry modules have an exact version, and git modules a `?ref=`. Variables and outputs are typed and described, and no sensitive variable has a default other than `null`. There is no `"${...}"` around a single expression, and no argument the provider leaves out (such as an S3 bucket's deprecated inline settings). There are no state files, but for the local state of a root applied without a backend (`terraform.tfstate` and its backups, which the output's `.gitignore` keeps out of version control, and which G6 and checkov pass over), and only `.tf` files, but for the `.tfvars` and `.hcl` files under `vars/` of a root that environments share, none of which sets a sensitive variable. Local modules have `main.tf`, `variables.tf`, `outputs.tf`, `versions.tf` and a README, and no `examples/` |
| G5 scanners | The scanners installed on `PATH` run on the directory, at the same time (no more scanner processes at once than the machine has CPUs, across the roots `--parallel` checks together), and are reported in a fixed order. With none installed (tflint, trivy, checkov), the check is skipped: it checks nothing, shows as skipped in the README, `report.md` and `arkwarden-import verify`, and has `"skipped": true` in `report.json`, but doesn't fail the import: a skipped check passes the gate, so a passed gate doesn't mean the scanners ran. tflint must find nothing at warning level or above, since its findings concern the generated code. trivy and checkov findings are listed but never fail the check: they describe the infrastructure's own settings, which the configuration must mirror to plan with no changes. The scanners run only once G6 passes, so they never see a secret value, in the directory they scan, without the cloud, Terraform and checkov platform credentials in their environment, and tflint with a configuration of ArkWarden Import's own (its bundled Terraform rules, recommended preset), not `~/.tflint.hcl`; checkov runs with `--skip-download` and trivy with `--skip-check-update`, so neither downloads anything: trivy runs the checks built into its binary (or the bundle already in its cache), and its findings depend on the trivy installed, not on when it ran. With `--policy`, conftest also checks the directory's `.tf` files against your own OPA policies, but for those in `package inventory`, which judge the selection file only, and its findings are listed the same way (see [Your own policies](#your-own-policies)) |
| G6 secrets | No written file, in the directory or the local modules it calls, contains a value the provider marks sensitive (unless another attribute holds the same value in the open and it plainly isn't a secret, such as a parameter that holds its region: a value with upper case, punctuation or the randomness of a key is looked for all the same, as a copy of a secret in an attribute the provider doesn't mark is a leak), a secret value ArkWarden Import found, any value [Secrets](#secrets) would take for a secret, a credential such as a private key, or an AWS access key ID with its secret access key (an ID alone, such as an IAM access key's, is an identifier). The README, written after the checks, is checked for those values too. Errors and check details never quote a secret value ArkWarden Import found, even where a provider quotes the value it rejects: it becomes `(sensitive value)`. The values the var files under `vars/` set are looked at as the configuration's are |
| G7 determinism | The configuration, with the local modules it calls, calls no function whose result changes between runs, such as `timestamp()` |
| G8 moves | The moved and removed blocks of the root, such as those of `moves.tf`, are ones Terraform accepts. Each moved block moves a resource to one the root declares, or into a module call it makes, or to one a removed block then forgets, and keeps its type. No moved or removed block starts from what the root still declares, but for an instance a moved block moves out of a resource, which only the plan can tell, and a removed block names a whole resource or module call, not an instance. Together the moved blocks move each resource once: no cycles, and no two onto one address |

A failed check counts like a resource that couldn't be imported (exit code 1, or 3 with `--allow-partial`).

### Same files every time

Importing the same estate again writes the same files, byte for byte, whatever order the cloud listed the resources in. Labels come from cloud names, resources, imports, variables and locals are sorted, and neither the roots nor the report hold a timestamp, so a pull request from a scheduled import shows only what changed in the cloud.

The tests check it: the engine's own, on one root generated from shuffled listings, the report's, from every order the roots finish in, and the end-to-end ones, which import the same emulator twice. A new provider or Terraform release can still change the files, as it changes what Terraform generates.

To check generated roots again, for example after editing them, run `arkwarden-import verify [output-directory]`. It runs the same checks on every root, each in a private copy beside it (a hidden directory, removed once checked; one that a run killed outright left is removed by the next `verify` of that root, which leaves the copy of a `verify` still running alone) without its backend block, its state or `.terraform`, initialised without a backend, so it needs no access to the state and leaves the root as it was, a merged root's `backend` in `providers.tf` included. An `import` over a root treats that file the same way. Set secret variables first, with `TF_VAR_` environment variables or a `secrets.auto.tfvars` file in the root: if git ignores that file, as the `.gitignore` an import writes does for every `.tfvars` file, and doesn't track it (`git check-ignore` and `git ls-files`, asked about your own root), the secrets check (G6) doesn't read it, and the scanners run on the private copy without it. A value in any other file, in a subdirectory's `secrets.auto.tfvars`, in a link, or in the file where the root isn't in a git repository, git isn't installed, git doesn't ignore it or it is committed, fails G6, and the message says what to do (add it to `.gitignore`, or remove it from git and rotate the values).

`verify` takes the values of the root's `sensitive` variables (their defaults, `TF_VAR_<name>`, `terraform.tfvars` and `*.auto.tfvars` files, and an environment's var files) out of every error, report and log, as `(sensitive value)`, since a provider that rejects a value can quote it. A value of fewer than 6 characters, or a common word such as `default`, isn't searched for in that text, because replacing it would damage unrelated output. A value quoted on one line although it has several, such as a key, is found too. Every `.tf`, `.tofu`, `.tf.json` and override file is read for `sensitive`; where one can't be read, every variable's value is taken for sensitive.

Without the state, its plan relies on the import blocks, so run it before you delete `imports.tf`: on a root without them, the plan would create every resource. `--parallel` checks that many roots at once (default 1), each with its own Terraform, and the results come in the roots' order. `--root` checks only the roots whose path, or a directory it is in, matches a pattern, such as `aws/*/eu-west-2`.

A root that can't be checked, as when its `terraform init` fails, is listed with why (`error` with `--format json`), and the others are still checked; verify then exits with 2, where a failed check exits with 1. With no `--root`, an output directory with no roots has nothing to check: verify says so and exits 0, and writes no `verify.json`. An output directory that doesn't exist fails. A plan that changes more than the imports lists each resource it would change, with what it does to it, under `changes` with `--format json`, for the edit that caused it to be undone.

`--untrusted-roots` runs verify as the [MCP server](mcp.md) does, on roots that may come from someone else: Terraform installs providers from their registries alone, only those ArkWarden Import generates roots with, and a plan reads no `TF_VAR_` environment variable, only the roots' own var files.

After `terraform apply`, `arkwarden-import drift [output-directory]` shows what has changed in the cloud since, with read access to the state (see [Drift](drift.md)). `arkwarden-import report [output-directory]` prints an import's report again (`--format json` for JSON).

### Your own policies

To judge the selection file's entries instead, before anything is imported, see [Policy before import](usage.md#policy-before-import). To run the rules below before anything is written to the output, see [Preview the generated configuration](usage.md#preview-the-generated-configuration).

`--policy <dir>` checks each root against your organisation's own rules, written as [OPA](https://www.openpolicyagent.org/) policies in Rego, with [conftest](https://www.conftest.dev/), as part of G5. `import` and `verify` take it, and the configuration file as `policy` (see [Configuration](configuration.md)); repeat it, or separate directories with commas, for several. conftest must be on `PATH`: with `--policy` and no conftest, the command fails before it starts, rather than skip a check you asked for.

It runs in the root's directory on the root's own `.tf` files (not the modules under `.terraform`), read with conftest's HCL2 parser, with the policies of every namespace in the directories but `inventory`, which are read as they are: nothing is downloaded, and conftest gets the scanners' environment without credentials. Rules in `package inventory` are for the entries of the selection file, which `discover --policy` judges (see [Policy before import](usage.md#policy-before-import)), and never run on the generated `.tf` files, so the same directories can hold both; with no other package in them, conftest doesn't run in G5.

The policies can't reach the network or read files either, so none can send the generated configuration anywhere, or put a file conftest wasn't given, such as `~/.aws/credentials`, into a finding's message and so into `report.md`: ArkWarden Import gives conftest OPA capabilities (`--capabilities`) with no host to reach and without the built-in functions that do either. Those are `http.send`, `net.lookup_ip_addr`, `json.match_schema` and `json.verify_schema` (which load a schema's `$ref` over HTTP or from a file), `opa.runtime` (which returns the environment variables), and conftest's own `parse_config`, `parse_config_file` and `parse_combined_config_files` (which read files, `parse_config` through jsonnet's `importstr`).

The policies have the other built-in functions of OPA 1.21.1, the release conftest 0.71.1 is built with; `json.unmarshal` and `yaml.unmarshal` parse what `parse_config` would. A policy that calls one of those left out, or one newer than OPA 1.21.1, doesn't compile: G5 fails, saying conftest couldn't run, with OPA's error. Each `deny` the configuration breaks is a finding at severity `failure`, each `warn` one at `warning`, named after the policy's package and the file, with the policy's message.

Like trivy's and checkov's, they are listed and never fail the check: the roots describe the infrastructure as it is, and a policy says what it should be, so a finding is something to change in the cloud, or in the code once it is applied.

A policy that wants every S3 bucket to have versioning, and an owner tag, in `policies/s3.rego`:

```rego
package s3

import rego.v1

# Every bucket has an aws_s3_bucket_versioning that refers to it.
deny contains {"msg": msg, "resource": address} if {
    some name, _ in input.resource.aws_s3_bucket
    not versioned(name)
    address := sprintf("aws_s3_bucket.%s", [name])
    msg := sprintf("%s has no aws_s3_bucket_versioning", [address])
}

versioned(name) if {
    some _, blocks in input.resource.aws_s3_bucket_versioning
    contains(blocks[_].bucket, sprintf("aws_s3_bucket.%s.", [name]))
}

# Every bucket says who owns it.
warn contains msg if {
    some name, blocks in input.resource.aws_s3_bucket
    not blocks[0].tags.owner
    msg := sprintf("aws_s3_bucket.%s has no owner tag", [name])
}
```

`arkwarden-import verify --policy=policies` then lists, for a root with an unversioned bucket `logs` without the tag, `conftest: s3 (failure) main.tf: aws_s3_bucket.logs has no aws_s3_bucket_versioning` and `conftest: s3 (warning) main.tf: aws_s3_bucket.logs has no owner tag` under G5. The HCL2 parser gives each block as a list (`blocks[0]` above), and a reference as its expression in a string, such as `"${aws_s3_bucket.logs.id}"`; `conftest parse --parser hcl2 main.tf` shows what a policy reads.

conftest gives the file of a finding, not the resource, so a rule says which resource it is about, for [Findings by resource](#findings-by-resource), as `deny` does above: it returns an object with the message as `msg` and the resource's address in the root as `resource`, such as `aws_s3_bucket.logs` or `module.logs.aws_s3_bucket.this`. A rule that returns its message alone, as `warn` does, has its finding about the resource whose address the message starts with, followed by a space or a colon, if any.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Everything found was imported (types Terraform can't import aside) |
| 1 | Something couldn't be imported, and `--allow-partial` isn't set |
| 2 | The import couldn't run, for example without credentials or a Terraform binary, or because `terraform init` failed in every root, as without a way to the registry; `--allow-partial` doesn't change it |
| 3 | Something couldn't be imported, `--allow-partial` is set, and the output has the rest |
| 4 | `arkwarden-import drift --detailed-exitcode` only: drift left, a change the next apply would revert or that can't be assessed (see [Drift](drift.md#exit-codes)) |
| 5 | `arkwarden-import drift --detailed-exitcode` only: a change it was told to accept failed verification, so its edit wasn't written (see [Drift](drift.md#exit-codes)) |
| 6 | `import` with `--policy-fail-on` or `--policy-fail-on-unjudged` only: a selected resource has a policy finding at or above the level the first names, or, with the second, tags that weren't read, so nothing was generated (see [Policy before import](usage.md#policy-before-import)) |
| 130 | The import was interrupted (Ctrl-C, SIGINT), or its standard input closed with `--stop-on-stdin-close` (see [Stopping a run](reference/stability.md#stopping-a-run)) |
| 143 | The import was terminated (SIGTERM) |

`arkwarden-import drift` exits 2 when a root couldn't be checked, and still writes `drift.json` and `drift.md` for the others. With `--detailed-exitcode`, it exits 5 when a change it was told to accept failed verification, so its edit wasn't written.

An import that `--policy-fail-on` stops (exit code 6) writes its report too, with the findings in `policy` (`stopped`: true) and in the "Policy before import" section of `report.md`, and nothing else into the output. A stop on the file's entries comes before anything is read from the cloud; one on what was listed (`after_listing`: true), such as a resource an `include` rule adds, comes before any root is generated.

An import that can't run still writes its report, with the error and exit code 2, so that an earlier run's report isn't taken for its own. So does an interrupted or terminated one, with exit code 130 or 143, as a shell reports a process the signal ended; a second Ctrl-C stops the process at once, without a report. A program that can't send Ctrl-C, such as a client library on Windows, closes the standard input of a process started with `--stop-on-stdin-close` to stop it the same way (see [Stopping a run](reference/stability.md#stopping-a-run)). `arkwarden-import verify` and `arkwarden-import drift` exit with the same codes when interrupted.

## Repairs

When the configuration Terraform generates doesn't validate, ArkWarden Import fixes what Terraform rejects where that doesn't change its meaning, then plans again. It removes arguments that are unset in effect (zero values), arguments that duplicate another one (`subnets` next to `subnet_mapping` blocks), and nested blocks whose arguments are all null. Inside objects, it writes `null` for unset strings that Terraform generated as `""`.
