// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package google

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"google.golang.org/api/compute/v1"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

const testNetwork = "projects/acme-prod/global/networks/main"

// world is an instance with the firewalls of its network.
type world struct {
	instance compute.Instance
	fw       *firewalls
}

// openWorld is a running instance with an external IPv4 address in a
// network whose one VPC rule opens SSH to everyone.
func openWorld() world {
	return world{
		instance: compute.Instance{
			SelfLink:        computeURL + "projects/acme-prod/zones/us-central1-a/instances/web",
			Status:          "RUNNING",
			Tags:            &compute.Tags{Items: []string{"web"}},
			ServiceAccounts: []*compute.ServiceAccount{{Email: "web@acme-prod.iam.gserviceaccount.com"}},
			NetworkInterfaces: []*compute.NetworkInterface{{
				Network:       computeURL + testNetwork,
				NetworkIP:     "10.0.0.2",
				AccessConfigs: []*compute.AccessConfig{{NatIP: "203.0.113.7"}},
			}},
		},
		fw: &firewalls{order: afterVPCRules, vpc: []*compute.Firewall{vpcAllow(1000, "22", "0.0.0.0/0")}},
	}
}

func vpcAllow(priority int64, port string, sources ...string) *compute.Firewall {
	return &compute.Firewall{Priority: priority, Direction: "INGRESS", SourceRanges: sources, Allowed: []*compute.FirewallAllowed{{IPProtocol: "tcp", Ports: []string{port}}}}
}

func vpcDeny(priority int64, sources ...string) *compute.Firewall {
	return &compute.Firewall{Priority: priority, Direction: "INGRESS", SourceRanges: sources, Denied: []*compute.FirewallDenied{{IPProtocol: "all"}}}
}

// rule is a policy rule for every protocol from everyone over IPv4.
func rule(priority int64, action string, edits ...func(r *compute.FirewallPolicyRule)) *compute.FirewallPolicyRule {
	r := &compute.FirewallPolicyRule{Priority: priority, Action: action, Direction: "INGRESS", Match: &compute.FirewallPolicyRuleMatcher{
		SrcIpRanges: []string{"0.0.0.0/0"},
	}}
	for _, edit := range edits {
		edit(r)
	}
	return r
}

func from(ranges ...string) func(r *compute.FirewallPolicyRule) {
	return func(r *compute.FirewallPolicyRule) { r.Match.SrcIpRanges = ranges }
}

func (w *world) policy(typ string, rules ...*compute.FirewallPolicyRule) {
	w.fw.policies = append(w.fw.policies, firewallPolicy{typ: typ, rules: rules})
}

func (w *world) nic() *compute.NetworkInterface { return w.instance.NetworkInterfaces[0] }
func (w *world) vpc(rules ...*compute.Firewall) { w.fw.vpc = rules }
func (w *world) access() exposure.Answer {
	return instanceAccess(&w.instance, func(string, string) *firewalls { return w.fw })
}

func (w *world) onlyIPv6() {
	w.nic().AccessConfigs = nil
	w.nic().Ipv6AccessConfigs = []*compute.AccessConfig{{ExternalIpv6: "2001:db8::7"}}
	w.vpc(vpcAllow(1000, "443", "::/0"))
}

var ssh22 = []string{"tcp/22"}

