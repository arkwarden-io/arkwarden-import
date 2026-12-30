// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// world is an instance with the network around it.
type world struct {
	instance types.Instance
	network  awsNetwork
}

// openWorld is a running instance with a public IPv4 address in a subnet
// that routes to an internet gateway, open on SSH to everyone.
func openWorld() world {
	return world{
		instance: types.Instance{
			InstanceId: aws.String("i-1"),
			State:      &types.InstanceState{Name: types.InstanceStateNameRunning},
			NetworkInterfaces: []types.InstanceNetworkInterface{{
				SubnetId:    aws.String("subnet-1"),
				Groups:      []types.GroupIdentifier{{GroupId: aws.String("sg-1")}},
				Association: &types.InstanceNetworkInterfaceAssociation{PublicIp: aws.String("203.0.113.7")},
			}},
		},
		network: awsNetwork{
			subnets: []types.Subnet{{SubnetId: aws.String("subnet-1"), VpcId: aws.String("vpc-1")}},
			groups:  []types.SecurityGroup{{GroupId: aws.String("sg-1"), IpPermissions: []types.IpPermission{tcpFrom(22, "0.0.0.0/0")}}},
			tables: []types.RouteTable{{
				VpcId:        aws.String("vpc-1"),
				Associations: []types.RouteTableAssociation{{Main: aws.Bool(true)}},
				Routes:       []types.Route{{DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: aws.String("igw-1")}},
			}},
			acls: []types.NetworkAcl{{
				Associations: []types.NetworkAclAssociation{{SubnetId: aws.String("subnet-1")}},
				Entries: []types.NetworkAclEntry{
					aclEntry(100, types.RuleActionAllow, "-1", "0.0.0.0/0", nil),
					aclEntry(32767, types.RuleActionDeny, "-1", "0.0.0.0/0", nil),
				},
			}},
		},
	}
}

func tcpFrom(port int32, cidr string) types.IpPermission {
	return types.IpPermission{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(port), ToPort: aws.Int32(port), IpRanges: []types.IpRange{{CidrIp: aws.String(cidr)}}}
}

func aclEntry(rule int32, action types.RuleAction, protocol, cidr string, ports *types.PortRange) types.NetworkAclEntry {
	e := types.NetworkAclEntry{RuleNumber: aws.Int32(rule), RuleAction: action, Protocol: aws.String(protocol), Egress: aws.Bool(false), PortRange: ports}
	if strings.Contains(cidr, ":") {
		e.Ipv6CidrBlock = aws.String(cidr)
	} else {
		e.CidrBlock = aws.String(cidr)
	}
	return e
}

func (w *world) nic() *types.InstanceNetworkInterface { return &w.instance.NetworkInterfaces[0] }
func (w *world) route() *types.Route                  { return &w.network.tables[0].Routes[0] }

// halves adds to for each IPv4 half of the internet.
func (w *world) halves(to types.Route) {
	for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
		to.DestinationCidrBlock = aws.String(half)
		w.network.tables[0].Routes = append(w.network.tables[0].Routes, to)
	}
}

// onlyIPv6 gives the instance a global IPv6 address and no IPv4 one, with
// the route, rule and ACL entry that open it.
func (w *world) onlyIPv6() {
	w.nic().Association = nil
	w.nic().Ipv6Addresses = []types.InstanceIpv6Address{{Ipv6Address: aws.String("2001:db8::7")}}
	w.network.tables[0].Routes = append(w.network.tables[0].Routes, types.Route{DestinationIpv6CidrBlock: aws.String("::/0"), GatewayId: aws.String("igw-1")})
	w.network.groups[0].IpPermissions = []types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(443), ToPort: aws.Int32(443), Ipv6Ranges: []types.Ipv6Range{{CidrIpv6: aws.String("::/0")}}}}
	w.network.acls[0].Entries = append(w.network.acls[0].Entries, aclEntry(101, types.RuleActionAllow, "-1", "::/0", nil))
}

func (w *world) stopped() {
	w.instance.State.Name = types.InstanceStateNameStopped
	w.nic().Association = nil
}

// ssh22 is the port openWorld opens.
var ssh22 = []string{"tcp/22"}

