// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"reflect"
	"strings"
	"testing"
)

func TestSecurityGroupMapsItsRules(t *testing.T) {
	t.Parallel()
	c := cluster(t, `resource "aws_security_group" "web" {
  description            = "Web tier"
  name                   = "web"
  name_prefix            = null
  revoke_rules_on_delete = false
  tags                   = merge(local.tags, { Team = "web" })
  vpc_id                 = aws_vpc.main.id
}
resource "aws_vpc_security_group_egress_rule" "web_egress_all_anywhere" {
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
  security_group_id = aws_security_group.web.id
  tags              = merge(local.tags, { Name = "web-out", Team = "web" })
}
resource "aws_vpc_security_group_ingress_rule" "web_ingress_tcp_443_anywhere" {
  cidr_ipv4         = "0.0.0.0/0"
  description       = "HTTPS"
  from_port         = 443
  ip_protocol       = "tcp"
  security_group_id = aws_security_group.web.id
  tags              = merge(local.tags, { Name = "https", Team = "web", Tier = "edge" })
  to_port           = 443
}
resource "aws_vpc_security_group_ingress_rule" "web_ingress_tcp_8080_self" {
  from_port                    = 8080
  ip_protocol                  = "tcp"
  referenced_security_group_id = aws_security_group.web.id
  security_group_id            = aws_security_group.web.id
  tags                         = merge(local.tags, { Name = "https", Team = "web" })
  to_port                      = 8080
}
`)
	call, err := awsSecurityGroup.Map(c)
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, awsSecurityGroup, call)
	for _, want := range []string{
		`name = "web"`,
		"use_name_prefix = false",
		"enable_exclusive_rules = false",
		`description = "Web tier"`,
		"vpc_id = aws_vpc.main.id",
		`tags = merge(local.tags, { Team = "web" })`,
		`"https" = { cidr_ipv4 = "0.0.0.0/0" ip_protocol = "tcp" description = "HTTPS" from_port = 443 to_port = 443 tags = { Tier = "edge" } }`,
		// The Name tag is taken: the rule's name in the root is its key.
		`"web_ingress_tcp_8080_self" = { name = "https" referenced_security_group_id = "self" ip_protocol = "tcp"`,
		`"web-out" = { cidr_ipv4 = "0.0.0.0/0" ip_protocol = "-1" }`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"revoke_rules_on_delete", "Name"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("call has %q:\n%s", unwanted, got)
		}
	}
	wantAddresses := map[string]string{
		"aws_security_group.web": "aws_security_group.this[0]",
		"aws_vpc_security_group_egress_rule.web_egress_all_anywhere":       `aws_vpc_security_group_egress_rule.this["web-out"]`,
		"aws_vpc_security_group_ingress_rule.web_ingress_tcp_443_anywhere": `aws_vpc_security_group_ingress_rule.this["https"]`,
		"aws_vpc_security_group_ingress_rule.web_ingress_tcp_8080_self":    `aws_vpc_security_group_ingress_rule.this["web_ingress_tcp_8080_self"]`,
	}
	if !reflect.DeepEqual(call.Addresses, wantAddresses) {
		t.Errorf("addresses: got %v, want %v", call.Addresses, wantAddresses)
	}
	if call.Outputs["aws_security_group.web"]["id"] != "id" {
		t.Errorf("outputs: %v", call.Outputs)
	}
}

func TestSecurityGroupWithoutRules(t *testing.T) {
	t.Parallel()
	call, err := awsSecurityGroup.Map(cluster(t, `resource "aws_security_group" "empty" {
  description = "Managed by Terraform"
  name        = "empty"
  vpc_id      = "vpc-0123"
}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := called(t, awsSecurityGroup, call)
	for _, unwanted := range []string{"ingress_rules", "egress_rules", "tags"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("call sets %s:\n%s", unwanted, got)
		}
	}
}

func TestSecurityGroupDeclines(t *testing.T) {
	t.Parallel()
	group := `resource "aws_security_group" "web" {
  description = "Web"
  name        = "web"
  tags        = { Team = "web" }
  vpc_id      = "vpc-0123"
}
`
	rule := func(extra string) string {
		return group + `resource "aws_vpc_security_group_ingress_rule" "https" {
  cidr_ipv4         = "0.0.0.0/0"
  ip_protocol       = "-1"
  security_group_id = aws_security_group.web.id
` + extra + `}
`
	}
	for name, tc := range map[string]struct{ src, want string }{
		"name prefix":       {strings.Replace(group, `name        = "web"`, `name_prefix = "web-"`, 1), "name prefix"},
		"no Name tag":       {rule(`  tags = { Team = "web" }` + "\n"), "no Name tag"},
		"untagged rule":     {rule(""), "no Name tag"},
		"lacks group tag":   {rule(`  tags = { Name = "https" }` + "\n"), "lacks the tag Team"},
		"another tag value": {rule(`  tags = { Name = "https", Team = "db" }` + "\n"), "lacks the tag Team"},
		"one port":          {rule(`  from_port = 80` + "\n" + `  tags = { Name = "https", Team = "web" }` + "\n"), "sets one port"},
		"two peers":         {rule(`  cidr_ipv6 = "::/0"` + "\n" + `  tags = { Name = "https", Team = "web" }` + "\n"), "takes one"},
		"unmapped argument": {rule(`  region = "eu-west-1"` + "\n" + `  tags = { Name = "https", Team = "web" }` + "\n"), "region"},
		"another local":     {strings.Replace(rule(`  tags = merge(local.other, { Name = "https", Team = "web" })`+"\n"), `{ Team = "web" }`, `merge(local.tags, { Team = "web" })`, 1), "same local"},
		"rule of no group":  {strings.Replace(rule(`  tags = { Name = "https", Team = "web" }`+"\n"), "aws_security_group.web.id", "aws_security_group.other.id", 1), "isn't in"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := awsSecurityGroup.Map(cluster(t, tc.src))
			if !IsDecline(err) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want a decline naming %q", err, tc.want)
			}
		})
	}
}