func TestPublicAccessOfAnInstance(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		edit  func(w *world)
		want  exposure.Verdict
		ports []string
	}{
		{"open", func(*world) {}, exposure.Yes, ssh22},
		{"no external address", func(w *world) { w.nic().AccessConfigs = nil; w.fw = nil }, exposure.No, nil},
		{"stopped keeps its address", func(w *world) { w.instance.Status = "TERMINATED"; w.nic().AccessConfigs[0].NatIP = "" }, exposure.Yes, ssh22},
		{"no status", func(w *world) { w.instance.Status = "" }, exposure.Unknown, nil},
		{"no interfaces", func(w *world) { w.instance.NetworkInterfaces = nil }, exposure.Unknown, nil},
		{"firewalls unread", func(w *world) { w.fw = nil }, exposure.Unknown, nil},
		{"no rules", func(w *world) { w.vpc() }, exposure.No, nil},
		{"IPv6 only", (*world).onlyIPv6, exposure.Yes, []string{"tcp/443"}},
		{"IPv6 with IPv4 rules alone", func(w *world) { w.onlyIPv6(); w.vpc(vpcAllow(1, "22", "0.0.0.0/0")) }, exposure.No, nil},
		{"second interface", func(w *world) {
			second := *w.nic()
			w.nic().AccessConfigs = nil
			w.instance.NetworkInterfaces = append(w.instance.NetworkInterfaces, &second)
		}, exposure.Yes, ssh22},
		{"ICMP alone", func(w *world) { w.fw.vpc[0].Allowed[0] = &compute.FirewallAllowed{IPProtocol: "icmp"} }, exposure.No, nil},
		{"all", func(w *world) { w.fw.vpc[0].Allowed[0] = &compute.FirewallAllowed{IPProtocol: "all"} }, exposure.Yes, []string{"all"}},
		{"port not understood", func(w *world) { w.fw.vpc[0].Allowed[0].Ports = []string{"ssh"} }, exposure.Unknown, nil},

		{"narrow source", func(w *world) { w.vpc(vpcAllow(1, "22", "198.51.100.7")) }, exposure.No, nil},
		{"half the internet", func(w *world) { w.vpc(vpcAllow(1, "22", "0.0.0.0/1")) }, exposure.Unknown, nil},
		{"no source", func(w *world) { w.vpc(vpcAllow(1, "22")) }, exposure.Yes, ssh22},
		{"source tags alone", func(w *world) { w.vpc(vpcAllow(1, "22")); w.fw.vpc[0].SourceTags = []string{"bastion"} }, exposure.No, nil},
		{"source tags or everyone", func(w *world) { w.fw.vpc[0].SourceTags = []string{"bastion"} }, exposure.Yes, ssh22},
		{"egress", func(w *world) { w.fw.vpc[0].Direction = "EGRESS" }, exposure.No, nil},
		{"disabled", func(w *world) { w.fw.vpc[0].Disabled = true }, exposure.No, nil},
		{"own tag", func(w *world) { w.fw.vpc[0].TargetTags = []string{"web"} }, exposure.Yes, ssh22},
		{"another's tag", func(w *world) { w.fw.vpc[0].TargetTags = []string{"db"} }, exposure.No, nil},
		{"own service account", func(w *world) { w.fw.vpc[0].TargetServiceAccounts = []string{"web@acme-prod.iam.gserviceaccount.com"} }, exposure.Yes, ssh22},
		{"another's service account", func(w *world) { w.fw.vpc[0].TargetServiceAccounts = []string{"db@acme-prod.iam.gserviceaccount.com"} }, exposure.No, nil},
		{"deny at the same priority", func(w *world) { w.fw.vpc = append(w.fw.vpc, vpcDeny(1000, "0.0.0.0/0")) }, exposure.No, nil},
		{"deny at a lower number", func(w *world) { w.fw.vpc = append(w.fw.vpc, vpcDeny(1, "0.0.0.0/0")) }, exposure.No, nil},
		{"deny at a higher number", func(w *world) { w.fw.vpc = append(w.fw.vpc, vpcDeny(2000, "0.0.0.0/0")) }, exposure.Yes, ssh22},
		{"narrow deny", func(w *world) { w.fw.vpc = append(w.fw.vpc, vpcDeny(1, "198.51.100.0/24")) }, exposure.Yes, ssh22},
		{"to the internal address", func(w *world) { w.fw.vpc[0].DestinationRanges = []string{"10.0.0.0/24"} }, exposure.Yes, ssh22},
		{"to another address", func(w *world) { w.fw.vpc[0].DestinationRanges = []string{"10.9.0.0/24"} }, exposure.No, nil},
		{"to the external address", func(w *world) { w.fw.vpc[0].DestinationRanges = []string{"203.0.113.7/32"} }, exposure.Unknown, nil},

		{"hierarchical deny", func(w *world) { w.policy(hierarchyPolicy, rule(1, "deny")) }, exposure.No, nil},
		{"hierarchical allow", func(w *world) { w.vpc(); w.policy(hierarchyPolicy, rule(1, "allow")) }, exposure.Yes, []string{"all"}},
		{"hierarchical goto_next", func(w *world) { w.policy(hierarchyPolicy, rule(1, "goto_next"), rule(2, "deny")) }, exposure.Yes, ssh22},
		{"goto_next maybe, then deny", func(w *world) {
			w.policy(hierarchyPolicy, rule(1, "goto_next", func(r *compute.FirewallPolicyRule) {
				r.TargetSecureTags = []*compute.FirewallPolicyRuleSecureTag{{State: "EFFECTIVE"}}
			}), rule(2, "deny"))
		}, exposure.Unknown, nil},
		{"two hierarchical policies that disagree on order", func(w *world) {
			w.policy(hierarchyPolicy, rule(1, "deny"))
			w.policy(hierarchyPolicy, rule(1, "allow"))
		}, exposure.Unknown, nil},
		{"two hierarchical policies that agree", func(w *world) {
			w.policy(hierarchyPolicy, rule(1, "goto_next"))
			w.policy(hierarchyPolicy, rule(1, "deny"))
		}, exposure.No, nil},
		{"security profile group", func(w *world) { w.policy(hierarchyPolicy, rule(1, "apply_security_profile_group")) }, exposure.Unknown, nil},
		{"global deny after VPC rules", func(w *world) { w.policy(globalPolicy, rule(1, "deny")) }, exposure.Yes, ssh22},
		{"global deny before VPC rules", func(w *world) { w.fw.order = beforeVPCRules; w.policy(globalPolicy, rule(1, "deny")) }, exposure.No, nil},
		{"order not understood", func(w *world) { w.fw.order = "OTHER" }, exposure.Unknown, nil},
		{"global allow where no VPC rule", func(w *world) { w.vpc(); w.policy(globalPolicy, rule(1, "allow")) }, exposure.Yes, []string{"all"}},
		{"global deny keeps the regional allow out", func(w *world) {
			w.vpc()
			w.policy(regionalPolicy, rule(1, "allow"))
			w.policy(globalPolicy, rule(1, "deny"))
		}, exposure.No, nil},
		{"regional system allow before VPC deny", func(w *world) { w.vpc(vpcDeny(1, "0.0.0.0/0")); w.policy(regionalSystemPolicy, rule(1, "allow")) }, exposure.Yes, []string{"all"}},
		{"policy of unknown type", func(w *world) { w.vpc(); w.policy("SYSTEM_GLOBAL", rule(1, "deny")) }, exposure.Unknown, nil},
		{"policy rule disabled", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.Disabled = true }))
		}, exposure.No, nil},
		{"policy rule from region codes", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", from(), func(r *compute.FirewallPolicyRule) { r.Match.SrcRegionCodes = []string{"GB"} }))
		}, exposure.Unknown, nil},
		{"policy rule from everyone and an FQDN", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.Match.SrcFqdns = []string{"example.com"} }))
		}, exposure.Unknown, nil},
		{"policy deny of region codes is narrow", func(w *world) {
			w.policy(hierarchyPolicy, rule(1, "deny", from(), func(r *compute.FirewallPolicyRule) { r.Match.SrcRegionCodes = []string{"GB"} }))
		}, exposure.Yes, ssh22},
		{"policy rule from secure tags", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", from(), func(r *compute.FirewallPolicyRule) {
				r.Match.SrcSecureTags = []*compute.FirewallPolicyRuleSecureTag{{}}
			}))
		}, exposure.No, nil},
		{"policy rule from VPC networks", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.Match.SrcNetworkContext = "INTRA_VPC" }))
		}, exposure.No, nil},
		{"policy rule for another network", func(w *world) {
			w.vpc()
			w.policy(hierarchyPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) {
				r.TargetResources = []string{computeURL + "projects/acme-prod/global/networks/other"}
			}))
		}, exposure.No, nil},
		{"policy rule for this network", func(w *world) {
			w.vpc()
			w.policy(hierarchyPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.TargetResources = []string{computeURL + testNetwork} }))
		}, exposure.Yes, []string{"all"}},
		{"policy rule for another service account", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.TargetServiceAccounts = []string{"db@x"} }))
		}, exposure.No, nil},
		{"policy rule for secure tags", func(w *world) {
			w.vpc()
			w.policy(globalPolicy, rule(1, "allow", func(r *compute.FirewallPolicyRule) { r.TargetSecureTags = []*compute.FirewallPolicyRuleSecureTag{{}} }))
		}, exposure.Unknown, nil},
	} {
		w := openWorld()
		c.edit(&w)
		answer := w.access()
		if got := answer.Verdict(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		} else if ports := answer.Ports().Strings(); got == exposure.Yes && !slices.Equal(ports, c.ports) {
			t.Errorf("%s: ports %v, want %v", c.name, ports, c.ports)
		}
	}
}

