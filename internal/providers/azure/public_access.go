// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resourcegraph/armresourcegraph"
	"github.com/magodo/azlist/azlist"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// The public access check of virtual machines. A machine is open to
// everyone when one of its network interfaces has a public IP address and
// the network security groups of the subnet and of the interface both let
// everyone in; with neither, a Basic address is open and a Standard one
// closed. It reads the rows resource_graph is answered with, and asks
// Resource Graph for one thing more, only when a machine has a public
// address: the virtual networks that Azure Virtual Network Manager's
// security admin rules apply to. Those rules come before the groups' and
// the rows don't hold them, so a machine of such a network is unknown.
//
// A machine whose address is in a load balancer's pool is found in the
// load balancers' rows, so one outside --resource-group is not seen.
//
// Routes that a gateway learns over BGP are not in the listing, and are not
// read.

// checkedMachineTypes are the azurerm types the check answers for.
var checkedMachineTypes = []string{"azurerm_linux_virtual_machine", "azurerm_virtual_machine", "azurerm_windows_virtual_machine"}

// publicAccess keeps what resource_graph read for the check. A nil one, as
// when the check is off, keeps nothing.
type publicAccess struct {
	mu sync.Mutex
	// rows are the listed rows, by lower-case ID, as Azure keeps no one
	// case of an ID.
	rows map[string]map[string]interface{}
}

func (a *publicAccess) saw(listed []azlist.AzureResource) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rows == nil {
		a.rows = map[string]map[string]interface{}{}
	}
	for _, r := range listed {
		a.rows[strings.ToLower(r.Id.String())] = r.Properties
	}
}

// CheckPublicAccess makes the services listed from now on keep what the
// check reads (see harvest.ProviderWithPublicAccess).
func (p *Provider) CheckPublicAccess() { p.access = &publicAccess{} }

// PublicAccess answers for each virtual machine of resources. A machine
// that resource_graph did not list, such as one Terraform's list resources
// returned, is unknown.
func (p *Provider) PublicAccess(ctx context.Context, resources []harvest.Resource) []exposure.Finding {
	a := p.access
	if a == nil {
		return nil
	}
	// A lister that ran out of time may still be running.
	a.mu.Lock()
	defer a.mu.Unlock()
	var machines []harvest.Resource
	n := azureNetwork{rows: a.rows}
	addressed := false
	for _, r := range resources {
		if slices.Contains(checkedMachineTypes, r.Address.Type) {
			machines = append(machines, r)
			addressed = addressed || n.hasPublicAddress(r.Observed.ID)
		}
	}
	if addressed {
		admin, err := p.adminRuleNetworks(ctx)
		if err != nil {
			logging.Warnf("azurerm: public access: security admin rules: %v; the machines with a public address are unknown", err)
		}
		n.admin, n.adminRead = admin, err == nil
	}
	var findings []exposure.Finding
	for _, r := range machines {
		findings = append(findings, exposure.Finding{Type: r.Address.Type, ID: r.Observed.ID, Answer: n.access(r.Observed.ID)})
	}
	return findings
}

// adminRulesMarker is what follows a virtual network's ID in the ID of its
// effective security admin rules.
const adminRulesMarker = "/providers/microsoft.network/effectivesecurityadminrules/"

// adminRuleNetworks returns the virtual networks of the subscription, by
// lower-case ID, that security admin rules apply to.
func (p *Provider) adminRuleNetworks(ctx context.Context) (map[string]bool, error) {
	if !subscriptionIDPattern.MatchString(p.subscriptionID) {
		return nil, fmt.Errorf("subscription ID %q isn't a GUID", p.subscriptionID)
	}
	options := arm.ClientOptions{}
	if p.clientOptions != nil {
		options = *p.clientOptions
	}
	rows, err := graphQuery(ctx, p.credential, &options, armresourcegraph.QueryRequest{
		Query: to.Ptr("networkresources | where type =~ 'microsoft.network/effectivesecurityadminrules' and subscriptionId =~ '" +
			p.subscriptionID + "' | project id, properties | order by id asc"),
		Subscriptions: []*string{to.Ptr(p.subscriptionID)},
	})
	if err != nil {
		return nil, err
	}
	networks := map[string]bool{}
	for _, row := range rows {
		id, _ := row["id"].(string)
		vnet, _, found := strings.Cut(strings.ToLower(id), adminRulesMarker)
		if !found {
			return nil, fmt.Errorf("a row has an ID that isn't understood")
		}
		properties, _ := row["properties"].(map[string]interface{})
		// Only an empty list of configurations says there are no rules.
		// Both spellings occur.
		configurations, ok := properties["effectiveSecurityAdminConfigurations"].([]interface{})
		if !ok {
			configurations, ok = properties["EffectiveSecurityAdminConfigurations"].([]interface{})
		}
		if !ok || len(configurations) > 0 {
			networks[vnet] = true
		}
	}
	return networks, nil
}

