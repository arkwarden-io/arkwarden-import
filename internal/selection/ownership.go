// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// What ownership.unclear says to do with a resource whose owner is unclear.
const (
	UnclearAsk     = "ask"
	UnclearInclude = "include"
	UnclearExclude = "exclude"
)

// Ownership is the configuration file's ownership section: the teams of the
// cloud accounts, and which of them this repository holds the resources of.
type Ownership struct {
	// Ours are the teams whose resources this repository holds.
	Ours []string `yaml:"ours"`
	// Unclear is UnclearAsk (the default), UnclearInclude or UnclearExclude.
	Unclear string `yaml:"unclear,omitempty"`
	Teams   []Team `yaml:"teams"`
}

// Team is one team and the resources it owns.
type Team struct {
	Name string `yaml:"name"`
	// Contact says who to ask, for people.
	Contact string `yaml:"contact,omitempty"`
	// Match are the patterns of the team's resources, as a selection rule's.
	Match []Match `yaml:"match,omitempty"`
}

// Check fails on a section that can't be applied.
func (o *Ownership) Check() error {
	if o == nil {
		return nil
	}
	switch o.Unclear {
	case "", UnclearAsk, UnclearInclude, UnclearExclude:
	default:
		return fmt.Errorf("unclear: %q isn't one of ask, include and exclude", o.Unclear)
	}
	seen := map[string]bool{}
	for i, t := range o.Teams {
		if !ValidTeamName(t.Name) {
			return fmt.Errorf("teams[%d]: the name %q: give 1 to %d printable characters, with no space at either end", i, t.Name, MaxTeamName)
		}
		name := strings.ToLower(t.Name)
		if seen[name] {
			return fmt.Errorf("teams: %q is there twice (case doesn't count)", t.Name)
		}
		seen[name] = true
		for j, m := range t.Match {
			if len(m.Type) == 0 && len(m.ID) == 0 && len(m.Name) == 0 && len(m.Owner) == 0 && len(m.Tags) == 0 {
				return fmt.Errorf("teams[%d].match[%d]: an empty match matches everything", i, j)
			}
		}
	}
	if len(o.Ours) == 0 {
		return errors.New("ours: name at least one of the teams")
	}
	for _, name := range o.Ours {
		if !slices.ContainsFunc(o.Teams, func(t Team) bool { return t.Name == name }) {
			return fmt.Errorf("ours: %q isn't a team of ownership.teams", name)
		}
	}
	return nil
}

// MaxTeamName is the most characters a team's name has.
const MaxTeamName = 64

// ValidTeamName reports whether name can be a team's: it goes into reasons,
// reports and the labels of the OCSF inventory, so it is one short line.
func ValidTeamName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && utf8.ValidString(name) && utf8.RuneCountInString(name) <= MaxTeamName &&
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// Contact returns the contact of the team called name, "" for none.
func (o *Ownership) Contact(name string) string {
	if o != nil {
		for _, t := range o.Teams {
			if t.Name == name {
				return t.Contact
			}
		}
	}
	return ""
}

// OwnedItem is a listed resource as ownership sees it: its node (see
// NodeOf), and what the listing holds of it.
type OwnedItem struct {
	Node
	// Scope is where it was listed (aws/123456789012/eu-west-2). A
	// reference is followed only within its provider and account.
	Scope      string
	Name       string
	Tags       map[string]string
	TagsUnread bool
	// Attributes are what its lister recorded.
	Attributes map[string]string
}

// Claim is what ownership says of one resource.
type Claim struct {
	// Team owns it; "" where that is unclear.
	Team string
	// Hint is the team that what refers to an unclear resource points at.
	// It decides nothing.
	Hint string
	// Reason is why it is left out, or why its owner is unclear; "" for a
	// resource of one of Ours.
	Reason  string
	Include bool
	// Orphan is a part of a resource the listing doesn't have, whose claim
	// is then not the whole truth.
	Orphan bool
}

// parentUnlisted is why the owner of a part is unclear when what it is a
// part of wasn't listed, so that it isn't included on its own say.
const parentUnlisted = "the resource it is part of wasn't listed"