func TestPublicAccessMissingInputNeverProvesNo(t *testing.T) {
	t.Parallel()
	removals := map[string]func(w *world){
		"status":     func(w *world) { w.instance.Status = "" },
		"interfaces": func(w *world) { w.instance.NetworkInterfaces = nil },
		"the interface": func(w *world) {
			if len(w.instance.NetworkInterfaces) > 0 {
				w.instance.NetworkInterfaces[0] = nil
			}
		},
		"firewalls": func(w *world) { w.fw = nil },
		"enforcement order": func(w *world) {
			if w.fw != nil {
				w.fw.order = ""
			}
		},
	}
	for _, shape := range []func(w *world){func(*world) {}, (*world).onlyIPv6} {
		for first := range maps.Keys(removals) {
			for second := range maps.Keys(removals) {
				w := openWorld()
				shape(&w)
				removals[first](&w)
				removals[second](&w)
				if w.access().Verdict() == exposure.No {
					t.Errorf("without %s and %s: no", first, second)
				}
			}
		}
	}
}

// publicAPI is a fake project with one instance, open on SSH, and records
// the paths asked for. fail answers 403 to paths ending in it.
type publicAPI struct {
	mu     sync.Mutex
	calls  []string
	fields []string
	fail   string
	// network and region, when set, are the policies the two
	// getEffectiveFirewalls calls answer with.
	network []*compute.NetworksGetEffectiveFirewallsResponseEffectiveFirewallPolicy
	region  []*compute.RegionNetworkFirewallPoliciesGetEffectiveFirewallsResponseEffectiveFirewallPolicy
}

