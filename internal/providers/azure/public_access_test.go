// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

const (
	accessSub       = "00000000-0000-0000-0000-000000000001"
	accessGroup     = "/subscriptions/" + accessSub + "/resourceGroups/rg/providers/"
	accessVMID      = accessGroup + "Microsoft.Compute/virtualMachines/vm"
	accessNicID     = accessGroup + "Microsoft.Network/networkInterfaces/nic"
	accessPipID     = accessGroup + "Microsoft.Network/publicIPAddresses/pip"
	accessVnetID    = accessGroup + "Microsoft.Network/virtualNetworks/vnet"
	accessSubnetID  = accessVnetID + "/subnets/web"
	accessSubnetNSG = accessGroup + "Microsoft.Network/networkSecurityGroups/subnet-nsg"
	accessNICNSG    = accessGroup + "Microsoft.Network/networkSecurityGroups/nic-nsg"
	accessTableID   = accessGroup + "Microsoft.Network/routeTables/routes"
	accessAsgID     = accessGroup + "Microsoft.Network/applicationSecurityGroups/asg"
)

type object = map[string]interface{}

type list = []interface{}

// accessWorld is a machine with the network around it, as Resource Graph
// rows: a Standard public address, and a subnet group and an interface
// group that both let SSH in from the internet.
type accessWorld struct {
	network azureNetwork
}

func ref(id string) object { return object{"id": id} }

// rule is a security rule; edits replace or, with nil, remove fields.
func rule(priority int, access, source, port string, edits ...object) object {
	p := object{
		"priority": priority, "direction": "Inbound", "access": access, "protocol": "Tcp",
		"sourceAddressPrefix": source, "sourcePortRange": "*",
		"destinationAddressPrefix": "*", "destinationPortRange": port,
	}
	for _, e := range edits {
		for k, v := range e {
			if v == nil {
				delete(p, k)
			} else {
				p[k] = v
			}
		}
	}
	return object{"properties": p}
}

// defaultRules are the inbound rules every security group has.
func defaultRules() list {
	anyProtocol := object{"protocol": "*"}
	return list{
		rule(65000, "Allow", "VirtualNetwork", "*", anyProtocol, object{"destinationAddressPrefix": "VirtualNetwork"}),
		rule(65001, "Allow", "AzureLoadBalancer", "*", anyProtocol),
		rule(65500, "Deny", "*", "*", anyProtocol),
	}
}

func securityGroup(rules ...interface{}) object {
	return object{"properties": object{"securityRules": append(list{}, rules...), "defaultSecurityRules": defaultRules()}}
}

func openAccessWorld() *accessWorld {
	w := &accessWorld{azureNetwork{rows: map[string]map[string]interface{}{}, adminRead: true, admin: map[string]bool{}}}
	w.put(accessVMID, object{"properties": object{"networkProfile": object{"networkInterfaces": list{ref(accessNicID)}}}})
	w.put(accessNicID, object{"properties": object{
		"networkSecurityGroup": ref(accessNICNSG),
		"ipConfigurations": list{object{"properties": object{
			"privateIPAddress": "10.0.1.4", "privateIPAddressVersion": "IPv4",
			"publicIPAddress": ref(accessPipID), "subnet": ref(accessSubnetID),
		}}},
	}})
	w.put(accessPipID, object{"sku": object{"name": "Standard"}, "properties": object{
		"ipAddress": "203.0.113.7", "publicIPAllocationMethod": "Static", "publicIPAddressVersion": "IPv4",
	}})
	w.put(accessVnetID, object{"properties": object{"subnets": list{object{"id": accessSubnetID, "properties": object{
		"networkSecurityGroup": ref(accessSubnetNSG),
	}}}}})
	w.put(accessSubnetNSG, securityGroup(rule(100, "Allow", "Internet", "22")))
	w.put(accessNICNSG, securityGroup(rule(100, "Allow", "*", "22")))
	return w
}

