// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package google

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/api/compute/v1"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// The public access check of Compute Engine instances. An instance is open
// to everyone when one of its interfaces has an external address and the
// firewalls of that interface's network let everyone in: the hierarchical
// policies, the VPC rules and the network policies, global and regional,
// in the order the network sets, and the implied deny after them.
//
// Routes are not read: yes means an external address and firewalls that
// let everyone in, and a network without a route to the internet gateway
// is still yes. No is never drawn from a route.
//
// The instances come from the list of the project's instances (see
// instancesOnce). The firewalls take, for each network of an instance with
// an external address, networks.get and networks.getEffectiveFirewalls, and
// for each of its regions that has such an instance
// regionNetworkFirewallPolicies.getEffectiveFirewalls.

const (
	beforeVPCRules = "BEFORE_CLASSIC_FIREWALL"
	afterVPCRules  = "AFTER_CLASSIC_FIREWALL"
)

// The types of firewall policy.
const (
	hierarchyPolicy      = "HIERARCHY"
	globalPolicy         = "NETWORK"
	regionalPolicy       = "NETWORK_REGIONAL"
	regionalSystemPolicy = "SYSTEM_REGIONAL"
)

// networkFirewalls is what is read of a network for every region.
type networkFirewalls struct {
	// order says whether the network policies are read before or after the
	// VPC rules.
	order    string
	vpc      []*compute.Firewall
	policies []firewallPolicy
}

// firewallPolicy is a policy in effect on a network.
type firewallPolicy struct {
	typ      string
	priority int64
	rules    []*compute.FirewallPolicyRule
}

// firewalls is what filters the traffic of a network in a region.
type firewalls struct {
	order    string
	vpc      []*compute.Firewall
	policies []firewallPolicy
}

// firewallsOf returns the firewalls of the network with the URL network in
// region, nil when they can't be read.
type firewallsOf func(network, region string) *firewalls

// CheckPublicAccess makes the list of the instances read what the check
// needs (see harvest.ProviderWithPublicAccess).
func (p *Provider) CheckPublicAccess() { p.runCaches().publicAccess.Store(true) }

