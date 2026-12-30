// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// The public access check of EC2 instances. An instance is open to everyone
// when one of its interfaces has a public address whose subnet routes to an
// internet gateway, and the security groups and the subnet's network ACL
// both let everyone in. It reads what the listers of instances, security
// groups, subnets, route tables and network ACLs were answered with, and
// lists a region-wide collection itself only where no lister did.

// awsNetwork is the network of a region. A nil slice was not read.
type awsNetwork struct {
	subnets []types.Subnet
	groups  []types.SecurityGroup
	tables  []types.RouteTable
	acls    []types.NetworkAcl
}

// publicAccess keeps what the listers of one call read for the check. A nil
// one, as when the check is off, keeps nothing.
type publicAccess struct {
	mu        sync.Mutex
	instances map[string]types.Instance
	network   awsNetwork
}

func (a *publicAccess) sawInstance(instance *types.Instance) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.instances == nil {
		a.instances = map[string]types.Instance{}
	}
	a.instances[aws.ToString(instance.InstanceId)] = *instance
}

// keep sets to, one of a's collections, to all, which was read in full, and
// so is not nil even when there is none.
func keep[T any](a *publicAccess, to *[]T, all []T) {
	a.mu.Lock()
	defer a.mu.Unlock()
	*to = append(make([]T, 0, len(all)), all...)
}

func (a *publicAccess) sawSubnets(all []types.Subnet) {
	if a != nil {
		keep(a, &a.network.subnets, all)
	}
}

func (a *publicAccess) sawGroups(all []types.SecurityGroup) {
	if a != nil {
		keep(a, &a.network.groups, all)
	}
}

func (a *publicAccess) sawRouteTables(all []types.RouteTable) {
	if a != nil {
		keep(a, &a.network.tables, all)
	}
}

func (a *publicAccess) sawACLs(all []types.NetworkAcl) {
	if a != nil {
		keep(a, &a.network.acls, all)
	}
}

// accessKeeper is a lister that keeps what it reads for the check, as one
// that embeds Service does.
type accessKeeper interface{ keepAccess(a *publicAccess) }

func (s *Service) keepAccess(a *publicAccess) { s.access = a }

// CheckPublicAccess makes the services listed from now on keep what the
// check reads (see harvest.ProviderWithPublicAccess).
func (p *Provider) CheckPublicAccess() { p.access = &publicAccess{} }

// PublicAccess answers for each aws_instance of resources. An instance that
// Ec2Lister did not list, such as one Terraform's list resources returned,
// is unknown.
func (p *Provider) PublicAccess(ctx context.Context, resources []harvest.Resource) []exposure.Finding {
	a := p.access
	if a == nil {
		return nil
	}
	// A lister that ran out of time may still be running.
	a.mu.Lock()
	defer a.mu.Unlock()
	var ids []string
	read := false
	for _, r := range resources {
		if r.Address.Type == "aws_instance" {
			ids = append(ids, r.Observed.ID)
			_, ok := a.instances[r.Observed.ID]
			read = read || ok
		}
	}
	if read {
		p.readNetwork(ctx)
	}
	var findings []exposure.Finding
	for _, id := range ids {
		answer := exposure.Unsure(exposure.NotRead)
		if instance, ok := a.instances[id]; ok {
			answer = a.network.access(&instance)
		}
		findings = append(findings, exposure.Finding{Type: "aws_instance", ID: id, Answer: answer})
	}
	return findings
}

