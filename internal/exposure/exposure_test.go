// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package exposure

import (
	"slices"
	"testing"
)

func tcp(from, to int) Ports { return PortRange(TCP, from, to) }
func udp(from, to int) Ports { return PortRange(UDP, from, to) }

func TestPorts(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		got  Ports
		want []string
	}{
		{"none", Ports{}, nil},
		{"one", tcp(22, 22), []string{"tcp/22"}},
		{"merged and sorted", tcp(90, 100).Union(tcp(80, 89)).Union(tcp(22, 22)).Union(tcp(95, 98)), []string{"tcp/22", "tcp/80-100"}},
		{"protocols apart", udp(53, 53).Union(tcp(53, 53)), []string{"tcp/53", "udp/53"}},
		{"intersect", tcp(10, 30).Union(udp(1, 5)).Intersect(tcp(20, 40)), []string{"tcp/20-30"}},
		{"intersect several", tcp(1, 10).Union(tcp(20, 30)).Intersect(tcp(5, 25)), []string{"tcp/5-10", "tcp/20-25"}},
		{"subtract the middle", tcp(10, 30).Subtract(tcp(20, 20)), []string{"tcp/10-19", "tcp/21-30"}},
		{"subtract the ends", tcp(10, 30).Subtract(tcp(0, 12).Union(tcp(28, 65535))), []string{"tcp/13-27"}},
		{"subtract another protocol", tcp(10, 30).Subtract(udp(10, 30)), []string{"tcp/10-30"}},
		{"all", AllPorts(), []string{"all"}},
		{"all of one protocol", tcp(0, 65535), []string{"tcp/0-65535"}},
		{"all but one", AllPorts().Subtract(tcp(22, 22)), []string{"tcp/0-21", "tcp/23-65535", "udp/0-65535"}},
		{"any port", PortRange(TCP, -1, -1), []string{"tcp/0-65535"}},
		{"out of range", tcp(70000, 80000), nil},
		{"backwards", tcp(30, 20), nil},
	} {
		if got := c.got.Strings(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if c.got.Empty() != (c.want == nil) {
			t.Errorf("%s: Empty %v", c.name, c.got.Empty())
		}
	}
}

func check(t *testing.T, name string, a Answer, v Verdict, why Reason, ports ...string) {
	t.Helper()
	if a.Verdict() != v || a.Why() != why || !slices.Equal(a.Ports().Strings(), ports) {
		t.Errorf("%s: %v %q %q, want %v %q %q", name, a.Verdict(), a.Why(), a.Ports().Strings(), v, why, ports)
	}
}

func TestAnswers(t *testing.T) {
	t.Parallel()
	check(t, "zero value", Answer{}, Unknown, NotRead)
	check(t, "open", Open(tcp(22, 22)), Yes, "", "tcp/22")
	check(t, "open with no ports", Open(Ports{}), No, "")
	check(t, "closed", Closed(), No, "")
	check(t, "unsure", Unsure(Stopped), Unknown, Stopped)

	check(t, "any of nothing", AnyOf(), Unknown, NotRead)
	check(t, "any: yes wins", AnyOf(Unsure(Stopped), Open(tcp(1, 1)), Closed(), Open(udp(2, 2))), Yes, "", "tcp/1", "udp/2")
	check(t, "any: unknown beats no", AnyOf(Closed(), Unsure(PrefixList)), Unknown, PrefixList)
	check(t, "any: no", AnyOf(Closed(), Closed()), No, "")
	check(t, "any: zero value", AnyOf(Closed(), Answer{}), Unknown, NotRead)

	check(t, "all of nothing", AllOf(), Unknown, NotRead)
	check(t, "all: ports in common", AllOf(Open(tcp(1, 100)), Open(tcp(50, 200))), Yes, "", "tcp/50-100")
	check(t, "all: nothing in common", AllOf(Open(tcp(1, 1)), Open(tcp(2, 2))), No, "")
	check(t, "all: a closed layer proves no", AllOf(Unsure(Stopped), Closed()), No, "")
	check(t, "all: unknown beats open", AllOf(Open(tcp(1, 1)), Unsure(PrefixList), Unsure(Stopped)), Unknown, PrefixList)
	check(t, "all: zero value", AllOf(Open(AllPorts()), Answer{}), Unknown, NotRead)

	// A layer that is surely open on one port and perhaps on another
	// must not give no behind a layer that opens only the other.
	var r Rules
	r.Allow(tcp(443, 443))
	r.MaybeAllow(tcp(22, 22), PrefixList)
	check(t, "rules with a maybe", r.Answer(), Yes, "", "tcp/443")
	check(t, "perhaps behind", AllOf(Open(tcp(22, 22)), r.Answer()), Unknown, PrefixList)
}

func TestRules(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		rules func(*Rules)
		v     Verdict
		why   Reason
		ports []string
	}{
		{"none", func(*Rules) {}, No, "", nil},
		{"first match: deny", func(r *Rules) { r.Deny(tcp(22, 22)); r.Allow(tcp(22, 23)) }, Yes, "", []string{"tcp/23"}},
		{"first match: allow", func(r *Rules) { r.Allow(tcp(22, 22)); r.Deny(AllPorts()) }, Yes, "", []string{"tcp/22"}},
		{"denied", func(r *Rules) { r.Deny(AllPorts()); r.Allow(AllPorts()) }, No, "", nil},
		{"not understood, then allowed", func(r *Rules) { r.Unsure(tcp(1, 9), UnsupportedRule); r.Allow(tcp(1, 9)) }, Unknown, UnsupportedRule, nil},
		{"not understood, after a deny", func(r *Rules) { r.Deny(AllPorts()); r.Unsure(AllPorts(), UnsupportedRule) }, No, "", nil},
		{"perhaps allowed, then denied", func(r *Rules) { r.MaybeAllow(tcp(1, 1), PrefixList); r.Deny(AllPorts()) }, Unknown, PrefixList, nil},
		{"perhaps allowed, and allowed", func(r *Rules) { r.MaybeAllow(tcp(1, 1), PrefixList); r.Allow(tcp(1, 1)) }, Yes, "", []string{"tcp/1"}},
		{"perhaps nothing", func(r *Rules) { r.MaybeAllow(Ports{}, PrefixList) }, No, "", nil},
	} {
		var r Rules
		c.rules(&r)
		check(t, c.name, r.Answer(), c.v, c.why, c.ports...)
	}
}

func TestSourceOf(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		cidr   string
		family Family
		want   Source
	}{
		{"0.0.0.0/0", IPv4, Everyone},
		{"::/0", IPv6, Everyone},
		{"0.0.0.0/1", IPv4, Unclear},
		{"128.0.0.0/7", IPv4, Unclear},
		{"2000::/3", IPv6, Unclear},
		{"fc00::/7", IPv6, Narrow},
		{"10.0.0.0/8", IPv4, Narrow},
		{"203.0.113.0/24", IPv4, Narrow},
		{"2001:db8::/32", IPv6, Narrow},
		{"", IPv4, Unclear},
		{"nonsense", IPv4, Unclear},
		{"::/0", IPv4, Unclear},
		{"0.0.0.0/0", IPv6, Unclear},
	} {
		if got := SourceOf(c.cidr, c.family); got != c.want {
			t.Errorf("SourceOf(%q, %v) = %v, want %v", c.cidr, c.family, got, c.want)
		}
	}
}