func TestPublicAccessOfAnInstance(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		edit  func(w *world)
		want  exposure.Verdict
		why   exposure.Reason
		ports []string
	}{
		{"open", func(*world) {}, exposure.Yes, "", ssh22},
		{"no public address", func(w *world) { w.nic().Association = nil }, exposure.No, "", nil},
		{"no public address, nothing else read", func(w *world) { w.nic().Association = nil; w.network = awsNetwork{} }, exposure.No, "", nil},
		{"an address of a secondary private address", func(w *world) {
			w.nic().PrivateIpAddresses = []types.InstancePrivateIpAddress{{Association: w.nic().Association}}
			w.nic().Association = nil
		}, exposure.Yes, "", ssh22},
		{"an address on the second interface only", func(w *world) {
			second := *w.nic()
			w.nic().Association = nil
			w.instance.NetworkInterfaces = append(w.instance.NetworkInterfaces, second)
		}, exposure.Yes, "", ssh22},
		{"no interfaces", func(w *world) { w.instance.NetworkInterfaces = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"carrier address", func(w *world) {
			w.nic().Association = &types.InstanceNetworkInterfaceAssociation{CarrierIp: aws.String("203.0.113.8")}
		}, exposure.Unknown, exposure.UnsupportedRule, nil},

		{"stopped without an address", (*world).stopped, exposure.Unknown, exposure.Stopped, nil},
		{"stopped with an Elastic IP", func(w *world) { w.instance.State.Name = types.InstanceStateNameStopped }, exposure.Yes, "", ssh22},
		{"stopped in a private subnet", func(w *world) { w.stopped(); w.route().GatewayId, w.route().NatGatewayId = nil, aws.String("nat-1") }, exposure.No, "", nil},
		{"stopped behind closed groups", func(w *world) { w.stopped(); w.network.groups[0].IpPermissions = nil }, exposure.No, "", nil},
		{"pending", func(w *world) { w.stopped(); w.instance.State.Name = types.InstanceStateNamePending }, exposure.Unknown, exposure.Stopped, nil},
		{"no state", func(w *world) { w.stopped(); w.instance.State = nil }, exposure.Unknown, exposure.NotRead, nil},

		{"default route to NAT", func(w *world) { w.route().GatewayId, w.route().NatGatewayId = nil, aws.String("nat-1") }, exposure.No, "", nil},
		{"default route to NAT, both halves of the internet to the gateway", func(w *world) {
			w.route().GatewayId, w.route().NatGatewayId = nil, aws.String("nat-1")
			for _, half := range []string{"0.0.0.0/1", "128.0.0.0/1"} {
				w.network.tables[0].Routes = append(w.network.tables[0].Routes, types.Route{DestinationCidrBlock: aws.String(half), GatewayId: aws.String("igw-1")})
			}
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to NAT, both halves of the internet to an interface", func(w *world) {
			w.route().GatewayId, w.route().NatGatewayId = nil, aws.String("nat-1")
			w.halves(types.Route{NetworkInterfaceId: aws.String("eni-9")})
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"no default route, both halves of the internet to a firewall endpoint", func(w *world) {
			w.network.tables[0].Routes = nil
			w.halves(types.Route{GatewayId: aws.String("vpce-9")})
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to the gateway, both halves of the internet to an interface", func(w *world) {
			w.halves(types.Route{NetworkInterfaceId: aws.String("eni-9")})
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"both halves of the internet blackholed", func(w *world) {
			w.halves(types.Route{NetworkInterfaceId: aws.String("eni-9"), State: types.RouteStateBlackhole})
		}, exposure.Yes, "", ssh22},
		{"IPv6 halves to an interface", func(w *world) {
			w.onlyIPv6()
			for _, half := range []string{"::/1", "8000::/1"} {
				w.network.tables[0].Routes = append(w.network.tables[0].Routes, types.Route{DestinationIpv6CidrBlock: aws.String(half), NetworkInterfaceId: aws.String("eni-9")})
			}
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route blackholed", func(w *world) { w.route().State = types.RouteStateBlackhole }, exposure.No, "", nil},
		{"no default route", func(w *world) { w.network.tables[0].Routes = nil }, exposure.No, "", nil},
		{"default route to an instance", func(w *world) { w.route().GatewayId, w.route().InstanceId = nil, aws.String("i-9") }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to an interface", func(w *world) { w.route().GatewayId, w.route().NetworkInterfaceId = nil, aws.String("eni-9") }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to a transit gateway", func(w *world) { w.route().GatewayId, w.route().TransitGatewayId = nil, aws.String("tgw-9") }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to a firewall endpoint", func(w *world) { w.route().GatewayId = aws.String("vpce-9") }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"only a public route to the gateway", func(w *world) { w.route().DestinationCidrBlock = aws.String("198.51.100.0/24") }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"only a private route to the gateway", func(w *world) { w.route().DestinationCidrBlock = aws.String("10.0.0.0/8") }, exposure.No, "", nil},
		{"a prefix list route to the gateway", func(w *world) {
			w.route().DestinationCidrBlock, w.route().DestinationPrefixListId = nil, aws.String("pl-1")
		}, exposure.Unknown, exposure.InspectionRoute, nil},
		{"the subnet's own table wins", func(w *world) {
			w.network.tables = append(w.network.tables, types.RouteTable{VpcId: aws.String("vpc-1"), Associations: []types.RouteTableAssociation{{SubnetId: aws.String("subnet-1")}}})
		}, exposure.No, "", nil},

		{"subnet not listed", func(w *world) { w.network.subnets = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"route tables not listed", func(w *world) { w.network.tables = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"network ACLs not listed", func(w *world) { w.network.acls = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"groups not listed", func(w *world) { w.network.groups = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"no groups on the interface", func(w *world) { w.nic().Groups = nil }, exposure.Unknown, exposure.NotRead, nil},
		{"one of two groups not listed, the other open", func(w *world) {
			w.nic().Groups = append(w.nic().Groups, types.GroupIdentifier{GroupId: aws.String("sg-2")})
		}, exposure.Yes, "", ssh22},

		{"narrow source", func(w *world) {
			w.network.groups[0].IpPermissions = []types.IpPermission{tcpFrom(22, "198.51.100.0/24")}
		}, exposure.No, "", nil},
		{"wide source", func(w *world) { w.network.groups[0].IpPermissions = []types.IpPermission{tcpFrom(22, "0.0.0.0/1")} }, exposure.Unknown, exposure.UnsupportedRule, nil},
		{"prefix list source", func(w *world) {
			w.network.groups[0].IpPermissions = []types.IpPermission{{IpProtocol: aws.String("tcp"), FromPort: aws.Int32(22), ToPort: aws.Int32(22), PrefixListIds: []types.PrefixListId{{PrefixListId: aws.String("pl-1")}}}}
		}, exposure.Unknown, exposure.PrefixList, nil},
		{"group source", func(w *world) {
			w.network.groups[0].IpPermissions = []types.IpPermission{{IpProtocol: aws.String("-1"), UserIdGroupPairs: []types.UserIdGroupPair{{GroupId: aws.String("sg-1")}}}}
		}, exposure.No, "", nil},
		{"ICMP only", func(w *world) {
			w.network.groups[0].IpPermissions = []types.IpPermission{{IpProtocol: aws.String("icmp"), FromPort: aws.Int32(-1), ToPort: aws.Int32(-1), IpRanges: []types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}}}}
		}, exposure.No, "", nil},
		{"all protocols", func(w *world) {
			w.network.groups[0].IpPermissions = []types.IpPermission{{IpProtocol: aws.String("-1"), IpRanges: []types.IpRange{{CidrIp: aws.String("0.0.0.0/0")}}}}
		}, exposure.Yes, "", []string{"all"}},
		{"two groups add up", func(w *world) {
			w.nic().Groups = append(w.nic().Groups, types.GroupIdentifier{GroupId: aws.String("sg-2")})
			udp := tcpFrom(53, "0.0.0.0/0")
			udp.IpProtocol = aws.String("udp")
			w.network.groups = append(w.network.groups, types.SecurityGroup{GroupId: aws.String("sg-2"), IpPermissions: []types.IpPermission{udp}})
		}, exposure.Yes, "", []string{"tcp/22", "udp/53"}},

		{"ACL denies first", func(w *world) {
			w.network.acls[0].Entries = append(w.network.acls[0].Entries, aclEntry(90, types.RuleActionDeny, "6", "0.0.0.0/0", &types.PortRange{From: aws.Int32(22), To: aws.Int32(22)}))
		}, exposure.No, "", nil},
		{"ACL denies after", func(w *world) {
			w.network.acls[0].Entries = append(w.network.acls[0].Entries, aclEntry(110, types.RuleActionDeny, "-1", "0.0.0.0/0", nil))
		}, exposure.Yes, "", ssh22},
		{"ACL denies some only", func(w *world) {
			w.network.acls[0].Entries = append(w.network.acls[0].Entries, aclEntry(90, types.RuleActionDeny, "-1", "198.51.100.0/24", nil))
		}, exposure.Yes, "", ssh22},
		{"ACL allows another port", func(w *world) {
			w.network.acls[0].Entries[0] = aclEntry(100, types.RuleActionAllow, "6", "0.0.0.0/0", &types.PortRange{From: aws.Int32(443), To: aws.Int32(443)})
		}, exposure.No, "", nil},
		{"ACL with its default deny alone", func(w *world) { w.network.acls[0].Entries = w.network.acls[0].Entries[1:] }, exposure.No, "", nil},
		{"ACL egress entries don't count", func(w *world) { w.network.acls[0].Entries[0].Egress = aws.Bool(true) }, exposure.No, "", nil},

		{"IPv6", (*world).onlyIPv6, exposure.Yes, "", []string{"tcp/443"}},
		{"IPv6, stopped", func(w *world) {
			w.onlyIPv6()
			w.instance.State.Name = types.InstanceStateNameStopped
			w.route().NatGatewayId, w.route().GatewayId = aws.String("nat-1"), nil
		}, exposure.Yes, "", []string{"tcp/443"}},
		{"IPv6 through an egress-only gateway", func(w *world) {
			w.onlyIPv6()
			r := &w.network.tables[0].Routes[1]
			r.GatewayId, r.EgressOnlyInternetGatewayId = nil, aws.String("eigw-1")
		}, exposure.No, "", nil},
		{"IPv6 with IPv4 rules only", func(w *world) {
			w.onlyIPv6()
			w.network.groups[0].IpPermissions = []types.IpPermission{tcpFrom(22, "0.0.0.0/0")}
		}, exposure.No, "", nil},
		{"private IPv6 address", func(w *world) {
			w.onlyIPv6()
			w.nic().Ipv6Addresses[0].Ipv6Address = aws.String("fd00::7")
		}, exposure.No, "", nil},
		{"both families", func(w *world) {
			ports := w.network.groups[0].IpPermissions
			public := w.nic().Association
			w.onlyIPv6()
			w.nic().Association = public
			w.network.groups[0].IpPermissions = append(w.network.groups[0].IpPermissions, ports...)
		}, exposure.Yes, "", []string{"tcp/22", "tcp/443"}},
	} {
		w := openWorld()
		c.edit(&w)
		a := w.network.access(&w.instance)
		if a.Verdict() != c.want || a.Why() != c.why || !slices.Equal(a.Ports().Strings(), c.ports) {
			t.Errorf("%s: %v %q %q, want %v %q %q", c.name, a.Verdict(), a.Why(), a.Ports().Strings(), c.want, c.why, c.ports)
		}
	}
}

// Taking away any one thing the evaluation reads never turns yes or unknown
// into no. A listing is taken away whole: without one of its route tables,
// a subnet reads as using the main one.
func TestPublicAccessMissingInputNeverProvesNo(t *testing.T) {
	t.Parallel()
	removals := map[string]func(w *world){
		"state":      func(w *world) { w.instance.State = nil },
		"interfaces": func(w *world) { w.instance.NetworkInterfaces = nil },
		"subnet ID": func(w *world) {
			for i := range w.instance.NetworkInterfaces {
				w.instance.NetworkInterfaces[i].SubnetId = nil
			}
		},
		"groups of the NIC": func(w *world) {
			for i := range w.instance.NetworkInterfaces {
				w.instance.NetworkInterfaces[i].Groups = nil
			}
		},
		"subnets":    func(w *world) { w.network.subnets = nil },
		"the subnet": func(w *world) { w.network.subnets = []types.Subnet{} },
		"the subnet's VPC": func(w *world) {
			for i := range w.network.subnets {
				w.network.subnets[i].VpcId = nil
			}
		},
		"route tables":       func(w *world) { w.network.tables = nil },
		"network ACLs":       func(w *world) { w.network.acls = nil },
		"the subnet's ACL":   func(w *world) { w.network.acls = []types.NetworkAcl{} },
		"security groups":    func(w *world) { w.network.groups = nil },
		"the security group": func(w *world) { w.network.groups = []types.SecurityGroup{} },
	}
	worlds := map[string]func(w *world){
		"open":    func(*world) {},
		"IPv6":    (*world).onlyIPv6,
		"stopped": (*world).stopped,
		"prefix list": func(w *world) {
			w.network.groups[0].IpPermissions[0].IpRanges = nil
			w.network.groups[0].IpPermissions[0].PrefixListIds = []types.PrefixListId{{}}
		},
	}
	for base, shape := range worlds {
		for first := range maps.Keys(removals) {
			for second := range maps.Keys(removals) {
				w := openWorld()
				shape(&w)
				if w.network.access(&w.instance).Verdict() == exposure.No {
					t.Fatalf("%s is closed to begin with", base)
				}
				removals[first](&w)
				removals[second](&w)
				if w.network.access(&w.instance).Verdict() == exposure.No {
					t.Errorf("%s without %s and %s: no", base, first, second)
				}
			}
		}
	}
}

// publicAccessAPI answers the calls of the check with openWorld, and keeps
// the operations called.
type publicAccessAPI struct {
	mu    sync.Mutex
	calls []string
	// fail are operations answered with an error.
	fail []string
}

func (f *publicAccessAPI) handle(call apiCall) string {
	f.mu.Lock()
	f.calls = append(f.calls, call.Op)
	f.mu.Unlock()
	if slices.Contains(f.fail, call.Op) {
		return recordEC2Error()
	}
	switch call.Op {
	case "DescribeInstances":
		return recordEC2(call.Op, `<reservationSet><item><instancesSet><item><instanceId>i-1</instanceId>
			<instanceState><name>running</name></instanceState><ipAddress>203.0.113.7</ipAddress>
			<networkInterfaceSet><item><subnetId>subnet-1</subnetId><groupSet><item><groupId>sg-1</groupId></item></groupSet>
			<association><publicIp>203.0.113.7</publicIp></association></item></networkInterfaceSet></item></instancesSet></item></reservationSet>`)
	case "DescribeSecurityGroups":
		return recordEC2(call.Op, `<securityGroupInfo><item><groupId>sg-1</groupId><groupName>web</groupName><vpcId>vpc-1</vpcId><ipPermissions><item>
			<ipProtocol>tcp</ipProtocol><fromPort>22</fromPort><toPort>22</toPort><ipRanges><item><cidrIp>0.0.0.0/0</cidrIp></item></ipRanges></item></ipPermissions></item></securityGroupInfo>`)
	case "DescribeSecurityGroupRules":
		return recordEC2(call.Op, `<securityGroupRuleSet/>`)
	case "DescribeSubnets":
		return recordEC2(call.Op, `<subnetSet><item><subnetId>subnet-1</subnetId><vpcId>vpc-1</vpcId></item></subnetSet>`)
	case "DescribeRouteTables":
		return recordEC2(call.Op, `<routeTableSet><item><routeTableId>rtb-1</routeTableId><vpcId>vpc-1</vpcId>
			<routeSet><item><destinationCidrBlock>0.0.0.0/0</destinationCidrBlock><gatewayId>igw-1</gatewayId><state>active</state></item></routeSet>
			<associationSet><item><routeTableAssociationId>rtbassoc-1</routeTableAssociationId><main>true</main></item></associationSet></item></routeTableSet>`)
	case "DescribeNetworkAcls":
		return recordEC2(call.Op, `<networkAclSet><item><networkAclId>acl-1</networkAclId><vpcId>vpc-1</vpcId>
			<entrySet><item><ruleNumber>100</ruleNumber><protocol>-1</protocol><ruleAction>allow</ruleAction><egress>false</egress><cidrBlock>0.0.0.0/0</cidrBlock></item></entrySet>
			<associationSet><item><subnetId>subnet-1</subnetId></item></associationSet></item></networkAclSet>`)
	}
	return recordEC2Error()
}

// listPublic lists services, checking public access or not, and returns
// the findings and the operations called.
func listPublic(t *testing.T, on bool, fail []string, services ...string) ([]exposure.Finding, []string) {
	t.Helper()
	api := &publicAccessAPI{fail: fail}
	ctx := useFakeAPI(t, api.handle)
	p := &Provider{}
	if err := p.Init(ctx, Settings{Region: "eu-west-2"}); err != nil {
		t.Fatal(err)
	}
	if on {
		p.CheckPublicAccess()
	}
	var resources []harvest.Resource
	for _, name := range services {
		lister, err := p.Lister(name)
		if err != nil {
			t.Fatal(err)
		}
		listed, err := lister.List(context.WithoutCancel(ctx), harvest.Settings{Service: name, Provider: "aws"})
		if err != nil && !slices.Contains(fail, "DescribeInstances") && len(fail) == 0 {
			t.Fatal(err)
		}
		resources = append(resources, listed...)
	}
	findings := p.PublicAccess(ctx, resources)
	slices.Sort(api.calls)
	return findings, api.calls
}

var networkServices = []string{"ec2_instance", "sg", "subnet", "route_table", "nacl"}

func TestPublicAccessCalls(t *testing.T) {
	t.Parallel()
	_, off := listPublic(t, false, nil, networkServices...)
	findings, on := listPublic(t, true, nil, networkServices...)
	if !slices.Equal(off, on) {
		t.Errorf("with every service listed, the check calls %q, without it %q", on, off)
	}
	wantYes := func(findings []exposure.Finding) {
		t.Helper()
		if len(findings) != 1 || findings[0].ID != "i-1" || findings[0].Type != "aws_instance" || findings[0].Answer.Verdict() != exposure.Yes {
			t.Errorf("findings %+v", findings)
		}
	}
	wantYes(findings)

	_, alone := listPublic(t, false, nil, "ec2_instance")
	findings, checked := listPublic(t, true, nil, "ec2_instance")
	wantYes(findings)
	want := append(slices.Clone(alone), "DescribeNetworkAcls", "DescribeRouteTables", "DescribeSecurityGroups", "DescribeSubnets")
	slices.Sort(want)
	if !slices.Equal(checked, want) {
		t.Errorf("instances alone call %q, want %q", checked, want)
	}

	// Without instances there is nothing to read the network for.
	findings, calls := listPublic(t, true, nil, "subnet")
	if len(findings) != 0 || !slices.Equal(calls, []string{"DescribeSubnets"}) {
		t.Errorf("no instances: %+v, %q", findings, calls)
	}
}

func TestPublicAccessNetworkThatCantBeRead(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"DescribeSecurityGroups", "DescribeSubnets", "DescribeRouteTables", "DescribeNetworkAcls"} {
		findings, _ := listPublic(t, true, []string{op}, "ec2_instance")
		if len(findings) != 1 || findings[0].Answer.Verdict() != exposure.Unknown || findings[0].Answer.Why() != exposure.NotRead {
			t.Errorf("%s fails: %+v", op, findings)
		}
	}
}

func TestPublicAccessOfAnInstanceTheListerDidNotList(t *testing.T) {
	t.Parallel()
	p := &Provider{}
	ctx := useFakeAPI(t, func(call apiCall) string { return recordUnexpected(t, call) })
	if err := p.Init(ctx, Settings{Region: "eu-west-2"}); err != nil {
		t.Fatal(err)
	}
	p.CheckPublicAccess()
	findings := p.PublicAccess(ctx, []harvest.Resource{harvest.RecordBare("i-9", "i-9", "aws_instance", "aws")})
	if len(findings) != 1 || findings[0].Answer.Verdict() != exposure.Unknown {
		t.Errorf("findings %+v", findings)
	}
}

// Neither the file nor the log may hold an address or a rule.
func TestPublicAccessKeepsNoAddress(t *testing.T) {
	findings, _ := listPublic(t, true, nil, "ec2_instance")
	file := exposure.File{Version: exposure.Version}
	for _, f := range findings {
		file.Records = append(file.Records, exposure.NewRecord(f.Type, f.ID, f.Answer))
	}
	content, err := file.Encode()
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"203.0.113", "0.0.0.0", "sg-1", "igw-1", "acl-1"} {
		if strings.Contains(string(content), secret) {
			t.Errorf("the file holds %s:\n%s", secret, content)
		}
	}
}