// What the check reads of the rows. A nil list or pointer was not there.
type (
	azureReference struct {
		ID string `json:"id"`
	}
	machineProperties struct {
		NetworkProfile struct {
			NetworkInterfaces []azureReference `json:"networkInterfaces"`
		} `json:"networkProfile"`
	}
	interfaceProperties struct {
		NetworkSecurityGroup *azureReference   `json:"networkSecurityGroup"`
		IPConfigurations     []ipConfiguration `json:"ipConfigurations"`
	}
	ipConfiguration struct {
		Properties *struct {
			PrivateIPAddress                string           `json:"privateIPAddress"`
			PrivateIPAddressVersion         string           `json:"privateIPAddressVersion"`
			PublicIPAddress                 *azureReference  `json:"publicIPAddress"`
			Subnet                          *azureReference  `json:"subnet"`
			GatewayLoadBalancer             *azureReference  `json:"gatewayLoadBalancer"`
			ApplicationSecurityGroups       []azureReference `json:"applicationSecurityGroups"`
			LoadBalancerBackendAddressPools []azureReference `json:"loadBalancerBackendAddressPools"`
			LoadBalancerInboundNatRules     []azureReference `json:"loadBalancerInboundNatRules"`
		} `json:"properties"`
	}
	publicIPProperties struct {
		IPAddress      string `json:"ipAddress"`
		AllocationType string `json:"publicIPAllocationMethod"`
		AddressVersion string `json:"publicIPAddressVersion"`
	}
	loadBalancerProperties struct {
		BackendAddressPools []struct {
			Properties *struct {
				VirtualNetwork *azureReference `json:"virtualNetwork"`
				Addresses      []struct {
					Properties *struct {
						IPAddress      string          `json:"ipAddress"`
						VirtualNetwork *azureReference `json:"virtualNetwork"`
						Subnet         *azureReference `json:"subnet"`
					} `json:"properties"`
				} `json:"loadBalancerBackendAddresses"`
			} `json:"properties"`
		} `json:"backendAddressPools"`
	}
	virtualNetworkProperties struct {
		Subnets []struct {
			ID         string `json:"id"`
			Properties *struct {
				NetworkSecurityGroup *azureReference `json:"networkSecurityGroup"`
				RouteTable           *azureReference `json:"routeTable"`
			} `json:"properties"`
		} `json:"subnets"`
	}
	routeTableProperties struct {
		Routes []struct {
			Properties *struct {
				AddressPrefix string `json:"addressPrefix"`
				NextHopType   string `json:"nextHopType"`
			} `json:"properties"`
		} `json:"routes"`
	}
	securityGroupProperties struct {
		SecurityRules        []securityRule `json:"securityRules"`
		DefaultSecurityRules []securityRule `json:"defaultSecurityRules"`
	}
	securityRule struct {
		Properties *securityRuleProperties `json:"properties"`
	}
	securityRuleProperties struct {
		Priority                             *int             `json:"priority"`
		Direction                            string           `json:"direction"`
		Access                               string           `json:"access"`
		Protocol                             string           `json:"protocol"`
		SourceAddressPrefix                  string           `json:"sourceAddressPrefix"`
		SourceAddressPrefixes                []string         `json:"sourceAddressPrefixes"`
		SourceApplicationSecurityGroups      []azureReference `json:"sourceApplicationSecurityGroups"`
		SourcePortRange                      string           `json:"sourcePortRange"`
		SourcePortRanges                     []string         `json:"sourcePortRanges"`
		DestinationAddressPrefix             string           `json:"destinationAddressPrefix"`
		DestinationAddressPrefixes           []string         `json:"destinationAddressPrefixes"`
		DestinationApplicationSecurityGroups []azureReference `json:"destinationApplicationSecurityGroups"`
		DestinationPortRange                 string           `json:"destinationPortRange"`
		DestinationPortRanges                []string         `json:"destinationPortRanges"`
	}
)