// Owner returns what manages or owns the resource of the entry, as its
// reason says (see report.OwnerOf), but for what a person decided of an
// entry ownership left out or could not place: one they include is nobody
// else's any more, and one of unclear owner they exclude is left out by
// the selection.
func (r Resource) Owner() string {
	owner := report.OwnerOf(r.Reason)
	switch {
	case owner == report.OwnerTeam && r.Include:
		return ""
	case owner == report.OwnerUnclear && r.Include != strings.HasSuffix(r.Reason, report.UnclearIncluded):
		if r.Include {
			return ""
		}
		return report.OwnerSelection
	}
	return owner
}

// claimOf is the claim of a resource team owns.
func (o *Ownership) claimOf(team string) Claim {
	if slices.Contains(o.Ours, team) {
		return Claim{Team: team, Include: true}
	}
	return Claim{Team: team, Reason: report.TeamPrefix + team}
}

func (o *Ownership) unclear(why string) Claim {
	c := Claim{Reason: report.UnclearPrefix + why}
	if o.Unclear == UnclearInclude {
		c.Include, c.Reason = true, c.Reason+report.UnclearIncluded
	}
	return c
}

const tagsNotRead = "its tags couldn't be read"

// matched returns the teams whose rules match it, and those whose rules on
// tags can't be told to, as its tags aren't read.
func (o *Ownership) matched(it OwnedItem, ownerKeys []string) (yes, maybe []string) {
	for _, t := range o.Teams {
		isYes, isMaybe := false, false
		for _, m := range t.Match {
			if !slices.ContainsFunc(it.IDs, func(id string) bool { return m.matchesNames(it.Type, id, it.Name) }) {
				continue
			}
			switch {
			case it.TagsUnread && (len(m.Tags) > 0 || len(m.Owner) > 0):
				isMaybe = true
			case m.matchesTags(it.Tags) && m.matchesOwner(it.Tags, ownerKeys):
				isYes = true
			}
		}
		switch {
		case isYes:
			yes = append(yes, t.Name)
		case isMaybe:
			maybe = append(maybe, t.Name)
		}
	}
	return yes, maybe
}

// own is the claim of it on its own: by the teams' rules, which win, else
// by its owner tag.
func (o *Ownership) own(it OwnedItem, yes, maybe []string, ownerKeys []string) Claim {
	switch {
	case len(yes) > 1:
		return o.unclear("claimed by " + strings.Join(yes, " and "))
	case len(maybe) > 0:
		return o.unclear(tagsNotRead)
	case len(yes) == 1:
		return o.claimOf(yes[0])
	case it.TagsUnread:
		return o.unclear(tagsNotRead)
	}
	if owner := report.TagOwner(it.Tags, ownerKeys); owner != "" {
		for _, t := range o.Teams {
			if strings.EqualFold(t.Name, owner) {
				return o.claimOf(t.Name)
			}
		}
	}
	return o.unclear("no team claims it")
}

// Claims returns what ownership says of each of items, which are all the
// listing holds: a resource is its team's by rule or owner tag, a part of
// another resource (see parentsOf) is that resource's team's unless a
// team's rule names it, and an unclear one gets a hint where everything
// that refers to it is one team's. Nothing here asks the cloud.
func (o *Ownership) Claims(items []OwnedItem, ownerKeys, foldCase []string) []Claim {
	claims := make([]Claim, len(items))
	named := make([]bool, len(items))
	for i, it := range items {
		yes, maybe := o.matched(it, ownerKeys)
		named[i] = len(yes)+len(maybe) > 0
		claims[i] = o.own(it, yes, maybe, ownerKeys)
	}
	parents := parentsOf(items, foldCase)
	done := make([]bool, len(items))
	var follow func(i int)
	follow = func(i int) {
		if done[i] {
			return
		}
		done[i] = true
		if p := parents[i]; p >= 0 && !named[i] {
			follow(p)
			claims[i] = claims[p]
		}
	}
	for i := range items {
		follow(i)
	}
	for i := range claims {
		if parents[i] >= 0 || named[i] || !isPart(items[i]) {
			continue
		}
		if claims[i].Include {
			claims[i] = Claim{Reason: report.UnclearPrefix + parentUnlisted}
		}
		claims[i].Orphan = true
	}
	o.hint(items, claims, parents, named, foldCase)
	return claims
}

