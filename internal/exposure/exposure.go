// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package exposure says whether a resource is open to everyone on the
// internet, for --check-public-access: the answer, yes, no or unknown, the
// ports, the combination rules every cloud's evaluator uses, and the
// private file the answers are kept in. It knows no cloud.
//
// An Answer holds the ports proven open and those that may be open. It is
// no only when it is proven that none may be, and its zero value is
// unknown, so that what was not read never reads as no.
//
// An evaluator builds one Answer for each layer of a path (an address, a
// route, a filter), joins the layers with AllOf, and joins the paths (one
// for each interface and Family) with AnyOf.
package exposure

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"
)

// Verdict is whether a resource is open to everyone. The zero value is
// Unknown.
type Verdict uint8

// The verdicts.
const (
	Unknown Verdict = iota
	No
	Yes
)

// String returns "yes", "no" or "unknown".
func (v Verdict) String() string {
	switch v {
	case Yes:
		return "yes"
	case No:
		return "no"
	}
	return "unknown"
}

// Reason is why an answer is unknown. It is kept in the private file only,
// and is never exported.
type Reason string

// The reasons.
const (
	Stopped         Reason = "stopped"
	NotRead         Reason = "not_read"
	LoadBalancer    Reason = "load_balancer"
	InspectionRoute Reason = "inspection_route"
	PrefixList      Reason = "prefix_list"
	AdminRule       Reason = "admin_rule"
	UnsupportedRule Reason = "unsupported_rule"
)

// Family is an address family. Each is evaluated apart.
type Family uint8

// The address families.
const (
	IPv4 Family = iota
	IPv6
)

// Protocol is a protocol with ports. No other counts: ICMP alone does not
// make a resource public.
type Protocol uint8

// The protocols.
const (
	TCP Protocol = iota
	UDP
	protocols
)

var protocolNames = [protocols]string{"tcp", "udp"}

const maxPort = 65535

// span is a range of ports, both ends included.
type span struct{ from, to int }

// Ports is a set of ports of each protocol. The zero value is empty. Its
// methods return new sets and change neither operand.
type Ports struct {
	// Each list is sorted, and its spans neither overlap nor touch.
	spans [protocols][]span
}

// PortRange returns the ports from to to of protocol; a negative from
// stands for every port.
func PortRange(protocol Protocol, from, to int) Ports {
	if from < 0 {
		from, to = 0, maxPort
	}
	var p Ports
	if to = min(to, maxPort); from <= to {
		p.spans[protocol] = []span{{from, to}}
	}
	return p
}

// AllPorts returns every port of every protocol.
func AllPorts() Ports {
	return PortRange(TCP, 0, maxPort).Union(PortRange(UDP, 0, maxPort))
}

// Empty reports whether the set has no port.
func (p Ports) Empty() bool {
	return len(p.spans[TCP]) == 0 && len(p.spans[UDP]) == 0
}

// Union returns the ports in either set.
func (p Ports) Union(o Ports) Ports {
	var u Ports
	for i := range u.spans {
		all := slices.Concat(p.spans[i], o.spans[i])
		slices.SortFunc(all, func(a, b span) int { return cmp.Compare(a.from, b.from) })
		for _, s := range all {
			if n := len(u.spans[i]); n > 0 && s.from <= u.spans[i][n-1].to+1 {
				u.spans[i][n-1].to = max(u.spans[i][n-1].to, s.to)
				continue
			}
			u.spans[i] = append(u.spans[i], s)
		}
	}
	return u
}

// Intersect returns the ports in both sets.
func (p Ports) Intersect(o Ports) Ports {
	return p.Subtract(p.Subtract(o))
}

// Subtract returns the ports of p that are not in o.
func (p Ports) Subtract(o Ports) Ports {
	var d Ports
	for i := range d.spans {
		for _, s := range p.spans[i] {
			for _, cut := range o.spans[i] {
				if cut.to < s.from || cut.from > s.to {
					continue
				}
				if cut.from > s.from {
					d.spans[i] = append(d.spans[i], span{s.from, cut.from - 1})
				}
				s.from = cut.to + 1
			}
			if s.from <= s.to {
				d.spans[i] = append(d.spans[i], s)
			}
		}
	}
	return d
}

// full reports whether the set is every port of every protocol.
func (p Ports) full() bool {
	for _, s := range p.spans {
		if len(s) != 1 || s[0] != (span{0, maxPort}) {
			return false
		}
	}
	return true
}

// Strings returns the set as ranges, such as tcp/22 and udp/500-4500, TCP
// first, "all" for every port of every protocol, and nil when empty.
func (p Ports) Strings() []string {
	if p.full() {
		return []string{"all"}
	}
	var out []string
	for i, spans := range p.spans {
		for _, s := range spans {
			r := protocolNames[i] + "/" + strconv.Itoa(s.from)
			if s.to != s.from {
				r += "-" + strconv.Itoa(s.to)
			}
			out = append(out, r)
		}
	}
	return out
}