// azureNetwork is what was listed of a subscription.
type azureNetwork struct {
	rows map[string]map[string]interface{}
	// admin are the virtual networks security admin rules apply to, which
	// adminRead says were read.
	admin     map[string]bool
	adminRead bool
	// decoded keeps what propertiesOf decoded, by lower-case ID: a virtual
	// network lists every IP configuration of its subnets, and each of its
	// machines asks for it.
	decoded map[string]any
	// pooled are the addresses that load balancers' pools name, each with
	// the lower-case IDs of its virtual networks, "" where none is named.
	pooled map[netip.Addr][]string
}

// propertiesOf decodes the properties of the row of id, false where there
// is no such row or it has none that can be read.
func propertiesOf[T any](n *azureNetwork, id string) (T, bool) {
	id = strings.ToLower(id)
	if out, ok := n.decoded[id].(T); ok {
		return out, true
	}
	var out T
	properties, ok := n.rows[id]["properties"].(map[string]interface{})
	if !ok {
		return out, false
	}
	content, err := json.Marshal(properties)
	if err != nil {
		return out, false
	}
	if json.Unmarshal(content, &out) != nil {
		return out, false
	}
	if n.decoded == nil {
		n.decoded = map[string]any{}
	}
	n.decoded[id] = out
	return out, true
}

// inPool reports whether a load balancer's backend pool names the private
// address of the virtual network vnetID. Such a pool is not named by the
// network interface.
func (n *azureNetwork) inPool(vnetID, address string) bool {
	if n.pooled == nil {
		n.pooled = map[netip.Addr][]string{}
		for id := range n.rows {
			_, name, found := strings.Cut(id, "/providers/microsoft.network/loadbalancers/")
			if !found || strings.Contains(name, "/") {
				continue
			}
			balancer, _ := propertiesOf[loadBalancerProperties](n, id)
			for _, pool := range balancer.BackendAddressPools {
				if pool.Properties == nil {
					continue
				}
				for _, a := range pool.Properties.Addresses {
					if a.Properties == nil {
						continue
					}
					ip, err := netip.ParseAddr(a.Properties.IPAddress)
					if err != nil {
						continue
					}
					network := ""
					switch {
					case a.Properties.VirtualNetwork != nil:
						network = a.Properties.VirtualNetwork.ID
					case a.Properties.Subnet != nil:
						network, _, _ = strings.Cut(strings.ToLower(a.Properties.Subnet.ID), "/subnets/")
					case pool.Properties.VirtualNetwork != nil:
						network = pool.Properties.VirtualNetwork.ID
					}
					n.pooled[ip] = append(n.pooled[ip], strings.ToLower(network))
				}
			}
		}
	}
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(n.pooled[ip], func(network string) bool { return network == "" || network == vnetID })
}

// hasPublicAddress reports whether an interface of the machine id refers to
// a public IP address.
func (n *azureNetwork) hasPublicAddress(id string) bool {
	machine, _ := propertiesOf[machineProperties](n, id)
	for _, ref := range machine.NetworkProfile.NetworkInterfaces {
		nic, _ := propertiesOf[interfaceProperties](n, ref.ID)
		for _, c := range nic.IPConfigurations {
			if c.Properties != nil && c.Properties.PublicIPAddress != nil {
				return true
			}
		}
	}
	return false
}

// access is who can reach the machine id from anywhere: any IP
// configuration of any of its interfaces. A scale set's machine that was
// listed with its network inline only (networkInterfaceConfigurations) has
// no interface to read, and is unknown.
func (n *azureNetwork) access(id string) exposure.Answer {
	machine, ok := propertiesOf[machineProperties](n, id)
	if !ok || len(machine.NetworkProfile.NetworkInterfaces) == 0 {
		return exposure.Unsure(exposure.NotRead)
	}
	var paths []exposure.Answer
	for _, ref := range machine.NetworkProfile.NetworkInterfaces {
		nic, ok := propertiesOf[interfaceProperties](n, ref.ID)
		if !ok || len(nic.IPConfigurations) == 0 {
			paths = append(paths, exposure.Unsure(exposure.NotRead))
			continue
		}
		for _, c := range nic.IPConfigurations {
			paths = append(paths, n.configuration(c, nic.NetworkSecurityGroup)...)
		}
	}
	return exposure.AnyOf(paths...)
}