func (w *accessWorld) put(id string, row object) { w.network.rows[strings.ToLower(id)] = row }
func (w *accessWorld) drop(id string)            { delete(w.network.rows, strings.ToLower(id)) }

// balancer lists a load balancer whose one backend pool, with the fields of
// pool, holds address.
func (w *accessWorld) balancer(pool, address object) {
	pool["loadBalancerBackendAddresses"] = list{object{"properties": address}}
	w.put(accessGroup+"Microsoft.Network/loadBalancers/lb", object{"properties": object{"backendAddressPools": list{object{"properties": pool}}}})
}

// properties are those of the row of id, to edit.
func (w *accessWorld) properties(id string) object {
	return w.network.rows[strings.ToLower(id)]["properties"].(object)
}

// ip is the interface's first IP configuration, to edit.
func (w *accessWorld) ip() object {
	return w.properties(accessNicID)["ipConfigurations"].(list)[0].(object)["properties"].(object)
}

func (w *accessWorld) subnet() object {
	return w.properties(accessVnetID)["subnets"].(list)[0].(object)["properties"].(object)
}

// groups sets the rules of both security groups.
func (w *accessWorld) groups(rules ...interface{}) {
	w.put(accessSubnetNSG, securityGroup(rules...))
	w.put(accessNICNSG, securityGroup(rules...))
}

func (w *accessWorld) noGroups() {
	delete(w.properties(accessNicID), "networkSecurityGroup")
	delete(w.subnet(), "networkSecurityGroup")
}

func (w *accessWorld) routes(routes ...[2]string) {
	all := list{}
	for _, r := range routes {
		all = append(all, object{"properties": object{"addressPrefix": r[0], "nextHopType": r[1]}})
	}
	w.put(accessTableID, object{"properties": object{"routes": all}})
	w.subnet()["routeTable"] = ref(accessTableID)
}

// onlyIPv6 makes the address and the rules IPv6, on 443.
func (w *accessWorld) onlyIPv6() {
	w.ip()["privateIPAddressVersion"], w.ip()["privateIPAddress"] = "IPv6", "fd00::4"
	w.properties(accessPipID)["publicIPAddressVersion"] = "IPv6"
	w.properties(accessPipID)["ipAddress"] = "2001:db8::7"
	w.groups(rule(100, "Allow", "::/0", "443"))
}

