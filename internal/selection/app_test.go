// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

func TestParseSeed(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    Seed
		wantErr string
	}{
		{raw: "arn:aws:elasticloadbalancing:eu-west-2:1:loadbalancer/app/web/1", want: Seed{Raw: "arn:aws:elasticloadbalancing:eu-west-2:1:loadbalancer/app/web/1", ID: "arn:aws:elasticloadbalancing:eu-west-2:1:loadbalancer/app/web/1"}},
		{raw: "vpc-1", want: Seed{Raw: "vpc-1", ID: "vpc-1"}},
		{raw: "tag:app=checkout", want: Seed{Raw: "tag:app=checkout", Key: "app", Value: "checkout", isTag: true}},
		{raw: "tag:app", want: Seed{Raw: "tag:app", Key: "app", AnyValue: true, isTag: true}},
		{raw: "tag:cost=a=b", want: Seed{Raw: "tag:cost=a=b", Key: "cost", Value: "a=b", isTag: true}},
		{raw: "", wantErr: "empty"},
		{raw: "  ", wantErr: "empty"},
		{raw: " vpc-1", wantErr: "spaces"},
		{raw: "vpc-1\n", wantErr: "spaces"},
		{raw: "tag:", wantErr: "isn't tag:<key>"},
		{raw: "tag:=x", wantErr: "isn't tag:<key>"},
		{raw: "tag:app=", wantErr: "isn't tag:<key>"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, err := ParseSeed(tc.raw)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want it to say %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestParseSeedsJoinsErrorsAndDropsRepeats(t *testing.T) {
	seeds, err := ParseSeeds([]string{"vpc-1", "tag:", "vpc-1", "", "tag:a=b"})
	if err == nil || !strings.Contains(err.Error(), "tag:") || !strings.Contains(err.Error(), "empty") {
		t.Errorf("err = %v, want both failures", err)
	}
	if len(seeds) != 2 || seeds[0].Raw != "vpc-1" || seeds[1].Raw != "tag:a=b" {
		t.Errorf("seeds = %+v, want vpc-1 once and tag:a=b", seeds)
	}
}

// appNode is a listed resource: its ID and type, what it refers to as
// attribute=value pairs, and its tags.
func appNode(typ, id string, tags map[string]string, refs ...string) AppNode {
	r := map[string]string{}
	for _, ref := range refs {
		k, v, _ := strings.Cut(ref, "=")
		r[k] = v
	}
	return AppNode{Node: NodeOf(harvest.Record(id, id, typ, "aws", r), id), Tags: tags}
}

func TestAppScope(t *testing.T) {
	// A load balancer in two subnets of a VPC, with a listener on it and a
	// target group it forwards to; an unrelated queue, a default VPC with a
	// subnet; and two instances tagged for an application.
	network := []AppNode{
		appNode("aws_vpc", "vpc-shop", nil),                                                                             // 0
		appNode("aws_subnet", "subnet-a", nil, "vpc_id=vpc-shop"),                                                       // 1
		appNode("aws_subnet", "subnet-b", nil, "vpc_id=vpc-shop"),                                                       // 2
		appNode("aws_lb", "arn:lb", nil, "subnet_id=subnet-a", "security_group_id=sg-1"),                                // 3
		appNode("aws_security_group", "sg-1", nil, "vpc_id=vpc-shop"),                                                   // 4
		appNode("aws_lb_listener", "arn:listener", nil, "load_balancer_arn=arn:lb", "target_group_arn=arn:tg"),          // 5
		appNode("aws_lb_target_group", "arn:tg", nil, "vpc_id=vpc-shop"),                                                // 6
		appNode("aws_sqs_queue", "queue-1", nil),                                                                        // 7
		appNode("aws_vpc", "vpc-default", nil),                                                                          // 8
		appNode("aws_subnet", "subnet-default", nil, "vpc_id=vpc-default"),                                              // 9
		appNode("aws_instance", "i-1", map[string]string{"app": "checkout"}, "subnet_id=subnet-b"),                      // 10
		appNode("aws_instance", "i-2", map[string]string{"app": "checkout", "env": "prod"}, "subnet_id=subnet-default"), // 11
		appNode("aws_instance", "i-3", map[string]string{"app": "search"}, "subnet_id=subnet-default"),                  // 12
	}
	// Two resources that refer to each other, one of them a seed.
	cycle := []AppNode{
		appNode("aws_vpc", "vpc-a", nil, "vpc_id=vpc-b"),
		appNode("aws_vpc", "vpc-b", nil, "vpc_id=vpc-a"),
		appNode("aws_vpc", "vpc-c", nil),
	}
	azure := []AppNode{
		appNode("azurerm_resource_group", "/subscriptions/s/resourceGroups/RG", nil),
		appNode("azurerm_virtual_network", "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Network/virtualNetworks/vn", nil),
		appNode("azurerm_subnet", "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Network/virtualNetworks/vn/subnets/sn", nil),
		appNode("azurerm_resource_group", "/subscriptions/s/resourceGroups/other", nil),
	}
	seed := func(raw string) Seed {
		s, err := ParseSeed(raw)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, tc := range []struct {
		name       string
		nodes      []AppNode
		seeds      []Seed
		fold       []string
		dependents bool
		want       []int
		wantFound  []bool
	}{
		{
			name:  "an ID seed brings what it refers to, through each other, and nothing else",
			nodes: network, seeds: []Seed{seed("arn:lb")},
			want: []int{0, 1, 3, 4}, wantFound: []bool{true},
		},
		{
			name:  "what refers to the seed is left out without dependents",
			nodes: network, seeds: []Seed{seed("vpc-shop")},
			want: []int{0}, wantFound: []bool{true},
		},
		{
			name:  "dependents add what refers to the seed, and what refers to those",
			nodes: network, seeds: []Seed{seed("arn:lb")}, dependents: true,
			want: []int{0, 1, 3, 4, 5}, wantFound: []bool{true},
		},
		{
			name:  "dependents don't add what the dependents refer to",
			nodes: network, seeds: []Seed{seed("subnet-a")}, dependents: true,
			// The load balancer refers to the subnet and to a security group;
			// its listener refers to it. The group and the target group,
			// which only they refer to, are no part of the application.
			want: []int{0, 1, 3, 5}, wantFound: []bool{true},
		},
		{
			name:  "a tag seed names every resource with the tag, and their dependencies",
			nodes: network, seeds: []Seed{seed("tag:app=checkout")},
			// i-1 needs subnet-b and the VPC; i-2 needs the default subnet and VPC.
			want: []int{0, 2, 8, 9, 10, 11}, wantFound: []bool{true},
		},
		{
			name:  "a tag seed with no value takes any value",
			nodes: network, seeds: []Seed{seed("tag:env")},
			want: []int{8, 9, 11}, wantFound: []bool{true},
		},
		{
			name:  "seeds add up, and each says whether it named something",
			nodes: network, seeds: []Seed{seed("queue-1"), seed("tag:app=search"), seed("i-404"), seed("tag:app=none")},
			want: []int{7, 8, 9, 12}, wantFound: []bool{true, true, false, false},
		},
		{
			name:  "a cycle ends",
			nodes: cycle, seeds: []Seed{seed("vpc-a")},
			want: []int{0, 1}, wantFound: []bool{true},
		},
		{
			name:  "a cycle ends with dependents too",
			nodes: cycle, seeds: []Seed{seed("vpc-b")}, dependents: true,
			want: []int{0, 1}, wantFound: []bool{true},
		},
		{
			name:  "a seed's case doesn't count for IDs whose case doesn't",
			nodes: azure, fold: []string{"/subscriptions/"},
			seeds: []Seed{seed("/SUBSCRIPTIONS/s/resourcegroups/rg/providers/microsoft.network/virtualnetworks/VN/subnets/SN")},
			want:  []int{0, 1, 2}, wantFound: []bool{true},
		},
		{
			name:  "a seed's case counts otherwise",
			nodes: network, seeds: []Seed{seed("VPC-SHOP")},
			want: nil, wantFound: []bool{false},
		},
		{
			name: "no seeds, no application", nodes: network, want: nil, wantFound: []bool{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, found := AppScope(tc.nodes, tc.seeds, tc.fold, tc.dependents)
			var got []int
			for i, ok := range in {
				if ok {
					got = append(got, i)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("in = %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(found, tc.wantFound) {
				t.Errorf("found = %v, want %v", found, tc.wantFound)
			}
		})
	}
}

// A seed that matches nothing leaves every node outside, and the seeds
// that do match still count.
func TestAppScopeFindsNoNodeForAnUnknownSeed(t *testing.T) {
	in, found := AppScope([]AppNode{appNode("aws_vpc", "vpc-1", nil)}, []Seed{{Raw: "vpc-2", ID: "vpc-2"}}, nil, true)
	if in[0] || found[0] {
		t.Errorf("in = %v, found = %v, want neither", in, found)
	}
}

// Re-running discover with another application, or none, works the
// entries it left out of the first one out again, but not what people
// decided, as a note, an include of their own or the selection file's own
// reasons.
func TestRefreshWithApp(t *testing.T) {
	outside := report.OutsideAppPrefix + "not tag:app=checkout or what they need (--app)"
	other := report.OutsideAppPrefix + "not tag:app=search or what they need (--app)"
	for _, tc := range []struct {
		name    string
		entry   Resource
		listed  Resource
		app     bool
		want    Resource
		wantNew bool
	}{
		{
			name:  "left out of an application, now inside it or in none",
			entry: Resource{Reason: outside}, listed: Resource{Include: true}, app: true,
			want: Resource{Include: true}, wantNew: true,
		},
		{
			name:  "left out of one application, now of another",
			entry: Resource{Reason: outside}, listed: Resource{Reason: other}, app: true,
			want: Resource{Reason: other},
		},
		{
			name:  "left out of an application, now left out by the cloud's defaults",
			entry: Resource{Reason: outside}, listed: Resource{Reason: "default VPC"}, app: true,
			want: Resource{Reason: "default VPC"}, wantNew: true,
		},
		{
			name:  "included, now outside the application",
			entry: Resource{Include: true}, listed: Resource{Reason: outside}, app: true,
			want: Resource{Reason: outside}, wantNew: true,
		},
		{
			name:  "a note keeps the entry in or out",
			entry: Resource{Include: true, Note: "keep"}, listed: Resource{Reason: outside}, app: true,
			want: Resource{Include: true, Note: "keep"},
		},
		{
			name:  "an include of people's, with the reason the defaults gave, stays",
			entry: Resource{Include: true, Reason: "default VPC"}, listed: Resource{Reason: outside}, app: true,
			want: Resource{Include: true, Reason: "default VPC"},
		},
		{
			name:  "the selection file's own reason stays",
			entry: Resource{Reason: report.ReasonSelectionEntry}, listed: Resource{Include: true}, app: true,
			want: Resource{Reason: report.ReasonSelectionEntry},
		},
		{
			name:  "a run that didn't work the application out leaves the entry as it is",
			entry: Resource{Reason: outside}, listed: Resource{Include: true},
			want: Resource{Reason: outside},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &File{Version: Version, Defaults: Defaults{Include: true}, Refresh: Refresh{App: tc.app, Defaults: true}}
			m := tc.entry
			f.refresh(&m, tc.listed)
			if m.New != tc.wantNew {
				t.Errorf("New = %v, want %v", m.New, tc.wantNew)
			}
			m.New = false
			if !reflect.DeepEqual(m, tc.want) {
				t.Errorf("entry = %+v, want %+v", m, tc.want)
			}
		})
	}
}

// A reference is followed within an account only, across its regions: the
// same ID in another account is another resource. A seed names the ID in
// every account.
func TestAppScopeKeepsReferencesInTheirAccount(t *testing.T) {
	in := func(account string, n AppNode) AppNode { n.Account = account; return n }
	nodes := []AppNode{
		in("aws/1", appNode("aws_instance", "i-1", nil, "vpc_id=vpc-shop")),
		in("aws/1", appNode("aws_vpc", "vpc-shop", nil)),
		in("aws/2", appNode("aws_vpc", "vpc-shop", nil)),
	}
	got, _ := AppScope(nodes, []Seed{{Raw: "i-1", ID: "i-1"}}, nil, false)
	if want := []bool{true, true, false}; !slices.Equal(got, want) {
		t.Errorf("in = %v, want %v", got, want)
	}
	got, _ = AppScope(nodes, []Seed{{Raw: "vpc-shop", ID: "vpc-shop"}}, nil, true)
	if want := []bool{true, true, true}; !slices.Equal(got, want) {
		t.Errorf("seed vpc-shop, with dependents: in = %v, want %v", got, want)
	}
}