// configuration are the ways in through one IP configuration of an
// interface whose security group is nicGroup.
func (n *azureNetwork) configuration(c ipConfiguration, nicGroup *azureReference) []exposure.Answer {
	config := c.Properties
	if config == nil {
		return []exposure.Answer{exposure.Unsure(exposure.NotRead)}
	}
	subnetID := ""
	if config.Subnet != nil {
		subnetID = strings.ToLower(config.Subnet.ID)
	}
	vnetID, _, found := strings.Cut(subnetID, "/subnets/")
	var paths []exposure.Answer
	// A load balancer may lead here from an address of its own.
	if len(config.LoadBalancerBackendAddressPools) > 0 || len(config.LoadBalancerInboundNatRules) > 0 ||
		n.inPool(vnetID, config.PrivateIPAddress) {
		paths = append(paths, exposure.Unsure(exposure.LoadBalancer))
	}
	if config.PublicIPAddress == nil {
		return append(paths, exposure.Closed())
	}
	family := exposure.IPv4
	if strings.EqualFold(config.PrivateIPAddressVersion, "IPv6") {
		family = exposure.IPv6
	}
	address := n.publicAddress(config.PublicIPAddress.ID, family)
	// Without the address, nor is it known which rules bear on it.
	if address.Why() == exposure.NotRead {
		return append(paths, address)
	}
	layers := []exposure.Answer{address}
	if config.GatewayLoadBalancer != nil {
		layers = append(layers, exposure.Unsure(exposure.InspectionRoute))
	}
	if !found {
		return append(paths, exposure.AllOf(append(layers, exposure.Unsure(exposure.NotRead))...))
	}

	// The subnet, its route table and its security group.
	var subnetGroup *azureReference
	read, broad := false, true
	vnet, _ := propertiesOf[virtualNetworkProperties](n, vnetID)
	for _, s := range vnet.Subnets {
		if strings.EqualFold(s.ID, subnetID) && s.Properties != nil {
			read, subnetGroup = true, s.Properties.NetworkSecurityGroup
			var route exposure.Answer
			route, broad = n.route(s.Properties.RouteTable, family)
			layers = append(layers, route)
		}
	}
	if !read {
		layers = append(layers, exposure.Unsure(exposure.NotRead))
	}

	switch {
	case !n.adminRead || n.admin[vnetID]:
		// An admin rule may deny what the groups allow, or always allow
		// what they deny.
		layers = append(layers, exposure.Unsure(exposure.AdminRule))
	case read && subnetGroup == nil && nicGroup == nil:
		layers = append(layers, n.withoutGroup(config.PublicIPAddress.ID))
	default:
		target := ruleTarget{family: family, broadRoutes: broad}
		target.address, _ = netip.ParseAddr(config.PrivateIPAddress)
		for _, asg := range config.ApplicationSecurityGroups {
			target.groups = append(target.groups, strings.ToLower(asg.ID))
		}
		// Both groups must let the traffic through.
		for _, ref := range []*azureReference{subnetGroup, nicGroup} {
			if ref != nil {
				layers = append(layers, n.securityGroup(ref.ID, target))
			}
		}
	}
	return append(paths, exposure.AllOf(layers...))
}

// publicAddress says whether the public IP address id is one, of family.
func (n *azureNetwork) publicAddress(id string, family exposure.Family) exposure.Answer {
	ip, ok := propertiesOf[publicIPProperties](n, id)
	switch {
	case !ok || strings.EqualFold(ip.AddressVersion, "IPv6") != (family == exposure.IPv6):
		return exposure.Unsure(exposure.NotRead)
	case ip.IPAddress != "" || strings.EqualFold(ip.AllocationType, "Static"):
		return exposure.Open(exposure.AllPorts())
	case strings.EqualFold(ip.AllocationType, "Dynamic"):
		// A dynamic address is given up while the machine is deallocated.
		return exposure.Unsure(exposure.Stopped)
	}
	return exposure.Unsure(exposure.NotRead)
}

// withoutGroup is what reaches a public address with no security group on
// the way: nothing for a Standard one, which is closed unless a group
// allows, everything for a Basic one.
func (n *azureNetwork) withoutGroup(publicIP string) exposure.Answer {
	sku, _ := n.rows[strings.ToLower(publicIP)]["sku"].(map[string]interface{})
	switch name, _ := sku["name"].(string); strings.ToLower(name) {
	case "standard", "standardv2":
		return exposure.Closed()
	case "basic":
		return exposure.Open(exposure.AllPorts())
	}
	return exposure.Unsure(exposure.NotRead)
}