func TestPublicAccessOfAMachine(t *testing.T) {
	t.Parallel()
	ssh := []string{"tcp/22"}
	narrow := rule(100, "Allow", "198.51.100.0/24", "22")
	for _, c := range []struct {
		name  string
		edit  func(w *accessWorld)
		want  exposure.Verdict
		why   exposure.Reason
		ports []string
	}{
		{"open", func(*accessWorld) {}, exposure.Yes, "", ssh},
		{"IDs differ in case", func(w *accessWorld) { w.ip()["subnet"] = ref(strings.ToUpper(accessSubnetID)) }, exposure.Yes, "", ssh},

		{"no public address", func(w *accessWorld) { delete(w.ip(), "publicIPAddress") }, exposure.No, "", nil},
		{"public address not listed", func(w *accessWorld) { w.drop(accessPipID) }, exposure.Unknown, exposure.NotRead, nil},
		{"dynamic address, deallocated", func(w *accessWorld) {
			delete(w.properties(accessPipID), "ipAddress")
			w.properties(accessPipID)["publicIPAllocationMethod"] = "Dynamic"
		}, exposure.Unknown, exposure.Stopped, nil},
		{"static address not shown", func(w *accessWorld) { delete(w.properties(accessPipID), "ipAddress") }, exposure.Yes, "", ssh},
		{"no interfaces", func(w *accessWorld) { w.properties(accessVMID)["networkProfile"] = object{} }, exposure.Unknown, exposure.NotRead, nil},
		{"network inline only", func(w *accessWorld) {
			w.properties(accessVMID)["networkProfile"] = object{"networkInterfaceConfigurations": list{object{"name": "inline"}}}
		}, exposure.Unknown, exposure.NotRead, nil},
		{"interface not listed", func(w *accessWorld) { w.drop(accessNicID) }, exposure.Unknown, exposure.NotRead, nil},
		{"second interface open", func(w *accessWorld) {
			w.properties(accessVMID)["networkProfile"] = object{"networkInterfaces": list{ref(accessGroup + "x"), ref(accessNicID)}}
		}, exposure.Yes, "", ssh},
		{"second interface not listed, first private", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.properties(accessVMID)["networkProfile"] = object{"networkInterfaces": list{ref(accessNicID), ref(accessGroup + "x")}}
		}, exposure.Unknown, exposure.NotRead, nil},

		{"load balancer pool, private", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.ip()["loadBalancerBackendAddressPools"] = list{ref("pool")}
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"NAT rule, private", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.ip()["loadBalancerInboundNatRules"] = list{ref("nat")}
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"load balancer pool, open", func(w *accessWorld) { w.ip()["loadBalancerBackendAddressPools"] = list{ref("pool")} }, exposure.Yes, "", ssh},
		{"load balancer pool by address, private", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{}, object{"ipAddress": "10.0.1.4", "virtualNetwork": ref(strings.ToUpper(accessVnetID))})
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"load balancer pool by address, subnet named", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{}, object{"ipAddress": "10.0.1.4", "subnet": ref(accessSubnetID)})
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"load balancer pool by address, network of the pool", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{"virtualNetwork": ref(accessVnetID)}, object{"ipAddress": "10.0.1.4"})
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"load balancer pool by address, no network named", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{}, object{"ipAddress": "10.0.1.4"})
		}, exposure.Unknown, exposure.LoadBalancer, nil},
		{"load balancer pool of another address", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{}, object{"ipAddress": "10.0.1.5", "virtualNetwork": ref(accessVnetID)})
		}, exposure.No, "", nil},
		{"load balancer pool of another network", func(w *accessWorld) {
			delete(w.ip(), "publicIPAddress")
			w.balancer(object{}, object{"ipAddress": "10.0.1.4", "virtualNetwork": ref(accessVnetID + "-other")})
		}, exposure.No, "", nil},
		{"gateway load balancer", func(w *accessWorld) { w.ip()["gatewayLoadBalancer"] = ref("gw") }, exposure.Unknown, exposure.InspectionRoute, nil},

		{"subnet not listed", func(w *accessWorld) { w.drop(accessVnetID) }, exposure.Unknown, exposure.NotRead, nil},
		{"no subnet", func(w *accessWorld) { delete(w.ip(), "subnet") }, exposure.Unknown, exposure.NotRead, nil},
		{"subnet group not listed", func(w *accessWorld) { w.drop(accessSubnetNSG) }, exposure.Unknown, exposure.NotRead, nil},
		{"interface group not listed", func(w *accessWorld) { w.drop(accessNICNSG) }, exposure.Unknown, exposure.NotRead, nil},

		{"Standard, no group", (*accessWorld).noGroups, exposure.No, "", nil},
		{"Basic, no group", func(w *accessWorld) {
			w.noGroups()
			w.network.rows[strings.ToLower(accessPipID)]["sku"] = object{"name": "Basic"}
		}, exposure.Yes, "", []string{"all"}},
		{"unknown SKU, no group", func(w *accessWorld) { w.noGroups(); delete(w.network.rows[strings.ToLower(accessPipID)], "sku") }, exposure.Unknown, exposure.NotRead, nil},
		{"interface group only", func(w *accessWorld) { delete(w.subnet(), "networkSecurityGroup") }, exposure.Yes, "", ssh},
		{"subnet group only", func(w *accessWorld) { delete(w.properties(accessNicID), "networkSecurityGroup") }, exposure.Yes, "", ssh},
		{"subnet group closed", func(w *accessWorld) { w.put(accessSubnetNSG, securityGroup()) }, exposure.No, "", nil},
		{"interface group closed", func(w *accessWorld) { w.put(accessNICNSG, securityGroup()) }, exposure.No, "", nil},
		{"groups open different ports", func(w *accessWorld) { w.put(accessNICNSG, securityGroup(rule(100, "Allow", "*", "443"))) }, exposure.No, "", nil},

		{"deny first", func(w *accessWorld) { w.groups(rule(200, "Allow", "*", "22"), rule(100, "Deny", "Internet", "22")) }, exposure.No, "", nil},
		{"allow first", func(w *accessWorld) { w.groups(rule(100, "Allow", "*", "22"), rule(200, "Deny", "*", "*")) }, exposure.Yes, "", ssh},
		{"deny of some only", func(w *accessWorld) {
			w.groups(rule(90, "Deny", "198.51.100.0/24", "22"), rule(100, "Allow", "*", "22"))
		}, exposure.Yes, "", ssh},
		{"narrow source", func(w *accessWorld) { w.groups(narrow) }, exposure.No, "", nil},
		{"wide source", func(w *accessWorld) { w.groups(rule(100, "Allow", "0.0.0.0/1", "22")) }, exposure.Unknown, exposure.UnsupportedRule, nil},
		{"0.0.0.0/0", func(w *accessWorld) { w.groups(rule(100, "Allow", "0.0.0.0/0", "22")) }, exposure.Yes, "", ssh},
		{"::/0 on IPv4", func(w *accessWorld) { w.groups(rule(100, "Allow", "::/0", "22")) }, exposure.No, "", nil},
		{"plural fields", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "", "", object{
				"sourceAddressPrefix": nil, "sourceAddressPrefixes": list{"198.51.100.0/24", "0.0.0.0/0"},
				"destinationAddressPrefix": nil, "destinationAddressPrefixes": list{"10.9.0.0/16", "10.0.1.4"},
				"destinationPortRange": nil, "destinationPortRanges": list{"80", "8000-8100"},
				"sourcePortRange": nil, "sourcePortRanges": list{"0-65535"},
			}))
		}, exposure.Yes, "", []string{"tcp/80", "tcp/8000-8100"}},
		{"any protocol, any port", func(w *accessWorld) { w.groups(rule(100, "Allow", "*", "*", object{"protocol": "*"})) }, exposure.Yes, "", []string{"all"}},
		{"UDP", func(w *accessWorld) { w.groups(rule(100, "Allow", "*", "53", object{"protocol": "Udp"})) }, exposure.Yes, "", []string{"udp/53"}},
		{"ICMP only", func(w *accessWorld) { w.groups(rule(100, "Allow", "*", "*", object{"protocol": "Icmp"})) }, exposure.No, "", nil},
		{"outbound", func(w *accessWorld) { w.groups(rule(100, "Allow", "*", "22", object{"direction": "Outbound"})) }, exposure.No, "", nil},
		{"another private address", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "*", "22", object{"destinationAddressPrefix": "10.0.2.0/24"}))
		}, exposure.No, "", nil},
		{"destination service tag", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "*", "22", object{"destinationAddressPrefix": "Storage"}))
		}, exposure.Unknown, exposure.UnsupportedRule, nil},
		{"source ports limited", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "*", "22", object{"sourcePortRange": "443"}))
		}, exposure.Unknown, exposure.UnsupportedRule, nil},
		{"AzureCloud source", func(w *accessWorld) { w.groups(rule(100, "Allow", "AzureCloud", "22")) }, exposure.Unknown, exposure.UnsupportedRule, nil},
		{"narrow service tags", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "AzureLoadBalancer", "22"), rule(110, "Allow", "GatewayManager", "22"), rule(120, "Allow", "VirtualNetwork", "22"))
		}, exposure.No, "", nil},
		{"application security group source", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "", "22", object{"sourceAddressPrefix": nil, "sourceApplicationSecurityGroups": list{ref(accessAsgID)}}))
		}, exposure.No, "", nil},
		{"application security group destination, member", func(w *accessWorld) {
			w.ip()["applicationSecurityGroups"] = list{ref(strings.ToUpper(accessAsgID))}
			w.groups(rule(100, "Allow", "*", "22", object{"destinationAddressPrefix": nil, "destinationApplicationSecurityGroups": list{ref(accessAsgID)}}))
		}, exposure.Yes, "", ssh},
		{"application security group destination, not a member", func(w *accessWorld) {
			w.groups(rule(100, "Allow", "*", "22", object{"destinationAddressPrefix": nil, "destinationApplicationSecurityGroups": list{ref(accessAsgID)}}))
		}, exposure.No, "", nil},

		{"route to an appliance", func(w *accessWorld) { w.routes([2]string{"0.0.0.0/0", "VirtualAppliance"}) }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"forced tunnel", func(w *accessWorld) { w.routes([2]string{"0.0.0.0/0", "VirtualNetworkGateway"}) }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route dropped", func(w *accessWorld) { w.routes([2]string{"0.0.0.0/0", "None"}) }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"halves to an appliance", func(w *accessWorld) { w.routes([2]string{"128.0.0.0/1", "VirtualAppliance"}) }, exposure.Unknown, exposure.InspectionRoute, nil},
		{"default route to the internet", func(w *accessWorld) { w.routes([2]string{"0.0.0.0/0", "Internet"}) }, exposure.Yes, "", ssh},
		{"narrow and service tag routes", func(w *accessWorld) {
			w.routes([2]string{"10.0.0.0/8", "VirtualAppliance"}, [2]string{"Storage", "VirtualAppliance"}, [2]string{"::/0", "VirtualAppliance"})
		}, exposure.Yes, "", ssh},
		{"route table not listed", func(w *accessWorld) { w.subnet()["routeTable"] = ref(accessTableID) }, exposure.Unknown, exposure.NotRead, nil},
		{"appliance, but groups closed", func(w *accessWorld) {
			w.put(accessNICNSG, securityGroup(narrow))
			w.put(accessSubnetNSG, securityGroup(narrow))
			w.routes([2]string{"10.1.0.0/16", "VirtualAppliance"})
		}, exposure.No, "", nil},
		{"VirtualNetwork with a default route", func(w *accessWorld) {
			w.groups(narrow)
			w.routes([2]string{"0.0.0.0/0", "Internet"})
		}, exposure.Unknown, exposure.UnsupportedRule, nil},

		{"admin rules", func(w *accessWorld) { w.network.admin[strings.ToLower(accessVnetID)] = true }, exposure.Unknown, exposure.AdminRule, nil},
		{"admin rules, groups closed", func(w *accessWorld) { w.groups(); w.network.admin[strings.ToLower(accessVnetID)] = true }, exposure.Unknown, exposure.AdminRule, nil},
		{"admin rules not read", func(w *accessWorld) { w.network.adminRead = false }, exposure.Unknown, exposure.AdminRule, nil},
		{"admin rules, private machine", func(w *accessWorld) { delete(w.ip(), "publicIPAddress"); w.network.adminRead = false }, exposure.No, "", nil},

		{"IPv6", (*accessWorld).onlyIPv6, exposure.Yes, "", []string{"tcp/443"}},
		{"IPv6, IPv4 rule", func(w *accessWorld) { w.onlyIPv6(); w.groups(rule(100, "Allow", "0.0.0.0/0", "443")) }, exposure.No, "", nil},
	} {
		w := openAccessWorld()
		c.edit(w)
		got := w.network.access(accessVMID)
		if got.Verdict() != c.want || got.Why() != c.why || !slices.Equal(got.Ports().Strings(), c.ports) {
			t.Errorf("%s: %s %q %v, want %s %q %v", c.name, got.Verdict(), got.Why(), got.Ports().Strings(), c.want, c.why, c.ports)
		}
	}
}