// PublicAccess answers for each google_compute_instance of resources.
func (p *Provider) PublicAccess(ctx context.Context, resources []harvest.Resource) []exposure.Finding {
	var ids []string
	for _, r := range resources {
		if r.Address.Type == "google_compute_instance" {
			ids = append(ids, r.Observed.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	list, err := instancesOnce(ctx, p.projectName)
	if err != nil {
		p.warnOnce(ctx, "instances "+p.projectName, err)
	}
	read := func(network, region string) *firewalls { return p.firewalls(ctx, network, region) }
	findings := make([]exposure.Finding, 0, len(ids))
	for _, id := range ids {
		answer := exposure.Unsure(exposure.NotRead)
		if instance := list.instances[id]; instance != nil {
			answer = instanceAccess(instance, read)
		}
		findings = append(findings, exposure.Finding{Type: "google_compute_instance", ID: id, Answer: answer})
	}
	return findings
}

// warnOnce warns, once in the run for key, that what depends on something
// that can't be read is unknown.
func (p *Provider) warnOnce(ctx context.Context, key string, err error) {
	_, _ = cachesOf(ctx).warned.once(key, func() (struct{}, error) {
		logging.Warnf("google: public access: %v; the instances that depend on it are unknown", err)
		return struct{}{}, nil
	})
}

// firewalls reads, once in the run, what filters the network in region,
// nil when it can't be read.
func (p *Provider) firewalls(ctx context.Context, network, region string) *firewalls {
	path := computeID(network)
	parts := strings.Split(path, "/")
	if len(parts) != 5 || parts[2] != "global" || parts[3] != "networks" || region == "" {
		return nil
	}
	// The network is its host project's, with a shared VPC, and read with
	// the credentials of the instance's project.
	host, name := parts[1], parts[4]
	caches := cachesOf(ctx)
	key := impersonation(ctx, p.projectName) + "\x00" + path
	n, err := caches.networks.once(key, func() (networkFirewalls, error) {
		n, err := readNetworkFirewalls(ctx, p.projectName, host, name)
		if err != nil {
			err = fmt.Errorf("the firewalls of %s: %w", path, err)
			p.warnOnce(ctx, key, err)
		}
		return n, err
	})
	if err != nil {
		return nil
	}
	regional, err := caches.regionPolicies.once(key+"\x00"+region, func() ([]firewallPolicy, error) {
		policies, err := readRegionPolicies(ctx, p.projectName, host, region, network)
		if err != nil {
			err = fmt.Errorf("the firewall policies of %s in %s: %w", path, region, err)
			p.warnOnce(ctx, key+"\x00"+region, err)
		}
		return policies, err
	})
	if err != nil {
		return nil
	}
	return &firewalls{order: n.order, vpc: n.vpc, policies: slices.Concat(n.policies, regional)}
}

func readNetworkFirewalls(ctx context.Context, project, host, network string) (networkFirewalls, error) {
	svc, err := compute.NewService(ctx, clientOptions(ctx, project)...)
	if err != nil {
		return networkFirewalls{}, err
	}
	found, err := svc.Networks.Get(host, network).Fields("networkFirewallPolicyEnforcementOrder").Context(ctx).Do()
	if err != nil {
		return networkFirewalls{}, err
	}
	effective, err := svc.Networks.GetEffectiveFirewalls(host, network).Context(ctx).Do()
	if err != nil {
		return networkFirewalls{}, err
	}
	// The order is left out where it is the default.
	n := networkFirewalls{order: cmp.Or(found.NetworkFirewallPolicyEnforcementOrder, afterVPCRules), vpc: effective.Firewalls}
	for _, policy := range effective.FirewallPolicys {
		// The regional policies are the regional call's.
		if policy != nil && policy.Type != regionalPolicy && policy.Type != regionalSystemPolicy {
			n.policies = append(n.policies, firewallPolicy{policy.Type, policy.Priority, policy.Rules})
		}
	}
	return n, nil
}

func readRegionPolicies(ctx context.Context, project, host, region, network string) ([]firewallPolicy, error) {
	svc, err := compute.NewService(ctx, clientOptions(ctx, project)...)
	if err != nil {
		return nil, err
	}
	effective, err := svc.RegionNetworkFirewallPolicies.GetEffectiveFirewalls(host, region, network).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	var policies []firewallPolicy
	for _, policy := range effective.FirewallPolicys {
		// The hierarchical and global policies, which it has too, are the
		// network call's.
		if policy != nil && policy.Type != hierarchyPolicy && policy.Type != globalPolicy {
			policies = append(policies, firewallPolicy{policy.Type, policy.Priority, policy.Rules})
		}
	}
	return policies, nil
}

// instanceAccess is who can reach instance from anywhere: any of its
// interfaces, over either family, at its external address.
func instanceAccess(instance *compute.Instance, read firewallsOf) exposure.Answer {
	// Every instance has a state: one without wasn't read with
	// publicAccessFields, and its addresses weren't either.
	if instance.Status == "" {
		return exposure.Unsure(exposure.NotRead)
	}
	var zone string
	if parts := strings.Split(computeID(instance.SelfLink), "/"); len(parts) == 6 && parts[2] == "zones" {
		zone = parts[3]
	}
	var paths []exposure.Answer
	for _, nic := range instance.NetworkInterfaces {
		if nic == nil {
			paths = append(paths, exposure.Unsure(exposure.NotRead))
			continue
		}
		for _, family := range []exposure.Family{exposure.IPv4, exposure.IPv6} {
			external := len(nic.AccessConfigs) > 0
			if family == exposure.IPv6 {
				external = len(nic.Ipv6AccessConfigs) > 0 || nic.Ipv6AccessType == "EXTERNAL"
			}
			if !external {
				paths = append(paths, exposure.Closed())
				continue
			}
			filter := exposure.Unsure(exposure.NotRead)
			if fw := read(nic.Network, regionOf(zone)); fw != nil {
				filter = fw.filter(newTarget(instance, nic, family))
			}
			paths = append(paths, filter)
		}
	}
	return exposure.AnyOf(paths...)
}

// target is what a rule can select of an interface and its instance.
type target struct {
	family   exposure.Family
	tags, sa []string
	network  string
	internal []netip.Addr
	external []netip.Addr
}

func newTarget(instance *compute.Instance, nic *compute.NetworkInterface, family exposure.Family) target {
	t := target{family: family, network: computeID(nic.Network)}
	if instance.Tags != nil {
		t.tags = instance.Tags.Items
	}
	for _, account := range instance.ServiceAccounts {
		if account != nil {
			t.sa = append(t.sa, strings.ToLower(account.Email))
		}
	}
	add := func(to *[]netip.Addr, address string) {
		if a, err := netip.ParseAddr(address); err == nil {
			*to = append(*to, a)
		}
	}
	if family == exposure.IPv4 {
		add(&t.internal, nic.NetworkIP)
		for _, c := range nic.AccessConfigs {
			if c != nil {
				add(&t.external, c.NatIP)
			}
		}
		return t
	}
	// An external IPv6 address is the interface's own.
	add(&t.internal, nic.Ipv6Address)
	for _, c := range nic.Ipv6AccessConfigs {
		if c != nil {
			add(&t.internal, c.ExternalIpv6)
		}
	}
	return t
}

// match says whether a rule applies: no, maybe or yes.
type match uint8

const (
	never match = iota
	maybe
	surely
)

// step is a rule that applies, or may, to everyone's traffic to an
// interface.
type step struct {
	ports  exposure.Ports
	action string
	sure   bool
}

// The actions of a step. Any other, such as apply_security_profile_group,
// ends the evaluation with an answer that isn't known.
const (
	allowAction    = "allow"
	denyAction     = "deny"
	gotoNextAction = "goto_next"
)

// filter is what the firewalls let in from anywhere to t.
func (fw *firewalls) filter(t target) exposure.Answer {
	var unknown, system, global, regional []step
	var hierarchies [][]step
	policies := slices.Clone(fw.policies)
	slices.SortStableFunc(policies, func(a, b firewallPolicy) int { return cmp.Compare(a.priority, b.priority) })
	for _, p := range policies {
		steps := policySteps(p.rules, t)
		switch p.typ {
		case hierarchyPolicy:
			hierarchies = append(hierarchies, steps)
		case regionalSystemPolicy:
			system = append(system, steps...)
		case globalPolicy:
			global = append(global, steps...)
		case regionalPolicy:
			regional = append(regional, steps...)
		default:
			// Where another type comes in the order isn't known.
			if len(p.rules) > 0 {
				unknown = []step{{ports: exposure.AllPorts()}}
			}
		}
	}
	vpc := vpcSteps(fw.vpc, t)
	network := [][]step{vpc, global, regional}
	switch fw.order {
	case afterVPCRules:
	case beforeVPCRules:
		network = [][]step{global, regional, vpc}
	default:
		return exposure.Unsure(exposure.UnsupportedRule)
	}
	evaluate := func() (open, may exposure.Ports) {
		levels := [][]step{unknown}
		levels = append(levels, hierarchies...)
		levels = append(levels, system)
		return walk(append(levels, network...))
	}
	open, may := evaluate()
	// The answer doesn't say in which order it lists the hierarchical
	// policies: only what both orders give is proven.
	if len(hierarchies) > 1 {
		slices.Reverse(hierarchies)
		open2, may2 := evaluate()
		open, may = open.Intersect(open2), may.Union(may2)
	}
	var rules exposure.Rules
	rules.Allow(open)
	rules.MaybeAllow(may, exposure.UnsupportedRule)
	return rules.Answer()
}

// walk reads the levels in order, each a list of rules of which the first
// that matches decides; a level that matches nothing, or says goto_next,
// passes on to the next, and what the last passes on is denied. It returns
// the ports proven open and those that may be.
func walk(levels [][]step) (open, may exposure.Ports) {
	// The ports that are surely, and that may be, still undecided.
	sure, might := exposure.AllPorts(), exposure.AllPorts()
	for _, level := range levels {
		var passSure, passMight exposure.Ports
		for _, s := range level {
			reach := s.ports.Intersect(might)
			switch s.action {
			case allowAction:
				may = may.Union(reach)
				if s.sure {
					open = open.Union(s.ports.Intersect(sure))
					sure, might = sure.Subtract(s.ports), might.Subtract(s.ports)
				}
			case denyAction:
				sure = sure.Subtract(s.ports)
				if s.sure {
					might = might.Subtract(s.ports)
				}
			case gotoNextAction:
				passMight = passMight.Union(reach)
				if s.sure {
					passSure = passSure.Union(s.ports.Intersect(sure))
					might = might.Subtract(s.ports)
				}
				sure = sure.Subtract(s.ports)
			default:
				may = may.Union(reach)
				sure = sure.Subtract(s.ports)
				if s.sure {
					might = might.Subtract(s.ports)
				}
			}
		}
		sure, might = sure.Union(passSure), might.Union(passMight)
	}
	return open, may
}

// source is who a rule's source covers.
type source uint8

const (
	// some are only a few: the rule says nothing of everyone.
	some source = iota
	// perhaps may be everyone.
	perhaps
	// everyoneNarrowed names everyone beside something else.
	everyoneNarrowed
	everyone
)

// prefixOf reads a range of a rule, which may be a single address.
func prefixOf(r string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(r); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	return netip.ParsePrefix(r)
}

// rangesSource says who the ranges of family among ranges cover, and
// whether any is of family.
func rangesSource(ranges []string, family exposure.Family) (covers source, ofFamily bool) {
	for _, r := range ranges {
		p, err := prefixOf(r)
		if err == nil && p.Addr().Is4() != (family == exposure.IPv4) {
			continue
		}
		ofFamily = true
		if err != nil {
			covers = max(covers, perhaps)
			continue
		}
		switch exposure.SourceOf(p.String(), family) {
		case exposure.Everyone:
			covers = everyone
		case exposure.Unclear:
			covers = max(covers, perhaps)
		case exposure.Narrow:
		}
	}
	return covers, ofFamily
}

// newStep is the step a rule of action makes, when its source covers from and
// it applies to the interface as applies says. A deny counts only when its
// source names everyone.
func newStep(action string, ports exposure.Ports, from source, applies match) (step, bool) {
	if applies == never || ports.Empty() || from == some || action == denyAction && from == perhaps {
		return step{}, false
	}
	return step{ports: ports, action: action, sure: from == everyone && applies == surely}, true
}

// vpcSteps are the steps of the VPC rules: the lowest priority number first,
// and deny before allow at the same priority.
func vpcSteps(rules []*compute.Firewall, t target) []step {
	sorted := slices.DeleteFunc(slices.Clone(rules), func(r *compute.Firewall) bool {
		return r == nil || r.Disabled || r.Direction != "" && r.Direction != "INGRESS"
	})
	slices.SortStableFunc(sorted, func(a, b *compute.Firewall) int {
		return cmp.Or(cmp.Compare(a.Priority, b.Priority), cmp.Compare(len(b.Denied), len(a.Denied)))
	})
	var steps []step
	for _, r := range sorted {
		applies := surely
		if len(r.TargetTags)+len(r.TargetServiceAccounts) > 0 {
			applies = never
			if slices.ContainsFunc(r.TargetTags, func(tag string) bool { return slices.Contains(t.tags, tag) }) || hasAccount(r.TargetServiceAccounts, t.sa) {
				applies = surely
			}
		}
		from, ofFamily := rangesSource(r.SourceRanges, t.family)
		// Without any source, everyone over IPv4. Source tags and service
		// accounts add the addresses of instances to the ranges.
		if len(r.SourceRanges)+len(r.SourceTags)+len(r.SourceServiceAccounts) == 0 && t.family == exposure.IPv4 {
			from, ofFamily = everyone, true
		}
		if !ofFamily {
			continue
		}
		applies = min(applies, t.destination(r.DestinationRanges))
		add := func(action, protocol string, ports []string) {
			p, understood := layer4(protocol, ports)
			a := applies
			if !understood {
				a = min(a, maybe)
			}
			if s, ok := newStep(action, p, from, a); ok {
				steps = append(steps, s)
			}
		}
		for _, d := range r.Denied {
			add(denyAction, d.IPProtocol, d.Ports)
		}
		for _, a := range r.Allowed {
			add(allowAction, a.IPProtocol, a.Ports)
		}
		if len(r.Allowed)+len(r.Denied) == 0 {
			add("", "all", nil)
		}
	}
	return steps
}

func hasAccount(of, accounts []string) bool {
	return slices.ContainsFunc(of, func(a string) bool { return slices.Contains(accounts, strings.ToLower(a)) })
}

// destination says whether a rule to the ranges applies to the interface.
// Without ranges it does. A rule is matched against the internal address;
// one that names the external address alone may apply.
func (t target) destination(ranges []string) match {
	if len(ranges) == 0 {
		return surely
	}
	applies := never
	for _, r := range ranges {
		p, err := prefixOf(r)
		switch {
		case err != nil:
			applies = max(applies, maybe)
		case p.Addr().Is4() != (t.family == exposure.IPv4):
		case p.Bits() == 0 || slices.ContainsFunc(t.internal, p.Contains):
			return surely
		case len(t.internal) == 0 || slices.ContainsFunc(t.external, p.Contains):
			applies = max(applies, maybe)
		}
	}
	return applies
}

// layer4 are the ports of protocol, every one of them without ports, none
// for a protocol without ports. It is not understood when a range can't be
// read, and then covers every port.
func layer4(protocol string, ranges []string) (exposure.Ports, bool) {
	var p exposure.Protocol
	switch strings.ToLower(protocol) {
	case "all":
		return exposure.AllPorts(), true
	case "tcp", "6":
		p = exposure.TCP
	case "udp", "17":
		p = exposure.UDP
	case "":
		return exposure.AllPorts(), false
	default:
		return exposure.Ports{}, true
	}
	if len(ranges) == 0 {
		return exposure.PortRange(p, -1, -1), true
	}
	var ports exposure.Ports
	for _, r := range ranges {
		first, last, ranged := strings.Cut(r, "-")
		if !ranged {
			last = first
		}
		from, errFrom := strconv.Atoi(first)
		to, errTo := strconv.Atoi(last)
		if errors.Join(errFrom, errTo) != nil || from < 0 || to < from {
			return exposure.PortRange(p, -1, -1), false
		}
		ports = ports.Union(exposure.PortRange(p, from, to))
	}
	return ports, true
}

// policySteps are the steps of a policy's rules, lowest priority number
// first.
func policySteps(rules []*compute.FirewallPolicyRule, t target) []step {
	sorted := slices.DeleteFunc(slices.Clone(rules), func(r *compute.FirewallPolicyRule) bool {
		return r == nil || r.Disabled || r.Direction == "EGRESS"
	})
	slices.SortStableFunc(sorted, func(a, b *compute.FirewallPolicyRule) int { return cmp.Compare(a.Priority, b.Priority) })
	var steps []step
	for _, r := range sorted {
		applies := t.policyTarget(r)
		action := r.Action
		add := func(ports exposure.Ports, from source, a match) {
			if s, ok := newStep(action, ports, from, a); ok {
				steps = append(steps, s)
			}
		}
		m := r.Match
		if m == nil {
			add(exposure.AllPorts(), perhaps, applies)
			continue
		}
		from := policySource(m, t.family)
		destination := t.destination(m.DestIpRanges)
		if len(m.DestAddressGroups)+len(m.DestFqdns)+len(m.DestRegionCodes)+len(m.DestThreatIntelligences) > 0 ||
			m.DestNetworkType+m.DestNetworkContext != "" {
			destination = min(destination, maybe)
		}
		applies = min(applies, destination)
		if r.Direction != "" && r.Direction != "INGRESS" {
			applies = min(applies, maybe)
		}
		if len(m.Layer4Configs) == 0 {
			add(exposure.AllPorts(), from, applies)
		}
		for _, c := range m.Layer4Configs {
			ports, understood := layer4(c.IpProtocol, c.Ports)
			a := applies
			if !understood {
				a = min(a, maybe)
			}
			add(ports, from, a)
		}
	}
	return steps
}

// policySource says who a policy rule's source covers. Its source
// conditions add up, but for the network type, which narrows them: one
// other than the internet's never matches traffic from there. Only ranges
// that name everyone, with nothing beside them, are taken to be everyone.
func policySource(m *compute.FirewallPolicyRuleMatcher, family exposure.Family) source {
	for _, network := range []string{m.SrcNetworkContext, m.SrcNetworkType} {
		switch network {
		case "", "UNSPECIFIED", "INTERNET":
		case "NON_INTERNET", "INTRA_VPC", "VPC_NETWORKS":
			return some
		default:
			return perhaps
		}
	}
	covers, ofFamily := rangesSource(m.SrcIpRanges, family)
	// What may hold any address, and what only instances of VPC networks
	// match.
	wide := len(m.SrcAddressGroups) + len(m.SrcFqdns) + len(m.SrcRegionCodes) + len(m.SrcThreatIntelligences)
	internal := len(m.SrcSecureTags) + len(m.SrcNetworks)
	switch {
	case covers == everyone && wide+internal > 0:
		return everyoneNarrowed
	case covers == everyone:
		return everyone
	case wide > 0:
		return perhaps
	case !ofFamily && len(m.SrcIpRanges) == 0 && internal == 0:
		// No source that is known of: an ingress rule has one.
		return perhaps
	}
	return covers
}

// policyTarget says whether a policy rule applies to the interface.
func (t target) policyTarget(r *compute.FirewallPolicyRule) match {
	switch r.TargetType {
	case "", "INSTANCES":
	case "INTERNAL_MANAGED_LB":
		return never
	default:
		return maybe
	}
	applies := surely
	if len(r.TargetResources) > 0 {
		applies = never
		for _, resource := range r.TargetResources {
			switch path := computeID(resource); {
			case path == t.network || resource == t.network:
				applies = surely
			// The same name, with its project written another way.
			case lastSegment(resource) == lastSegment(t.network):
				applies = max(applies, maybe)
			}
		}
	}
	if len(r.TargetServiceAccounts) > 0 && !hasAccount(r.TargetServiceAccounts, t.sa) {
		return never
	}
	// The instances' secure tags aren't read. A tag no longer in effect
	// selects nothing.
	if len(r.TargetSecureTags) > 0 {
		if !slices.ContainsFunc(r.TargetSecureTags, func(tag *compute.FirewallPolicyRuleSecureTag) bool { return tag == nil || tag.State != "INEFFECTIVE" }) {
			return never
		}
		applies = min(applies, maybe)
	}
	if len(r.TargetForwardingRules) > 0 {
		applies = min(applies, maybe)
	}
	return applies
}