// Answer is what is known of who can reach something from anywhere. The
// zero value is unknown.
type Answer struct {
	// read says open and may hold what was found; without it nothing is
	// ruled out.
	read bool
	// open are the ports proven open to everyone; may, which holds them,
	// those that may be.
	open, may Ports
	why       Reason
}

// Open is proof that ports are open to everyone; with none, it is Closed.
func Open(ports Ports) Answer { return Answer{read: true, open: ports, may: ports} }

// Closed is proof that nothing lets everyone in. Return it only for what
// was read and understood.
func Closed() Answer { return Answer{read: true} }

// Unsure is what was not read or not understood.
func Unsure(why Reason) Answer { return Answer{read: true, may: AllPorts(), why: why} }

func (a Answer) known() Answer {
	if a.read {
		return a
	}
	return Unsure(NotRead)
}

// Verdict is yes when a port is proven open, no when it is proven that
// none can be, and else unknown.
func (a Answer) Verdict() Verdict {
	switch a = a.known(); {
	case !a.open.Empty():
		return Yes
	case !a.may.Empty():
		return Unknown
	}
	return No
}

// Ports are the ports proven open.
func (a Answer) Ports() Ports { return a.open }

// Why is the reason of an unknown answer, "" for any other.
func (a Answer) Why() Reason {
	if a.Verdict() != Unknown {
		return ""
	}
	return a.known().why
}

// unsure reports whether some port may be open that is not proven so.
func (a Answer) unsure() bool { return !a.may.Subtract(a.open).Empty() }

// AnyOf combines paths, each of which reaches the resource on its own: any
// yes is yes, else any unknown is unknown, else no. Of no path at all it
// is unknown.
func AnyOf(paths ...Answer) Answer {
	return combine(paths, Ports.Union)
}

// AllOf combines the layers of one path, each of which must let the traffic
// through: a port is open when every layer opens it, and one closed layer
// proves no. Of no layer at all it is unknown.
func AllOf(layers ...Answer) Answer {
	return combine(layers, Ports.Intersect)
}

func combine(answers []Answer, join func(Ports, Ports) Ports) Answer {
	if len(answers) == 0 {
		return Unsure(NotRead)
	}
	out := answers[0].known()
	for i, a := range answers {
		a = a.known()
		if i > 0 {
			out.open, out.may = join(out.open, a.open), join(out.may, a.may)
		}
		if out.why == "" && a.unsure() {
			out.why = a.why
		}
	}
	return out
}

// Rules evaluates one filter's inbound rules, for one family. Only rules
// whose source is everyone say anything; narrower ones are not passed in.
// The zero value lets nothing in, as a filter does without rules.
//
// Where the first rule that matches wins, call the methods in the order the
// filter reads its rules, with Allow, Deny and, for a rule not understood,
// Unsure. Where rules only allow, use Allow and MaybeAllow.
type Rules struct {
	open, maybe, decided Ports
	why                  Reason
}

// Allow lets everyone in on the ports no earlier rule decided.
func (r *Rules) Allow(ports Ports) {
	r.open = r.open.Union(ports.Subtract(r.decided))
	r.decided = r.decided.Union(ports)
}

// Deny keeps everyone out of the ports no earlier rule decided.
func (r *Rules) Deny(ports Ports) {
	r.decided = r.decided.Union(ports)
}

// MaybeAllow is a rule that may let everyone in, and never keeps anyone
// out.
func (r *Rules) MaybeAllow(ports Ports, why Reason) {
	ports = ports.Subtract(r.decided)
	if ports.Empty() {
		return
	}
	r.maybe = r.maybe.Union(ports)
	r.why = cmp.Or(r.why, why)
}

// Unsure is a rule that may let in or keep out the ports no earlier rule
// decided: no later rule settles them.
func (r *Rules) Unsure(ports Ports, why Reason) {
	r.MaybeAllow(ports, why)
	r.decided = r.decided.Union(ports)
}

// Answer is what the rules together let in from anywhere.
func (r *Rules) Answer() Answer {
	return Answer{read: true, open: r.open, may: r.open.Union(r.maybe), why: r.why}
}

// Source is who a rule's address range covers. The zero value is Unclear.
type Source uint8

// The sources.
const (
	// Unclear is a range that is not everyone and too wide to be taken for
	// a few, or one that can't be read.
	Unclear Source = iota
	// Everyone is a range of prefix length 0.
	Everyone
	// Narrow is a range that lets only some in.
	Narrow
)

// uniqueLocal is the private IPv6 range, the only one wider than a /8.
var uniqueLocal = netip.MustParsePrefix("fc00::/7")

// SourceOf says who cidr, a range of family, covers.
func SourceOf(cidr string, family Family) Source {
	p, err := netip.ParsePrefix(cidr)
	switch {
	case err != nil || p.Addr().Is4() != (family == IPv4):
		return Unclear
	case p.Bits() == 0:
		return Everyone
	case p.Bits() >= 8, p.Bits() >= uniqueLocal.Bits() && uniqueLocal.Contains(p.Addr()):
		return Narrow
	}
	return Unclear
}

// Finding is the answer for one listed resource.
type Finding struct {
	// Type is its Terraform type, and ID the ID its lister found.
	Type, ID string
	Answer   Answer
}