// Nothing that is missing may prove that a machine is not public: each row,
// and each field whose absence doesn't say there is none, is removed in
// turn from a machine that is open.
func TestPublicAccessRemovingInputNeverProvesNo(t *testing.T) {
	t.Parallel()
	optional := map[string]bool{
		// Absent says there is none.
		"publicIPAddress": true, "networkSecurityGroup": true,
	}
	var paths [][]interface{}
	var walk func(v interface{}, path []interface{})
	walk = func(v interface{}, path []interface{}) {
		switch v := v.(type) {
		case object:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				p := append(slices.Clone(path), k)
				if !optional[k] {
					paths = append(paths, p)
				}
				walk(v[k], p)
			}
		case list:
			for i, e := range v {
				walk(e, append(slices.Clone(path), i))
			}
		}
	}
	world := func(ipv6 bool) *accessWorld {
		w := openAccessWorld()
		w.routes([2]string{"0.0.0.0/0", "Internet"}, [2]string{"::/0", "Internet"})
		if ipv6 {
			w.onlyIPv6()
		}
		return w
	}
	rows := world(false).network.rows
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		paths = append(paths, []interface{}{id})
		walk(rows[id], []interface{}{id})
	}
	for i := range 2 * len(paths) {
		path, ipv6 := paths[i/2], i%2 == 1
		w := world(ipv6)
		id := path[0].(string)
		if len(path) == 1 {
			delete(w.network.rows, id)
		} else {
			var at interface{} = w.network.rows[id]
			for _, step := range path[1 : len(path)-1] {
				if i, ok := step.(int); ok {
					at = at.(list)[i]
				} else {
					at = at.(object)[step.(string)]
				}
			}
			delete(at.(object), path[len(path)-1].(string))
		}
		if got := w.network.access(accessVMID); got.Verdict() == exposure.No {
			t.Errorf("IPv6 %v, without %v: no", ipv6, path)
		}
	}
}