func (f *publicAPI) answer(r providertest.Request) providertest.Answer {
	f.mu.Lock()
	f.calls = append(f.calls, strings.TrimPrefix(r.Path, "/compute/v1/projects/"))
	if strings.HasSuffix(r.Path, "/aggregated/instances") {
		f.fields = append(f.fields, r.Query.Get("fields"))
	}
	f.mu.Unlock()
	if f.fail != "" && strings.HasSuffix(r.Path, f.fail) {
		return providertest.Status(http.StatusForbidden, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`)
	}
	w := openWorld()
	switch strings.TrimPrefix(r.Path, "/compute/v1/projects/acme-prod/") {
	case "aggregated/instances":
		second := w.instance
		second.SelfLink = computeURL + "projects/acme-prod/zones/us-central1-b/instances/db"
		return jsonOf(map[string]any{"items": map[string]any{"zones/us-central1-a": map[string]any{"instances": []compute.Instance{w.instance, second}}}})
	case "global/networks/main":
		return jsonOf(map[string]any{})
	case "global/networks/main/getEffectiveFirewalls":
		return jsonOf(compute.NetworksGetEffectiveFirewallsResponse{Firewalls: w.fw.vpc, FirewallPolicys: f.network})
	case "regions/us-central1/firewallPolicies/getEffectiveFirewalls":
		return jsonOf(compute.RegionNetworkFirewallPoliciesGetEffectiveFirewallsResponse{FirewallPolicys: f.region})
	}
	return unexpected(r)
}

func checkAccess(t *testing.T, api *publicAPI, on bool) []exposure.Finding {
	t.Helper()
	fakeGoogle(t, api.answer)
	ctx := testRun(t)
	p := &Provider{projectName: "acme-prod", caches: cachesOf(ctx)}
	if on {
		p.CheckPublicAccess()
	}
	// The lister's list, which the check shares.
	if _, err := instancesOnce(ctx, "acme-prod"); err != nil {
		t.Fatal(err)
	}
	if !on {
		return nil
	}
	var resources []harvest.Resource
	for _, id := range []string{"us-central1-a/instances/web", "us-central1-b/instances/db", "us-central1-b/instances/gone"} {
		resources = append(resources, harvest.RecordBare("projects/acme-prod/zones/"+id, "x", "google_compute_instance", "google"))
	}
	return p.PublicAccess(context.WithoutCancel(ctx), resources)
}

func verdicts(findings []exposure.Finding) []exposure.Verdict {
	var v []exposure.Verdict
	for _, f := range findings {
		v = append(v, f.Answer.Verdict())
	}
	return v
}

func TestPublicAccessCalls(t *testing.T) {
	off := &publicAPI{}
	checkAccess(t, off, false)
	if !slices.Equal(off.calls, []string{"acme-prod/aggregated/instances"}) || off.fields[0] != instanceFields {
		t.Errorf("off: %v %v", off.calls, off.fields)
	}
}

// Each call's policies are kept, and what it repeats of the other's is left
// out. The repeats have rules of their own, so that keeping one shows.
func TestPublicAccessReadsThePoliciesOfBothCalls(t *testing.T) {
	ssh := func(r *compute.FirewallPolicyRule) {
		r.Match.Layer4Configs = []*compute.FirewallPolicyRuleMatcherLayer4Config{{IpProtocol: "tcp", Ports: []string{"22"}}}
	}
	port := func(p string) []*compute.FirewallPolicyRule {
		return []*compute.FirewallPolicyRule{rule(1, "allow", func(r *compute.FirewallPolicyRule) {
			r.Match.Layer4Configs = []*compute.FirewallPolicyRuleMatcherLayer4Config{{IpProtocol: "tcp", Ports: []string{p}}}
		})}
	}
	api := &publicAPI{
		network: []*compute.NetworksGetEffectiveFirewallsResponseEffectiveFirewallPolicy{
			{Type: hierarchyPolicy, Rules: []*compute.FirewallPolicyRule{rule(1, "deny", ssh)}},
			{Type: regionalPolicy, Rules: port("8081")},
		},
		region: []*compute.RegionNetworkFirewallPoliciesGetEffectiveFirewallsResponseEffectiveFirewallPolicy{
			{Type: regionalPolicy, Rules: port("443")},
			{Type: hierarchyPolicy, Rules: port("8080")},
		},
	}
	findings := checkAccess(t, api, true)
	if got := findings[0].Answer; got.Verdict() != exposure.Yes || !slices.Equal(got.Ports().Strings(), []string{"tcp/443"}) {
		t.Errorf("%s %v, want yes [tcp/443]", got.Verdict(), got.Ports().Strings())
	}
}

func TestPublicAccessCallsOncePerNetwork(t *testing.T) {
	api := &publicAPI{}
	got := verdicts(checkAccess(t, api, true))
	if want := []exposure.Verdict{exposure.Yes, exposure.Yes, exposure.Unknown}; !slices.Equal(got, want) {
		t.Errorf("verdicts %v, want %v", got, want)
	}
	want := []string{
		"acme-prod/aggregated/instances",
		"acme-prod/global/networks/main",
		"acme-prod/global/networks/main/getEffectiveFirewalls",
		"acme-prod/regions/us-central1/firewallPolicies/getEffectiveFirewalls",
	}
	if !slices.Equal(api.calls, want) || api.fields[0] != publicAccessFields {
		t.Errorf("calls %v, fields %v", api.calls, api.fields)
	}
}

func TestPublicAccessDeniedCallIsUnknown(t *testing.T) {
	for _, fail := range []string{"networks/main", "main/getEffectiveFirewalls", "firewallPolicies/getEffectiveFirewalls"} {
		t.Run(fail, func(t *testing.T) {
			api := &publicAPI{fail: fail}
			got := verdicts(checkAccess(t, api, true))
			if want := []exposure.Verdict{exposure.Unknown, exposure.Unknown, exposure.Unknown}; !slices.Equal(got, want) {
				t.Errorf("verdicts %v, want %v", got, want)
			}
			// A failed call isn't made again for the next instance.
			if n := len(api.calls); n > 4 {
				t.Errorf("calls %v", api.calls)
			}
		})
	}
}
