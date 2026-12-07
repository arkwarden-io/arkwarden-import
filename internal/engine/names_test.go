// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"reflect"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// labelled is relabelled for a root generated for the first time.
func labelled(imports []rootfile.Import, taken Names, tidy bool) []rootfile.Import {
	return relabelled(imports, taken, tidy, nil, "")
}

func TestLabelledIsUniqueAndStable(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "aws_vpc", Name: "main", ID: "vpc-2"},
		{Type: "aws_vpc", Name: "main_2", ID: "vpc-9"},
		{Type: "aws_vpc", Name: "Main", ID: "vpc-1"},
		{Type: "aws_subnet", Name: "main", ID: "subnet-1"},
	}
	want := []rootfile.Import{
		{Type: "aws_subnet", Name: "main", ID: "subnet-1"},
		{Type: "aws_vpc", Name: "main", ID: "vpc-1"},
		{Type: "aws_vpc", Name: "main_3", ID: "vpc-2"}, // main_2 is another resource's own label
		{Type: "aws_vpc", Name: "main_2", ID: "vpc-9"},
	}

	got := labelled(imports, nil, false)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Discovery order must not change the labels.
	reversed := []rootfile.Import{imports[3], imports[2], imports[1], imports[0]}
	if again := labelled(reversed, nil, false); !reflect.DeepEqual(again, want) {
		t.Errorf("reordered input: got %+v, want %+v", again, want)
	}
}

func TestWithoutTypeWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ resourceType, label, want string }{
		{"aws_sqs_queue", "orders_queue", "orders"},
		{"aws_sqs_queue", "sqs_queue_orders", "orders"},
		{"aws_ecs_task_definition", "task_definition_web", "web"},
		{"aws_kms_alias", "alias_shop_app", "shop_app"},
		{"azurerm_subnet_route_table_association", "app_route_table_association", "app"},
		{"aws_s3_bucket", "logs", "logs"},
		// Nothing else would be left, or the label would start with a digit.
		{"aws_sqs_queue", "queue", "queue"},
		{"aws_sqs_queue", "queue_2024", "queue_2024"},
		// Words of the type in the middle stay.
		{"aws_iam_role", "app_role_admin", "app_role_admin"},
	} {
		if got := withoutTypeWords(tc.resourceType, tc.label); got != tc.want {
			t.Errorf("withoutTypeWords(%q, %q): got %q, want %q", tc.resourceType, tc.label, got, tc.want)
		}
	}
}

func TestSharedPrefix(t *testing.T) {
	t.Parallel()
	names := func(labels ...string) []rootfile.Import {
		imports := make([]rootfile.Import, len(labels))
		for i, label := range labels {
			imports[i] = rootfile.Import{Type: "aws_sqs_queue", Name: label}
		}
		return imports
	}
	for _, tc := range []struct {
		imports []rootfile.Import
		want    string
	}{
		{names("shop_prod_web", "shop_prod_api", "logs"), "shop_prod_"},
		{names("shop_prod_web", "shop_dev_api", "shop_logs"), "shop_"},
		// Half isn't most.
		{names("shop_web", "shop_api", "logs", "jobs"), ""},
		// One resource shares nothing.
		{names("shop_web"), ""},
		// A label that is the prefix alone doesn't count.
		{names("shop", "shop", "shop_web"), ""},
	} {
		if got := sharedPrefix(tc.imports); got != tc.want {
			t.Errorf("sharedPrefix(%+v): got %q, want %q", tc.imports, got, tc.want)
		}
	}
}

// Tidied labels drop the words of their type and the prefix most of the
// root's names share, and a type with one resource is labelled main.
// Before, the sandbox's labels read like
// aws_ecs_task_definition.task_definition_ih_sbx_terraform_web.
func TestLabelledTidy(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "aws_sqs_queue", Name: "ih-sbx-terraform-jobs", ID: "q1"},
		{Type: "aws_sqs_queue", Name: "ih-sbx-terraform-second-queue", ID: "q2"},
		{Type: "aws_ecs_task_definition", Name: "task-definition/ih-sbx-terraform-web", ID: "td"},
		{Type: "aws_ecs_service", Name: "ih-sbx-terraform_ih-sbx-terraform-web", ID: "svc1"},
		{Type: "aws_ecs_service", Name: "ih-sbx-terraform_ih-sbx-terraform-api", ID: "svc2"},
		{Type: "aws_ecs_cluster", Name: "ih-sbx-terraform", ID: "cluster"},
		// Stripped, the second log group would take the first one's label,
		// web, so it keeps the prefix.
		{Type: "aws_cloudwatch_log_group", Name: "web", ID: "/web"},
		{Type: "aws_cloudwatch_log_group", Name: "ih-sbx-terraform-web", ID: "/ih-sbx-terraform/web"},
		// A remainder starting with a digit keeps the prefix.
		{Type: "aws_cloudwatch_log_group", Name: "ih-sbx-terraform-2024", ID: "/2024"},
	}
	want := []rootfile.Import{
		{Type: "aws_cloudwatch_log_group", Name: "ih_sbx_terraform_2024", ID: "/2024"},
		{Type: "aws_cloudwatch_log_group", Name: "ih_sbx_terraform_web", ID: "/ih-sbx-terraform/web"},
		{Type: "aws_cloudwatch_log_group", Name: "web", ID: "/web"},
		{Type: "aws_ecs_cluster", Name: "main", ID: "cluster"},
		{Type: "aws_ecs_service", Name: "api", ID: "svc2"},
		{Type: "aws_ecs_service", Name: "web", ID: "svc1"},
		{Type: "aws_ecs_task_definition", Name: "main", ID: "td"},
		{Type: "aws_sqs_queue", Name: "jobs", ID: "q1"},
		{Type: "aws_sqs_queue", Name: "second", ID: "q2"},
	}
	if got := labelled(imports, nil, true); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v,\nwant %+v", got, want)
	}
	reversed := make([]rootfile.Import, len(imports))
	for i, imp := range imports {
		reversed[len(imports)-1-i] = imp
	}
	if got := labelled(reversed, nil, true); !reflect.DeepEqual(got, want) {
		t.Errorf("reordered input: got %+v,\nwant %+v", got, want)
	}
}

