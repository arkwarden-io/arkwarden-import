// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && sandbox

package e2e

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
)

// What the public access sandbox tests of every cloud share: the answers a
// run of --check-public-access kept are compared with what the estate was
// built to be, and that with TCP connections from where the test runs,
// outside the cloud. No IP address is logged.

// publicMachine is a machine of an estate and what is true of it.
type publicMachine struct {
	// name is what the estate calls it, and id what the answers do.
	name, id string
	// verdict is "yes", "no" or "unknown"; ports are those of a yes, as the
	// answers write them, and why the reason of an unknown.
	verdict string
	ports   []string
	why     exposure.Reason
	// address is its public IPv4 address, "" when it has none. open are the
	// ports a connection to it must get through on, closed those it must
	// not.
	address      string
	open, closed []int
	// record are ports a connection is tried on and logged, without an
	// expectation, such as those of an unknown answer.
	record []int
}

// sandboxPublicPorts are the ports the listeners of the Azure and Google
// Cloud estates are on.
var sandboxPublicPorts = []int{8080, 8443}

// checkPublicAnswers compares the answers kept in the output directory out
// with each of machines, of the Terraform type typ. Machines that are not
// the estate's, such as others of the account, are not looked at.
func checkPublicAnswers(t *testing.T, out, typ string, machines []publicMachine) {
	t.Helper()
	files, err := exposure.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	records := map[string]exposure.Record{}
	for _, f := range files {
		for _, r := range f.Records {
			if r.Type == typ {
				// Azure keeps no one case of an ID.
				records[strings.ToLower(r.ID)] = r
			}
		}
	}
	for _, m := range machines {
		r, ok := records[strings.ToLower(m.id)]
		switch {
		case !ok:
			t.Errorf("%s (%s %s): no answer", m.name, typ, m.id)
		case r.Public != m.verdict || !slices.Equal(r.Ports, m.ports) || r.Why != m.why:
			t.Errorf("%s (%s %s): public %s, ports %v, why %q; want %s, %v, %q", m.name, typ, m.id, r.Public, r.Ports, r.Why, m.verdict, m.ports, m.why)
		default:
			t.Logf("%s: public %s, ports %v, why %q", m.name, r.Public, r.Ports, r.Why)
		}
	}
}

// What a connection attempt came to.
const (
	probeConnected = "connected"
	probeRefused   = "refused" // the machine was reached, nothing listens
	probeDropped   = "timed out"
	probeFailed    = "failed" // nothing is learnt
)

// probeTimeout is how long one connection attempt may take.
const probeTimeout = 5 * time.Second

// probe tries one TCP connection. It returns no error, whose message would
// name the address.
func probe(ctx context.Context, address string, port int) string {
	dialer := net.Dialer{Timeout: probeTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	var netErr net.Error
	switch {
	case err == nil:
		_ = conn.Close()
		return probeConnected
	case ctx.Err() != nil:
		return probeFailed
	case errors.Is(err, syscall.ECONNREFUSED):
		return probeRefused
	case errors.As(err, &netErr) && netErr.Timeout():
		return probeDropped
	}
	return probeFailed
}

// checkReachable proves the expectation of machines. The open ports come
// first, tried until boot has had the time to start their listeners: only
// then does a connection that doesn't get through say something. A closed
// port must drop every attempt, as a filtered one does; one that refuses
// was reached. A recorded port is tried once and logged.
func checkReachable(ctx context.Context, t *testing.T, machines []publicMachine, boot time.Duration) {
	t.Helper()
	deadline := time.Now().Add(boot)
	connected := 0
	for _, m := range machines {
		if len(m.open) > 0 && m.address == "" {
			t.Fatalf("%s: no public address to connect to", m.name)
		}
		for _, port := range m.open {
			for {
				got := probe(ctx, m.address, port)
				if got == probeConnected {
					t.Logf("%s: tcp/%d connected", m.name, port)
					connected++
					break
				}
				if time.Now().After(deadline) || ctx.Err() != nil {
					t.Fatalf("%s: tcp/%d: %s, want %s", m.name, port, got, probeConnected)
				}
				time.Sleep(probeTimeout)
			}
		}
	}
	if connected == 0 {
		t.Fatal("no open port to connect to first: the closed ones would prove nothing")
	}
	for _, m := range machines {
		if len(m.closed) > 0 && m.address == "" {
			t.Errorf("%s: no public address to probe", m.name)
			continue
		}
		for _, port := range m.closed {
			var got []string
			for range 3 {
				got = append(got, probe(ctx, m.address, port))
			}
			if slices.ContainsFunc(got, func(g string) bool { return g != probeDropped }) {
				t.Errorf("%s: tcp/%d: %s, want every attempt %s", m.name, port, strings.Join(got, ", "), probeDropped)
				continue
			}
			t.Logf("%s: tcp/%d %s", m.name, port, probeDropped)
		}
	}
	for _, m := range machines {
		if m.address == "" {
			continue
		}
		for _, port := range m.record {
			t.Logf("%s: tcp/%d %s (recorded, not expected)", m.name, port, probe(ctx, m.address, port))
		}
	}
}

// TestCheckProbe checks on the loopback, without a cloud, that probe tells
// a listener from none.
func TestCheckProbe(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if got := probe(context.Background(), "127.0.0.1", port); got != probeConnected {
		t.Errorf("with a listener: %s", got)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if got := probe(context.Background(), "127.0.0.1", port); got != probeRefused {
		t.Errorf("without one: %s", got)
	}
}