// route says whether the subnet of the route table ref, nil for none,
// answers the internet directly. broad also reports whether the table has
// a route that covers much of the internet, or wasn't read: the
// VirtualNetwork service tag takes in the prefixes of user-defined routes.
func (n *azureNetwork) route(ref *azureReference, family exposure.Family) (answer exposure.Answer, broad bool) {
	if ref == nil {
		return exposure.Open(exposure.AllPorts()), false
	}
	table, ok := propertiesOf[routeTableProperties](n, ref.ID)
	if !ok || table.Routes == nil {
		return exposure.Unsure(exposure.NotRead), true
	}
	answer = exposure.Open(exposure.AllPorts())
	for _, r := range table.Routes {
		if r.Properties == nil || r.Properties.AddressPrefix == "" || r.Properties.NextHopType == "" {
			return exposure.Unsure(exposure.NotRead), true
		}
		prefix := r.Properties.AddressPrefix
		// A service tag covers that service's addresses only, which
		// VirtualNetwork then takes in.
		if !strings.Contains(prefix, "/") {
			broad = true
			continue
		}
		parsed, err := netip.ParsePrefix(prefix)
		if err == nil && (parsed.Addr().Is4() != (family == exposure.IPv4) || exposure.SourceOf(prefix, family) == exposure.Narrow) {
			continue
		}
		broad = true
		// What answers a broad part of the internet through an appliance
		// or a gateway, or drops it, may never answer the client.
		if !strings.EqualFold(r.Properties.NextHopType, "Internet") {
			answer = exposure.Unsure(exposure.InspectionRoute)
		}
	}
	return answer, broad
}

// ruleTarget is the IP configuration a security group's rules are read for.
type ruleTarget struct {
	family      exposure.Family
	address     netip.Addr
	groups      []string
	broadRoutes bool
}

// coverage is how much of what matters a rule's addresses take in; the
// higher wins where there are several.
type coverage int

const (
	// coversNone is no address that matters.
	coversNone coverage = iota
	// coversSome is a source that lets only some in.
	coversSome
	// coversUnclear is what can't be told.
	coversUnclear
	// coversAll is everyone, as a source, or the target, as a destination.
	coversAll
)

// securityGroup is what the rules of the group id let in from anywhere to
// target: the lowest priority number that matches wins, and what no rule
// allows is denied.
func (n *azureNetwork) securityGroup(id string, target ruleTarget) exposure.Answer {
	group, ok := propertiesOf[securityGroupProperties](n, id)
	if !ok || group.SecurityRules == nil || group.DefaultSecurityRules == nil {
		return exposure.Unsure(exposure.NotRead)
	}
	all := slices.Concat(group.SecurityRules, group.DefaultSecurityRules)
	for _, r := range all {
		if r.Properties == nil || r.Properties.Priority == nil {
			return exposure.Unsure(exposure.NotRead)
		}
	}
	slices.SortStableFunc(all, func(a, b securityRule) int {
		return cmp.Compare(*a.Properties.Priority, *b.Properties.Priority)
	})
	var rules exposure.Rules
	for _, r := range all {
		target.apply(&rules, r.Properties)
	}
	return rules.Answer()
}