// A virtual network lists every IP configuration of its subnets, so a row
// is decoded once, not for each machine.
func TestPublicAccessDecodesARowOnce(t *testing.T) {
	t.Parallel()
	w := openAccessWorld()
	first, _ := propertiesOf[virtualNetworkProperties](&w.network, accessVnetID)
	second, ok := propertiesOf[virtualNetworkProperties](&w.network, strings.ToUpper(accessVnetID))
	if !ok || &first.Subnets[0] != &second.Subnets[0] {
		t.Error("decoded twice")
	}
}

// The check asks Resource Graph once, only when a listed machine has a
// public address, and answers only for what resource_graph listed.
func TestPublicAccessAsksForAdminRulesOnce(t *testing.T) {
	t.Parallel()
	machine := func(id string) harvest.Resource {
		return harvest.RecordBare(id, "vm", "azurerm_linux_virtual_machine", "azurerm")
	}
	for _, c := range []struct {
		name    string
		private bool
		status  int
		body    string
		want    exposure.Verdict
		queries int
	}{
		{"no admin rules", false, 0, `{"data":[]}`, exposure.Yes, 1},
		{"an empty list", false, 0, `{"data":[{"id":"` + accessVnetID + `/providers/Microsoft.Network/effectiveSecurityAdminRules/default","properties":{"effectiveSecurityAdminConfigurations":[]}}]}`, exposure.Yes, 1},
		{"a configuration", false, 0, `{"data":[{"id":"` + strings.ToUpper(accessVnetID) + `/providers/Microsoft.Network/effectiveSecurityAdminRules/default","properties":{"EffectiveSecurityAdminConfigurations":[{"Id":"c"}]}}]}`, exposure.Unknown, 1},
		{"a row not understood", false, 0, `{"data":[{"id":"other"}]}`, exposure.Unknown, 1},
		{"query refused", false, http.StatusForbidden, "", exposure.Unknown, 1},
		{"private machine", true, 0, `{"data":[]}`, exposure.No, 0},
	} {
		cloud := providertest.New(func(providertest.Request) providertest.Answer {
			if c.status != 0 {
				return armError(c.status, "resources")
			}
			return providertest.JSON(c.body)
		})
		w := openAccessWorld()
		if c.private {
			delete(w.ip(), "publicIPAddress")
		}
		requests := 0
		options := fakeOptions(cloud)
		options.Transport = countingTransport{options.Transport, &requests}
		p := &Provider{subscriptionID: accessSub, credential: fakeCredential{}, clientOptions: options}
		if p.PublicAccess(context.Background(), []harvest.Resource{machine(accessVMID)}) != nil {
			t.Fatal("answered with the check off")
		}
		p.CheckPublicAccess()
		p.access.rows = w.network.rows
		findings := p.PublicAccess(context.Background(), []harvest.Resource{machine(accessVMID), machine(accessVMID + "-other")})
		if len(findings) != 2 || findings[0].ID != accessVMID || findings[0].Answer.Verdict() != c.want || findings[1].Answer.Verdict() != exposure.Unknown {
			encoded, _ := json.Marshal(findings)
			t.Errorf("%s: got %d findings %s, first %s", c.name, len(findings), encoded, findings[0].Answer.Verdict())
		}
		if requests != c.queries {
			t.Errorf("%s: %d requests, want %d", c.name, requests, c.queries)
		}
	}
}