// readNetwork lists, once for the region, what no lister of the network did.
// What can't be listed stays unread, which makes the answers that need it
// unknown.
func (p *Provider) readNetwork(ctx context.Context) {
	cfg, err := p.service(ctx).sdkConfig()
	if err != nil {
		logging.Warnf("aws: public access: %v; the instances' access is unknown", err)
		return
	}
	client := ec2.NewFromConfig(cfg)
	n := &p.access.network
	readAll(&n.subnets, "subnets", func() ([]types.Subnet, error) {
		var all []types.Subnet
		for page, err := range pagesOf(ctx, ec2.NewDescribeSubnetsPaginator(client, &ec2.DescribeSubnetsInput{}, stopOnDuplicateToken)) {
			if err != nil {
				return nil, err
			}
			all = append(all, page.Subnets...)
		}
		return all, nil
	})
	readAll(&n.groups, "security groups", func() ([]types.SecurityGroup, error) {
		var all []types.SecurityGroup
		for page, err := range pagesOf(ctx, ec2.NewDescribeSecurityGroupsPaginator(client, &ec2.DescribeSecurityGroupsInput{}, stopOnDuplicateToken)) {
			if err != nil {
				return nil, err
			}
			all = append(all, page.SecurityGroups...)
		}
		return all, nil
	})
	readAll(&n.tables, "route tables", func() ([]types.RouteTable, error) {
		var all []types.RouteTable
		for page, err := range pagesOf(ctx, ec2.NewDescribeRouteTablesPaginator(client, &ec2.DescribeRouteTablesInput{}, stopOnDuplicateToken)) {
			if err != nil {
				return nil, err
			}
			all = append(all, page.RouteTables...)
		}
		return all, nil
	})
	readAll(&n.acls, "network ACLs", func() ([]types.NetworkAcl, error) {
		var all []types.NetworkAcl
		for page, err := range pagesOf(ctx, ec2.NewDescribeNetworkAclsPaginator(client, &ec2.DescribeNetworkAclsInput{}, stopOnDuplicateToken)) {
			if err != nil {
				return nil, err
			}
			all = append(all, page.NetworkAcls...)
		}
		return all, nil
	})
}

// readAll sets to, if it was not read, to what list returns.
func readAll[T any](to *[]T, what string, list func() ([]T, error)) {
	if *to != nil {
		return
	}
	all, err := list()
	if err != nil {
		logging.Warnf("aws: public access: %s: %v; what depends on them is unknown", what, err)
		return
	}
	*to = append(make([]T, 0, len(all)), all...)
}

// access is who can reach instance from anywhere: any of its interfaces,
// over either family.
func (n *awsNetwork) access(instance *types.Instance) exposure.Answer {
	var paths []exposure.Answer
	for i := range instance.NetworkInterfaces {
		nic := &instance.NetworkInterfaces[i]
		for _, family := range []exposure.Family{exposure.IPv4, exposure.IPv6} {
			address := publicIPv4(instance, nic)
			if family == exposure.IPv6 {
				address = publicIPv6(nic)
			}
			subnet := aws.ToString(nic.SubnetId)
			paths = append(paths, exposure.AllOf(address, n.route(subnet, family), n.securityGroups(nic.Groups, family), n.acl(subnet, family)))
		}
	}
	return exposure.AnyOf(paths...)
}

// publicIPv4 says whether nic has a public IPv4 address, automatic or
// Elastic. Without one a running instance has none; any other gets its
// automatic address back when it starts.
func publicIPv4(instance *types.Instance, nic *types.InstanceNetworkInterface) exposure.Answer {
	associations := []*types.InstanceNetworkInterfaceAssociation{nic.Association}
	for _, ip := range nic.PrivateIpAddresses {
		associations = append(associations, ip.Association)
	}
	public := aws.ToString(instance.PublicIpAddress) != "" && (nic.Attachment == nil || aws.ToInt32(nic.Attachment.DeviceIndex) == 0)
	other := false
	for _, a := range associations {
		if a != nil {
			public = public || aws.ToString(a.PublicIp) != ""
			// Wavelength and Outposts addresses route their own way.
			other = other || aws.ToString(a.CarrierIp) != "" || aws.ToString(a.CustomerOwnedIp) != ""
		}
	}
	switch {
	case public:
		return exposure.Open(exposure.AllPorts())
	case other:
		return exposure.Unsure(exposure.UnsupportedRule)
	case instance.State == nil:
		return exposure.Unsure(exposure.NotRead)
	case instance.State.Name == types.InstanceStateNameRunning:
		return exposure.Closed()
	}
	return exposure.Unsure(exposure.Stopped)
}