// hint sets the Hint of the unclear claims from what refers to their
// resources.
func (o *Ownership) hint(items []OwnedItem, claims []Claim, parents []int, named []bool, foldCase []string) {
	nodes := make([]Node, len(items))
	for i, it := range items {
		nodes[i] = Node{IDs: it.IDs, Type: it.Type, Refs: slices.Clone(it.Refs)}
		// A function's role, as its lister records it: by the role's ARN,
		// whose last part is the name that is the role's ID.
		if role := it.Attributes["role"]; strings.HasPrefix(role, "arn:") {
			nodes[i].Refs = append(nodes[i].Refs, Ref{"role_name", role[strings.LastIndex(role, "/")+1:]})
		}
	}
	index := newRefIndex(nodes, foldCase)
	teams := make([][]string, len(items))
	for i, n := range nodes {
		if claims[i].Team == "" {
			continue
		}
		for _, j := range index.referred(n, i) {
			if accountOf(items[j].Scope) == accountOf(items[i].Scope) && !slices.Contains(teams[j], claims[i].Team) {
				teams[j] = append(teams[j], claims[i].Team)
			}
		}
	}
	for i := range claims {
		if claims[i].Team == "" && len(teams[i]) == 1 {
			claims[i].Hint = teams[i][0]
		}
	}
	// A part has its resource's hint.
	for i := range claims {
		p := i
		for seen := 0; parents[p] >= 0 && !named[p] && seen < len(items); seen++ {
			p = parents[p]
		}
		if p != i {
			claims[i].Hint = claims[p].Hint
		}
	}
}

// accountOf is the provider and account of a scope.
func accountOf(scope string) string {
	if parts := strings.SplitN(scope, "/", 3); len(parts) == 3 {
		return parts[0] + "/" + parts[1]
	}
	return scope
}

// link says how a part names the resource it belongs to: by the attribute
// its lister recorded, or else by the start of its own ID up to sep, its
// whole ID without one, after trimming prefix, which it must have.
type link struct {
	parent, attr, sep, prefix string
	// last takes the ID up to the last sep rather than the first.
	last bool
}

// parts are the types that are a part of another resource whose names don't
// say so, or whose listers record the parent under another name.
var parts = map[string]link{
	"aws_iam_role_policy":                     {parent: "aws_iam_role", sep: ":"},
	"aws_iam_role_policy_attachment":          {parent: "aws_iam_role", attr: "role"},
	"aws_iam_user_policy":                     {parent: "aws_iam_user", sep: ":"},
	"aws_iam_user_policy_attachment":          {parent: "aws_iam_user", attr: "user"},
	"aws_iam_group_policy":                    {parent: "aws_iam_group", sep: ":"},
	"aws_iam_group_policy_attachment":         {parent: "aws_iam_group", attr: "group"},
	"aws_s3_bucket_policy":                    {parent: "aws_s3_bucket"},
	"aws_ecr_repository_policy":               {parent: "aws_ecr_repository"},
	"aws_ecr_lifecycle_policy":                {parent: "aws_ecr_repository"},
	"aws_efs_file_system_policy":              {parent: "aws_efs_file_system"},
	"aws_lambda_permission":                   {parent: "aws_lambda_function", attr: "function_name"},
	"aws_lambda_event_source_mapping":         {parent: "aws_lambda_function", attr: "function_name"},
	"aws_lambda_function_event_invoke_config": {parent: "aws_lambda_function", sep: ":"},
	"aws_cloudwatch_log_group":                {parent: "aws_lambda_function", prefix: "/aws/lambda/"},
	"aws_sns_topic_subscription":              {parent: "aws_sns_topic", sep: ":", last: true},
	"aws_eks_node_group":                      {parent: "aws_eks_cluster", sep: ":"},
	"aws_eks_addon":                           {parent: "aws_eks_cluster", sep: ":"},
	"aws_eks_fargate_profile":                 {parent: "aws_eks_cluster", sep: ":"},
	"aws_eks_access_entry":                    {parent: "aws_eks_cluster", sep: ":"},
	"aws_route53_record":                      {parent: "aws_route53_zone", attr: "zone_id"},
	"aws_security_group_rule":                 {parent: "aws_security_group", attr: "security_group_id"},
	"aws_vpc_security_group_ingress_rule":     {parent: "aws_security_group", attr: "security_group_id"},
	"aws_vpc_security_group_egress_rule":      {parent: "aws_security_group", attr: "security_group_id"},
	// Listed by a service of their own, so --services can leave their
	// parent out; their IDs are inside it.
	"azurerm_subnet":        {parent: "azurerm_virtual_network", sep: "/subnets/"},
	"google_dns_record_set": {parent: "google_dns_managed_zone", sep: "/rrsets/"},
	"google_sql_database":   {parent: "google_sql_database_instance", sep: "/databases/"},
}