// What an incremental import adds is labelled main only if the root has no
// resource of its type, and never takes a label the root has.
func TestLabelledTidyKeepsTaken(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "aws_sqs_queue", Name: "shop-jobs", ID: "q1"},
		{Type: "aws_sqs_queue", Name: "shop-orders", ID: "q2"},
		{Type: "aws_s3_bucket", Name: "shop-logs", ID: "b1"},
		{Type: "aws_sns_topic", Name: "shop-events", ID: "t1"},
	}
	taken := Names{"aws_sqs_queue.jobs": true, "aws_s3_bucket.main": true, "data.aws_sns_topic.x": true}
	want := []rootfile.Import{
		{Type: "aws_s3_bucket", Name: "logs", ID: "b1"},
		{Type: "aws_sns_topic", Name: "main", ID: "t1"},
		{Type: "aws_sqs_queue", Name: "orders", ID: "q2"},
		{Type: "aws_sqs_queue", Name: "shop_jobs", ID: "q1"},
	}
	if got := labelled(imports, taken, true); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v,\nwant %+v", got, want)
	}
}

func TestWithoutAbbreviation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ resourceType, label, want string }{
		{"azurerm_key_vault", "kv_app_prod", "app_prod"},
		{"azurerm_resource_group", "rg_app_prod_uks_001", "app_prod_uks_001"},
		{"google_compute_firewall_policy", "allow_ssh_fw", "allow_ssh"},
		// Only a whole word is the abbreviation.
		{"azurerm_key_vault", "akv_app", "akv_app"},
		// Nothing else would be left, or the label would start with a digit.
		{"azurerm_key_vault", "kv", "kv"},
		{"azurerm_key_vault", "kv_2024", "kv_2024"},
		// AWS has none, and another provider isn't covered.
		{"aws_s3_bucket", "s3_logs", "s3_logs"},
		{"azapi_resource", "kv_app", "kv_app"},
	} {
		if got := withoutAbbreviation(tc.resourceType, tc.label); got != tc.want {
			t.Errorf("withoutAbbreviation(%q, %q): got %q, want %q", tc.resourceType, tc.label, got, tc.want)
		}
	}
}

func TestLabelledDropsTheVendorAbbreviation(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "azurerm_key_vault", Name: "kv-app-prod", ID: "/kv/1"},
		{Type: "azurerm_key_vault", Name: "app-prod", ID: "/kv/2"},
		{Type: "azurerm_key_vault", Name: "kv-shop-test", ID: "/kv/3"},
	}
	var got []string
	for _, imp := range labelled(imports, nil, true) {
		got = append(got, imp.Name)
	}
	// kv-app-prod and app-prod give the same label, which the import ID
	// order tells apart; kv-shop-test gives shop_test.
	if want := []string{"app_prod", "app_prod_2", "shop_test"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A root that matches a repository labels the only resource of a type
// this, as its roots do: the resources that share their type keep their
// own names, and an earlier import's main stays where it was.
func TestRelabelledSoleLabel(t *testing.T) {
	t.Parallel()
	imports := []rootfile.Import{
		{Type: "aws_vpc", Name: "core", ID: "vpc-1"},
		{Type: "aws_sqs_queue", Name: "orders", ID: "q-1"},
		{Type: "aws_sqs_queue", Name: "billing", ID: "q-2"},
	}
	got := relabelled(imports, nil, true, nil, "this")
	var labels []string
	for _, imp := range got {
		labels = append(labels, imp.Type+"."+imp.Name)
	}
	want := []string{"aws_sqs_queue.billing", "aws_sqs_queue.orders", "aws_vpc.this"}
	if !reflect.DeepEqual(labels, want) {
		t.Errorf("got %v, want %v", labels, want)
	}

	// Without the style, main.
	if got := relabelled(imports, nil, true, nil, ""); got[2].Name != "main" {
		t.Errorf("without a sole label: %+v", got)
	}

	// An earlier import's main stays, so that nothing moves; a new root's
	// only resource of a type is this.
	previous := &Previous{Addresses: []Managed{{Type: "aws_vpc", ID: "vpc-1", Address: "aws_vpc.main"}}}
	kept := relabelled(imports[:1], nil, true, previous, "this")
	if kept[0].Name != "main" {
		t.Errorf("an earlier root's main: got %+v", kept)
	}
	// A root generated with a repository to match, then without, keeps its
	// this: nothing moves.
	previous = &Previous{Addresses: []Managed{{Type: "aws_vpc", ID: "vpc-1", Address: "aws_vpc.this"}}}
	if kept := relabelled(imports[:1], nil, true, previous, ""); kept[0].Name != "this" {
		t.Errorf("an earlier root's this, regenerated without a sole label: got %+v", kept)
	}
	for _, tt := range []struct {
		old, base string
		want      bool
	}{{"this", "core", true}, {"main", "core", true}, {"other", "core", false}} {
		if got := keepsLabel(tt.old, tt.base, true, "this"); got != tt.want {
			t.Errorf("keepsLabel(%q, %q) = %v", tt.old, tt.base, got)
		}
	}
}