// publicIPv6 says whether nic has a global IPv6 address, which it keeps
// while stopped.
func publicIPv6(nic *types.InstanceNetworkInterface) exposure.Answer {
	var addresses []string
	for _, a := range nic.Ipv6Addresses {
		addresses = append(addresses, aws.ToString(a.Ipv6Address))
	}
	for _, p := range nic.Ipv6Prefixes {
		prefix, _, _ := strings.Cut(aws.ToString(p.Ipv6Prefix), "/")
		addresses = append(addresses, prefix)
	}
	unread := false
	for _, s := range addresses {
		a, err := netip.ParseAddr(s)
		switch {
		case err != nil:
			unread = true
		case a.IsGlobalUnicast() && !a.IsPrivate():
			return exposure.Open(exposure.AllPorts())
		}
	}
	if unread {
		return exposure.Unsure(exposure.NotRead)
	}
	return exposure.Closed()
}

// route says whether subnet's route table, its own or else its VPC's main
// one, sends the answers to anyone through an internet gateway. Routes for
// half of the internet come before the default one.
func (n *awsNetwork) route(subnet string, family exposure.Family) exposure.Answer {
	table := n.routeTable(subnet)
	if table == nil {
		return exposure.Unsure(exposure.NotRead)
	}
	direct, halved, specific := false, false, false
	for _, r := range table.Routes {
		destination, everywhere := aws.ToString(r.DestinationCidrBlock), "0.0.0.0/0"
		halves := []string{"0.0.0.0/1", "128.0.0.0/1"}
		if family == exposure.IPv6 {
			destination, everywhere = aws.ToString(r.DestinationIpv6CidrBlock), "::/0"
			halves = []string{"::/1", "8000::/1"}
		}
		gateway := aws.ToString(r.GatewayId)
		switch {
		case r.State == types.RouteStateBlackhole:
		case destination == everywhere:
			switch {
			case r.NatGatewayId != nil || r.EgressOnlyInternetGatewayId != nil:
				// Narrower routes may still go to an internet gateway.
				continue
			case strings.HasPrefix(gateway, "igw-"):
				direct = true
				continue
			}
			// A firewall endpoint, an instance, an interface, a transit
			// gateway or another way out.
			return exposure.Unsure(exposure.InspectionRoute)
		case strings.HasPrefix(gateway, "igw-"):
			prefix, err := netip.ParsePrefix(destination)
			specific = specific || r.DestinationPrefixListId != nil || err == nil && !prefix.Addr().IsPrivate()
		case slices.Contains(halves, destination):
			halved = true
		}
	}
	switch {
	case halved:
		return exposure.Unsure(exposure.InspectionRoute)
	case direct:
		return exposure.Open(exposure.AllPorts())
	case specific:
		return exposure.Unsure(exposure.InspectionRoute)
	}
	return exposure.Closed()
}

// routeTable returns the route table of subnet, nil when it is not known.
func (n *awsNetwork) routeTable(subnet string) *types.RouteTable {
	i := slices.IndexFunc(n.subnets, func(s types.Subnet) bool { return aws.ToString(s.SubnetId) == subnet })
	if subnet == "" || i < 0 {
		return nil
	}
	vpc := aws.ToString(n.subnets[i].VpcId)
	var main *types.RouteTable
	for i := range n.tables {
		t := &n.tables[i]
		for _, a := range t.Associations {
			switch {
			case aws.ToString(a.SubnetId) == subnet:
				return t
			case aws.ToBool(a.Main) && vpc != "" && aws.ToString(t.VpcId) == vpc:
				main = t
			}
		}
	}
	return main
}