// apply adds rule to rules, as it bears on what everyone can reach at
// target.
func (t ruleTarget) apply(rules *exposure.Rules, rule *securityRuleProperties) {
	if strings.EqualFold(rule.Direction, "Outbound") {
		return
	}
	sources := prefixes(rule.SourceAddressPrefix, rule.SourceAddressPrefixes)
	destinations := prefixes(rule.DestinationAddressPrefix, rule.DestinationAddressPrefixes)
	ports, portsRead := destinationPorts(rule)
	deny := strings.EqualFold(rule.Access, "Deny")
	if !strings.EqualFold(rule.Direction, "Inbound") || !deny && !strings.EqualFold(rule.Access, "Allow") || !portsRead ||
		len(sources) == 0 && len(rule.SourceApplicationSecurityGroups) == 0 ||
		len(destinations) == 0 && len(rule.DestinationApplicationSecurityGroups) == 0 {
		rules.Unsure(exposure.AllPorts(), exposure.UnsupportedRule)
		return
	}
	switch strings.ToLower(rule.Protocol) {
	case "*":
	case "tcp":
		ports = ports.Intersect(exposure.PortRange(exposure.TCP, -1, -1))
	case "udp":
		ports = ports.Intersect(exposure.PortRange(exposure.UDP, -1, -1))
	case "icmp", "esp", "ah":
		return
	default:
		rules.Unsure(exposure.AllPorts(), exposure.UnsupportedRule)
		return
	}
	// The members of an application security group are interfaces of the
	// virtual network, so as a source it lets nobody in from outside.
	source := coversSome
	for _, s := range sources {
		source = max(source, t.source(s))
	}
	destination := coversNone
	for _, d := range destinations {
		destination = max(destination, t.destination(d))
	}
	for _, asg := range rule.DestinationApplicationSecurityGroups {
		if slices.Contains(t.groups, strings.ToLower(asg.ID)) {
			destination = coversAll
		}
	}
	if source < coversUnclear || destination < coversUnclear {
		return
	}
	// A rule for some source ports only is not one for everyone.
	anyPort := func(p string) bool { return p == "*" || p == "0-65535" }
	sure := source == coversAll && (anyPort(rule.SourcePortRange) || slices.ContainsFunc(rule.SourcePortRanges, anyPort))
	switch {
	case deny && !sure:
		// A narrower deny keeps only some out.
	case deny && destination == coversAll:
		rules.Deny(ports)
	case deny:
		rules.Unsure(ports, exposure.UnsupportedRule)
	case sure && destination == coversAll:
		rules.Allow(ports)
	default:
		rules.MaybeAllow(ports, exposure.UnsupportedRule)
	}
}

// prefixes are the addresses of a rule, which names one or several.
func prefixes(one string, several []string) []string {
	if one == "" {
		return several
	}
	return append([]string{one}, several...)
}

// parsePrefix reads an address or a range of addresses.
func parsePrefix(s string) (netip.Prefix, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	p, err := netip.ParsePrefix(s)
	return p, err == nil
}

// source says who a rule's source takes in, of those that come from the
// internet.
func (t ruleTarget) source(s string) coverage {
	switch strings.ToLower(s) {
	case "*", "any", "internet":
		return coversAll
	case "azureloadbalancer", "azuretrafficmanager", "gatewaymanager":
		// The platform's probes and management addresses.
		return coversSome
	case "virtualnetwork":
		if t.broadRoutes {
			return coversUnclear
		}
		return coversSome
	}
	p, ok := parsePrefix(s)
	switch {
	case !ok:
		// Another service tag, such as AzureCloud, which any customer of
		// Azure can send from.
		return coversUnclear
	case p.Addr().Is4() != (t.family == exposure.IPv4):
		return coversNone
	}
	switch exposure.SourceOf(p.String(), t.family) {
	case exposure.Everyone:
		return coversAll
	case exposure.Narrow:
		return coversSome
	}
	return coversUnclear
}

// destination says whether a rule's destination takes in the target's
// private address.
func (t ruleTarget) destination(s string) coverage {
	switch strings.ToLower(s) {
	case "*", "any", "virtualnetwork":
		return coversAll
	case "internet":
		return coversNone
	}
	p, ok := parsePrefix(s)
	switch {
	case !ok:
		return coversUnclear
	case p.Addr().Is4() != (t.family == exposure.IPv4):
		return coversNone
	case p.Bits() == 0:
		return coversAll
	case !t.address.IsValid():
		return coversUnclear
	case p.Contains(t.address):
		return coversAll
	}
	return coversNone
}

// destinationPorts are the ports rule names, of both protocols, false when
// it names none that can be read.
func destinationPorts(rule *securityRuleProperties) (exposure.Ports, bool) {
	var ports exposure.Ports
	named := prefixes(rule.DestinationPortRange, rule.DestinationPortRanges)
	for _, s := range named {
		from, to := -1, -1
		if s != "*" {
			low, high, ranged := strings.Cut(s, "-")
			if !ranged {
				high = low
			}
			var errLow, errHigh error
			from, errLow = strconv.Atoi(low)
			to, errHigh = strconv.Atoi(high)
			if errLow != nil || errHigh != nil || from < 0 || from > to {
				return exposure.Ports{}, false
			}
		}
		ports = ports.Union(exposure.PortRange(exposure.TCP, from, to)).Union(exposure.PortRange(exposure.UDP, from, to))
	}
	return ports, len(named) > 0
}