// namedAfter are the other types that are a part of the resource whose type
// their own starts with: they are imported by its ID, or by an ID that
// starts with it up to a ':', ',' or '|', or refer to it. With parts, this is
// the whole list: a type whose name starts with another's is a resource of
// its own unless it is here, as an instance template is beside an instance of
// the same name. TestEveryChildTypeIsDecided holds the listed types to it.
var namedAfter = map[string]string{
	"aws_api_gateway_integration_response":                             "aws_api_gateway_integration",
	"aws_api_gateway_method_response":                                  "aws_api_gateway_method",
	"aws_apigatewayv2_route_response":                                  "aws_apigatewayv2_route",
	"aws_cloudformation_stack_set_instance":                            "aws_cloudformation_stack_set",
	"aws_codepipeline_webhook":                                         "aws_codepipeline",
	"aws_cognito_user_pool_client":                                     "aws_cognito_user_pool",
	"aws_cognito_user_pool_domain":                                     "aws_cognito_user_pool",
	"aws_docdb_cluster_instance":                                       "aws_docdb_cluster",
	"aws_ecs_cluster_capacity_providers":                               "aws_ecs_cluster",
	"aws_iam_user_group_membership":                                    "aws_iam_user",
	"aws_identitystore_group_membership":                               "aws_identitystore_group",
	"aws_lb_listener":                                                  "aws_lb",
	"aws_lb_listener_certificate":                                      "aws_lb_listener",
	"aws_lb_listener_rule":                                             "aws_lb_listener",
	"aws_lb_target_group_attachment":                                   "aws_lb_target_group",
	"aws_organizations_policy_attachment":                              "aws_organizations_policy",
	"aws_rds_cluster_instance":                                         "aws_rds_cluster",
	"aws_redshift_snapshot_schedule_association":                       "aws_redshift_snapshot_schedule",
	"aws_route_table_association":                                      "aws_route_table",
	"aws_s3_bucket_accelerate_configuration":                           "aws_s3_bucket",
	"aws_s3_bucket_acl":                                                "aws_s3_bucket",
	"aws_s3_bucket_cors_configuration":                                 "aws_s3_bucket",
	"aws_s3_bucket_intelligent_tiering_configuration":                  "aws_s3_bucket",
	"aws_s3_bucket_inventory":                                          "aws_s3_bucket",
	"aws_s3_bucket_lifecycle_configuration":                            "aws_s3_bucket",
	"aws_s3_bucket_logging":                                            "aws_s3_bucket",
	"aws_s3_bucket_metric":                                             "aws_s3_bucket",
	"aws_s3_bucket_notification":                                       "aws_s3_bucket",
	"aws_s3_bucket_object_lock_configuration":                          "aws_s3_bucket",
	"aws_s3_bucket_ownership_controls":                                 "aws_s3_bucket",
	"aws_s3_bucket_public_access_block":                                "aws_s3_bucket",
	"aws_s3_bucket_replication_configuration":                          "aws_s3_bucket",
	"aws_s3_bucket_request_payment_configuration":                      "aws_s3_bucket",
	"aws_s3_bucket_server_side_encryption_configuration":               "aws_s3_bucket",
	"aws_s3_bucket_versioning":                                         "aws_s3_bucket",
	"aws_s3_bucket_website_configuration":                              "aws_s3_bucket",
	"aws_secretsmanager_secret_policy":                                 "aws_secretsmanager_secret",
	"aws_secretsmanager_secret_rotation":                               "aws_secretsmanager_secret",
	"aws_sns_topic_policy":                                             "aws_sns_topic",
	"aws_sqs_queue_policy":                                             "aws_sqs_queue",
	"aws_wafregional_web_acl_association":                              "aws_wafregional_web_acl",
	"aws_wafv2_web_acl_association":                                    "aws_wafv2_web_acl",
	"aws_wafv2_web_acl_logging_configuration":                          "aws_wafv2_web_acl",
	"azurerm_key_vault_access_policy":                                  "azurerm_key_vault",
	"azurerm_log_analytics_workspace_table_custom_log":                 "azurerm_log_analytics_workspace",
	"azurerm_log_analytics_workspace_table_microsoft":                  "azurerm_log_analytics_workspace",
	"azurerm_network_interface_application_security_group_association": "azurerm_network_interface",
	"azurerm_network_interface_backend_address_pool_association":       "azurerm_network_interface",
	"azurerm_network_interface_security_group_association":             "azurerm_network_interface",
	"azurerm_postgresql_flexible_server_configuration":                 "azurerm_postgresql_flexible_server",
	"azurerm_storage_account_network_rules":                            "azurerm_storage_account",
	"azurerm_storage_account_queue_properties":                         "azurerm_storage_account",
	"azurerm_storage_account_table_properties":                         "azurerm_storage_account",
	"azurerm_subnet_nat_gateway_association":                           "azurerm_subnet",
	"azurerm_subnet_network_security_group_association":                "azurerm_subnet",
	"azurerm_subnet_route_table_association":                           "azurerm_subnet",
	"azurerm_virtual_network_dns_servers":                              "azurerm_virtual_network",
}