// securityGroups is what the rules of an interface's groups let in from
// anywhere; rules only allow, so they add up.
func (n *awsNetwork) securityGroups(of []types.GroupIdentifier, family exposure.Family) exposure.Answer {
	if len(of) == 0 {
		return exposure.Unsure(exposure.NotRead)
	}
	var rules exposure.Rules
	for _, id := range of {
		i := slices.IndexFunc(n.groups, func(g types.SecurityGroup) bool { return aws.ToString(g.GroupId) == aws.ToString(id.GroupId) })
		if i < 0 {
			rules.MaybeAllow(exposure.AllPorts(), exposure.NotRead)
			continue
		}
		for _, permission := range n.groups[i].IpPermissions {
			ports := rulePorts(aws.ToString(permission.IpProtocol), permission.FromPort, permission.ToPort)
			var sources []string
			if family == exposure.IPv4 {
				for _, r := range permission.IpRanges {
					sources = append(sources, aws.ToString(r.CidrIp))
				}
			} else {
				for _, r := range permission.Ipv6Ranges {
					sources = append(sources, aws.ToString(r.CidrIpv6))
				}
			}
			for _, source := range sources {
				switch exposure.SourceOf(source, family) {
				case exposure.Everyone:
					rules.Allow(ports)
				case exposure.Unclear:
					rules.MaybeAllow(ports, exposure.UnsupportedRule)
				case exposure.Narrow:
				}
			}
			// A customer's prefix list may hold any range, and isn't read.
			if len(permission.PrefixListIds) > 0 {
				rules.MaybeAllow(ports, exposure.PrefixList)
			}
		}
	}
	return rules.Answer()
}

// acl is what the network ACL of subnet lets in from anywhere: its entries
// are read lowest rule number first, and what none allows is denied.
func (n *awsNetwork) acl(subnet string, family exposure.Family) exposure.Answer {
	i := slices.IndexFunc(n.acls, func(a types.NetworkAcl) bool {
		return slices.ContainsFunc(a.Associations, func(s types.NetworkAclAssociation) bool { return aws.ToString(s.SubnetId) == subnet })
	})
	if subnet == "" || i < 0 {
		return exposure.Unsure(exposure.NotRead)
	}
	entries := slices.Clone(n.acls[i].Entries)
	slices.SortStableFunc(entries, func(a, b types.NetworkAclEntry) int {
		return cmp.Compare(aws.ToInt32(a.RuleNumber), aws.ToInt32(b.RuleNumber))
	})
	var rules exposure.Rules
	for _, e := range entries {
		source := aws.ToString(e.CidrBlock)
		if family == exposure.IPv6 {
			source = aws.ToString(e.Ipv6CidrBlock)
		}
		if aws.ToBool(e.Egress) || source == "" {
			continue
		}
		var from, to *int32
		if e.PortRange != nil {
			from, to = e.PortRange.From, e.PortRange.To
		}
		ports := rulePorts(aws.ToString(e.Protocol), from, to)
		covers := exposure.SourceOf(source, family)
		switch {
		case e.RuleAction == types.RuleActionDeny:
			// A narrower deny keeps only some out.
			if covers == exposure.Everyone {
				rules.Deny(ports)
			}
		case covers == exposure.Everyone:
			rules.Allow(ports)
		case covers == exposure.Unclear:
			rules.MaybeAllow(ports, exposure.UnsupportedRule)
		}
	}
	return rules.Answer()
}

// rulePorts are the ports a rule of protocol, a name or a number, covers,
// none for a protocol without ports; -1 and every protocol cover them all.
func rulePorts(protocol string, from, to *int32) exposure.Ports {
	var p exposure.Protocol
	switch strings.ToLower(protocol) {
	case "-1":
		return exposure.AllPorts()
	case "tcp", "6":
		p = exposure.TCP
	case "udp", "17":
		p = exposure.UDP
	default:
		return exposure.Ports{}
	}
	if from == nil {
		return exposure.PortRange(p, -1, -1)
	}
	if to == nil {
		to = from
	}
	return exposure.PortRange(p, int(*from), int(*to))
}