type countingTransport struct {
	next     policy.Transporter
	requests *int
}

func (c countingTransport) Do(r *http.Request) (*http.Response, error) {
	*c.requests++
	return c.next.Do(r)
}

// What resource_graph is answered with reaches the check, which then knows
// each machine by the ID resource_graph recorded it with.
func TestPublicAccessReadsWhatResourceGraphListed(t *testing.T) {
	t.Parallel()
	w := openAccessWorld()
	delete(w.subnet(), "networkSecurityGroup")
	w.properties(accessVMID)["storageProfile"] = object{"osDisk": object{"osType": "Linux"}}
	w.properties(accessVMID)["osProfile"] = object{"linuxConfiguration": object{}}
	rows := list{}
	for _, id := range []string{accessVMID, accessNicID, accessPipID, accessVnetID, accessNICNSG} {
		row := maps.Clone(w.network.rows[strings.ToLower(id)])
		row["id"] = id
		rows = append(rows, row)
	}
	body, err := json.Marshal(object{"data": rows})
	if err != nil {
		t.Fatal(err)
	}
	cloud := providertest.New(func(r providertest.Request) providertest.Answer {
		switch {
		case !strings.HasSuffix(strings.ToLower(r.Path), "/providers/microsoft.resourcegraph/resources"):
			return providertest.JSON(`{"value":[]}`)
		case strings.Contains(r.Body, "resourcecontainers"), strings.Contains(r.Body, "networkresources"):
			return providertest.JSON(`{"data":[]}`)
		}
		return providertest.JSON(string(body))
	})
	p := &Provider{subscriptionID: accessSub, credential: fakeCredential{}, clientOptions: fakeOptions(cloud)}
	p.CheckPublicAccess()
	lister, err := p.Lister(resourceGraphService)
	if err != nil {
		t.Fatal(err)
	}
	resources, err := lister.List(t.Context(), harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	findings := p.PublicAccess(t.Context(), resources)
	if len(findings) != 1 || findings[0].Type != "azurerm_linux_virtual_machine" || findings[0].Answer.Verdict() != exposure.Yes {
		t.Fatalf("got %d findings from %d resources: %+v", len(findings), len(resources), findings)
	}
}