// PartOf returns the type of the resource a resource of type typ is a part
// of, as parts and namedAfter say, and whether they say.
func PartOf(typ string) (string, bool) {
	if l, ok := parts[typ]; ok {
		return l.parent, true
	}
	parent, ok := namedAfter[typ]
	return parent, ok
}

// containers hold resources of many teams: nothing is a part of one.
var containers = map[string]bool{
	"aws_vpc": true, "aws_default_vpc": true, "azurerm_resource_group": true,
	"azurerm_management_group": true, "azurerm_subscription": true,
	"google_project": true, "google_folder": true, "google_organization": true,
}

// family finds, among the listed items, the resource each is a part of.
type family struct {
	items    []OwnedItem
	foldCase []string
	index    *refIndex
	// byName finds a resource by its type and one of its IDs, or a
	// function's name, in one account.
	byName map[string][]int
}

func newFamily(items []OwnedItem, foldCase []string) *family {
	f := &family{items: items, foldCase: foldCase, byName: map[string][]int{}}
	nodes := make([]Node, len(items))
	for i, it := range items {
		nodes[i] = it.Node
		for _, name := range append(slices.Clone(it.IDs), it.Attributes["function_name"]) {
			if name != "" {
				k := f.key(it.Scope, it.Type, name)
				f.byName[k] = append(f.byName[k], i)
			}
		}
	}
	f.index = newRefIndex(nodes, foldCase)
	return f
}

func (f *family) key(scope, typ, name string) string {
	return accountOf(scope) + "\n" + typ + "\n" + foldKey(name, f.foldCase)
}

// near reports whether j is where i's parent can be: in its account, and
// in its region or global.
func (f *family) near(i, j int) bool {
	a, b := f.items[i].Scope, f.items[j].Scope
	return j != i && accountOf(a) == accountOf(b) &&
		(a == b || strings.HasSuffix(a, "/global") || strings.HasSuffix(b, "/global"))
}

// named returns the resource of type typ called name that may be i's
// parent, -1 for none.
func (f *family) named(i int, typ, name string) int {
	for _, j := range f.byName[f.key(f.items[i].Scope, typ, name)] {
		if f.near(i, j) {
			return j
		}
	}
	return -1
}

