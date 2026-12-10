// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"maps"
	"slices"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// awsSecurityGroup maps a security group and its rules, each an
// aws_vpc_security_group_ingress_rule or aws_vpc_security_group_egress_rule,
// onto terraform-aws-modules/security-group/aws, whose 6 line makes the
// rules as those resources too, one for each entry of its ingress_rules and
// egress_rules (the 5 line made inline rules, and forced a Name tag and
// timeouts on the group). The module gives every rule the group's tags,
// its Name tag, which is the rule's name or its key, and its own tags, so
// it declines a group whose rules don't have exactly that. Rules AWS
// gives a default group aren't selected, so a default group stays in the
// root unless configuration has changed it.
//
// The module's exclusive rules, which would revoke every rule the call
// doesn't have, are left off, as a rule left out of the import stays.
var awsSecurityGroup = Adapter{
	Source:   "terraform-aws-modules/security-group/aws",
	Version:  "6.0.0",
	Anchor:   "aws_security_group",
	Members:  []string{"aws_vpc_security_group_egress_rule", "aws_vpc_security_group_ingress_rule"},
	Repeated: []string{"aws_vpc_security_group_egress_rule", "aws_vpc_security_group_ingress_rule"},
	Inputs: []string{
		"description", "egress_rules", "enable_exclusive_rules", "ingress_rules",
		"name", "revoke_rules_on_delete", "tags", "use_name_prefix", "vpc_id",
	},
	Outputs: []string{"arn", "id", "name", "owner_id", "vpc_id"},
	Targets: []string{
		"aws_security_group.this", "aws_vpc_security_group_egress_rule.this", "aws_vpc_security_group_ingress_rule.this",
	},
	Map: mapSecurityGroup,
	// The module's variables' defaults, from its variables.tf. Its rules
	// are exclusive and its names prefixes by default: the call turns both
	// off.
	Defaults: map[string]cty.Value{
		"revoke_rules_on_delete": cty.False,
	},
	// The module sets these from the inputs as they are (main.tf). Rule
	// tags and ports are not: the tags merge the group's, the Name tag and
	// the rule's own, and the ports each default to the other.
	Inverse: map[string]string{
		"aws_security_group.this.description":                     "description",
		"aws_security_group.this.revoke_rules_on_delete":          "revoke_rules_on_delete",
		"aws_security_group.this.vpc_id":                          "vpc_id",
		"aws_vpc_security_group_egress_rule.this.cidr_ipv4":       "egress_rules[each.key].cidr_ipv4",
		"aws_vpc_security_group_egress_rule.this.cidr_ipv6":       "egress_rules[each.key].cidr_ipv6",
		"aws_vpc_security_group_egress_rule.this.description":     "egress_rules[each.key].description",
		"aws_vpc_security_group_egress_rule.this.ip_protocol":     "egress_rules[each.key].ip_protocol",
		"aws_vpc_security_group_egress_rule.this.prefix_list_id":  "egress_rules[each.key].prefix_list_id",
		"aws_vpc_security_group_ingress_rule.this.cidr_ipv4":      "ingress_rules[each.key].cidr_ipv4",
		"aws_vpc_security_group_ingress_rule.this.cidr_ipv6":      "ingress_rules[each.key].cidr_ipv6",
		"aws_vpc_security_group_ingress_rule.this.description":    "ingress_rules[each.key].description",
		"aws_vpc_security_group_ingress_rule.this.ip_protocol":    "ingress_rules[each.key].ip_protocol",
		"aws_vpc_security_group_ingress_rule.this.prefix_list_id": "ingress_rules[each.key].prefix_list_id",
	},
}

func mapSecurityGroup(c Cluster) (*Call, error) {
	group := c.Anchor.Address()
	call := &Call{
		Addresses: map[string]string{group: "aws_security_group.this[0]"},
		Outputs: map[string]map[string]string{group: {
			"arn":      "arn",
			"id":       "id",
			"name":     "name",
			"owner_id": "owner_id",
			"vpc_id":   "vpc_id",
		}},
	}
	r := Read(group, c.Anchor.Body)
	if _, ok := r.Attr("name_prefix"); ok {
		return nil, Declinef("%s has a name prefix", group)
	}
	name, ok := r.Attr("name")
	if !ok {
		return nil, Declinef("%s has no name", group)
	}
	call.Set("name", name)
	call.Set("use_name_prefix", hclwrite.TokensForValue(cty.False))
	// The module can't leave its rules to the root: they are the call's.
	call.Set("enable_exclusive_rules", hclwrite.TokensForValue(cty.False))
	r.CopyAs(call, Pair{"description", "description"}, Pair{"revoke_rules_on_delete", "revoke_rules_on_delete"}, Pair{"vpc_id", "vpc_id"})
	tags, err := readRuleTags(r, group)
	if err != nil {
		return nil, err
	}
	if tags.tokens != nil {
		call.Set("tags", tags.tokens)
	}
	if err := r.Done(); err != nil {
		return nil, err
	}

	var ingress, egress ruleSet
	for _, m := range c.Members {
		set := &ingress
		if m.Type == "aws_vpc_security_group_egress_rule" {
			set = &egress
		}
		key, err := set.add(c.Anchor, m, tags)
		if err != nil {
			return nil, err
		}
		address, err := indexedAddress(m.Type+".this", key)
		if err != nil {
			return nil, err
		}
		call.Addresses[m.Address()] = address
	}
	if len(ingress.entries) > 0 {
		call.Set("ingress_rules", ingress.tokens())
	}
	if len(egress.entries) > 0 {
		call.Set("egress_rules", egress.tokens())
	}
	return call, nil
}