// linked returns i's parent by parts, -1 for none.
func (f *family) linked(i int) int {
	it := f.items[i]
	l, ok := parts[it.Type]
	switch {
	case !ok:
		return -1
	case l.attr != "":
		return f.named(i, l.parent, it.Attributes[l.attr])
	}
	for _, id := range it.IDs {
		name, has := strings.CutPrefix(id, l.prefix)
		if !has {
			continue
		}
		if at := strings.Index(name, l.sep); l.sep != "" && at >= 0 {
			if l.last {
				at = strings.LastIndex(name, l.sep)
			}
			name = name[:at]
		}
		if j := f.named(i, l.parent, name); j >= 0 {
			return j
		}
	}
	return -1
}

// sameID returns the resource that i is named after (see PartOf) and whose
// ID is i's, or starts it up to a ':', ',' or '|', as a bucket's settings
// are imported by the bucket's name, -1 for none. Such an ID is no
// reference to follow (see Node.Inside).
func (f *family) sameID(i int) int {
	it := f.items[i]
	typ, ok := PartOf(it.Type)
	if !ok {
		return -1
	}
	for _, id := range it.IDs {
		if j := f.named(i, typ, id); j >= 0 {
			return j
		}
		if sep := strings.IndexAny(id, ":,|"); sep > 0 {
			if j := f.named(i, typ, id[:sep]); j >= 0 {
				return j
			}
		}
	}
	return -1
}

// prefixed returns the resource i is named after (see PartOf) and refers
// to, such as a bucket's configuration's bucket, -1 for none.
func (f *family) prefixed(i int) int {
	it := f.items[i]
	parent, isPart := PartOf(it.Type)
	for _, j := range f.index.referred(it.Node, i) {
		if isPart && f.near(i, j) && f.items[j].Type == parent {
			return j
		}
	}
	// Google Cloud's IAM grants are imported by the resource they are on,
	// then the role and the member.
	kind, _, ok := strings.Cut(it.Type, "_iam_")
	if !ok || !strings.HasPrefix(it.Type, "google_") || len(it.IDs) == 0 {
		return -1
	}
	on, _, _ := strings.Cut(it.IDs[0], " ")
	if j := f.named(i, kind, on); j >= 0 {
		return j
	}
	return f.named(i, kind, strings.TrimPrefix(on, "b/"))
}

// around returns the Azure or Google Cloud resource i's ID is inside, the
// nearest, -1 for none.
func (f *family) around(i int) int {
	for _, id := range f.items[i].IDs {
		if !strings.HasPrefix(strings.ToLower(id), "/subscriptions/") && !strings.HasPrefix(id, "projects/") {
			continue
		}
		// keysOf is the longest path first.
		for _, k := range keysOf(id, f.foldCase, true) {
			for _, j := range f.index.byID[k] {
				if f.near(i, j) && !containers[f.items[j].Type] {
					return j
				}
			}
		}
	}
	return -1
}

// isPart reports whether it is of a type that is always a part of another
// resource, whether or not that one was listed.
func isPart(it OwnedItem) bool {
	if strings.HasPrefix(it.Type, "google_") && strings.Contains(it.Type, "_iam_") {
		return true
	}
	if _, ok := namedAfter[it.Type]; ok {
		return true
	}
	l, ok := parts[it.Type]
	return ok && (l.prefix == "" || slices.ContainsFunc(it.IDs, func(id string) bool { return strings.HasPrefix(id, l.prefix) }))
}

// parentsOf returns the index of the resource each item is a part of, -1
// for one that is none: by parts; else the listed resource it is named after
// (see PartOf) by its ID or a reference; else the Azure or Google Cloud
// resource its ID is inside.
func parentsOf(items []OwnedItem, foldCase []string) []int {
	f := newFamily(items, foldCase)
	parents := make([]int, len(items))
	for i := range items {
		parents[i] = f.linked(i)
		if parents[i] < 0 {
			parents[i] = f.sameID(i)
		}
		if parents[i] < 0 {
			parents[i] = f.prefixed(i)
		}
		if parents[i] < 0 {
			parents[i] = f.around(i)
		}
	}
	return parents
}