// ruleTags are the tags of a group or of a rule: those that refer to a
// local, which a root lifts the tags every resource shares into, and the
// literal ones.
type ruleTags struct {
	tokens hclwrite.Tokens // as written, nil for none
	base   hclwrite.Tokens // the local they merge over, nil for none
	values map[string]string
}

func readRuleTags(r *Reader, address string) (ruleTags, error) {
	tags := ruleTags{values: map[string]string{}}
	tokens, ok := r.Attr("tags")
	if !ok {
		return tags, nil
	}
	base, v, ok := splitLocalTags(tokens)
	if !ok || (!v.IsNull() && !v.Type().IsMapType() && !v.Type().IsObjectType()) {
		return tags, Declinef("%s's tags aren't literal", address)
	}
	tags.tokens, tags.base = tokens, base
	if !v.IsNull() {
		for it := v.ElementIterator(); it.Next(); {
			k, val := it.Element()
			if val.IsNull() || val.Type() != cty.String {
				return tags, Declinef("%s's tag %s isn't a string", address, k.AsString())
			}
			tags.values[k.AsString()] = val.AsString()
		}
	}
	return tags, nil
}

// ruleSet is the rules of one direction, by their keys in the module's
// ingress_rules or egress_rules.
type ruleSet struct {
	keys    []string
	entries []hclwrite.ObjectAttrTokens
}

// add adds a rule, which must be in group, and returns its key: the
// rule's name in the root. A rule's Name tag is the module's name for it,
// set when it isn't the key.
func (s *ruleSet) add(group, m Resource, groupTags ruleTags) (string, error) {
	r := Read(m.Address(), m.Body)
	if !r.RefersTo("security_group_id", group) {
		return "", Declinef("%s isn't in %s", m.Address(), group.Address())
	}
	tags, err := readRuleTags(r, m.Address())
	if err != nil {
		return "", err
	}
	if !sameTokens(tags.base, groupTags.base) {
		return "", Declinef("%s and %s don't merge their tags over the same local, and the module gives the rule the group's tags", m.Address(), group.Address())
	}
	name := tags.values["Name"]
	if name == "" {
		return "", Declinef("%s has no Name tag, and the module names it", m.Address())
	}
	own := maps.Clone(tags.values)
	delete(own, "Name")
	for k, v := range groupTags.values {
		if k == "Name" {
			continue
		}
		if got, ok := own[k]; !ok || got != v {
			return "", Declinef("%s lacks the tag %s of %s, which the module gives its rules", m.Address(), k, group.Address())
		}
		delete(own, k)
	}

	// The Name tag is the key where it is free, as in a call written by
	// hand; the rule's name in the root is the key otherwise, with the
	// Name tag as the rule's name.
	key := name
	if slices.Contains(s.keys, key) {
		key = m.Name
	}
	if slices.Contains(s.keys, key) {
		return "", Declinef("%s has the same name as another rule", m.Address())
	}
	object := &Object{}
	if name != key {
		object.Set("name", hclwrite.TokensForValue(cty.StringVal(name)))
	}
	for _, arg := range []string{"cidr_ipv4", "cidr_ipv6", "prefix_list_id"} {
		if value, ok := r.Attr(arg); ok {
			object.Set(arg, value)
		}
	}
	if r.RefersTo("referenced_security_group_id", group) {
		object.Set("referenced_security_group_id", hclwrite.TokensForValue(cty.StringVal("self")))
	} else if value, ok := r.Attr("referenced_security_group_id"); ok {
		object.Set("referenced_security_group_id", value)
	}
	if err := r.Require(object, Pair{"ip_protocol", "ip_protocol"}); err != nil {
		return "", err
	}
	object.Copy(r, "description")
	if peers := countPeers(object); peers != 1 {
		return "", Declinef("%s has %d of cidr_ipv4, cidr_ipv6, prefix_list_id and referenced_security_group_id, and the module takes one", m.Address(), peers)
	}
	from, hasFrom := r.Attr("from_port")
	to, hasTo := r.Attr("to_port")
	if hasFrom != hasTo {
		return "", Declinef("%s sets one port, and the module gives both the same", m.Address())
	}
	if hasFrom {
		object.Set("from_port", from)
		object.Set("to_port", to)
	}
	if len(own) > 0 {
		object.Set("tags", hclwrite.TokensForValue(stringMap(own)))
	}
	if err := r.Done(); err != nil {
		return "", err
	}
	s.keys = append(s.keys, key)
	s.entries = append(s.entries, hclwrite.ObjectAttrTokens{Name: hclwrite.TokensForValue(cty.StringVal(key)), Value: object.Tokens()})
	return key, nil
}

func (s *ruleSet) tokens() hclwrite.Tokens {
	return hclwrite.TokensForObject(s.entries)
}

// countPeers returns how many of the peers a rule can name the object
// sets.
func countPeers(o *Object) int {
	n := 0
	for _, a := range o.attrs {
		switch string(a.Name.Bytes()) {
		case "cidr_ipv4", "cidr_ipv6", "prefix_list_id", "referenced_security_group_id":
			n++
		}
	}
	return n
}
