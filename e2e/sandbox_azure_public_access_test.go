// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && sandbox && (!minimal || azure)

package e2e

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resourcegraph/armresourcegraph"
	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// TestSandboxAzurePublicAccess creates testdata/sandbox/azure-public,
// virtual machines of which some are open to everyone and the others are
// not, in the estate's resource group of a real subscription as the fixture
// identity, and checks what discover azure --check-public-access answers as
// the read-only identity, once with every service and once with
// resource_graph, which lists the machines, alone. TCP connections from
// where the test runs then prove that the answers it expects are true. The
// sandbox-azure workflow runs it (estate=public); see e2e/README.md.
func TestSandboxAzurePublicAccess(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	s := newAzureSandbox(ctx, t)

	estate := seedSandbox(ctx, t, "azure-public", s.fixtureDir, s.execPath, s.plugins,
		map[string]string{"ARM_CLIENT_ID": s.fixtureClientID},
		"suffix="+s.engineName, "resource_group="+s.resourceGroup)
	// Terraform prints the public addresses as it creates and destroys them.
	estate.tf.SetStdout(io.Discard)
	created := estate.apply(ctx, t)
	machines := sandboxAzurePublicMachines(t, created)
	s.waitForResourceGraphLinks(ctx, t, created)

	t.Setenv("ARM_CLIENT_ID", s.readonlyClientID)
	for _, run := range []struct{ name, services string }{
		{"every service", "*"},
		{"instance service alone", "resource_graph"},
	} {
		t.Run(run.name, func(t *testing.T) {
			out := filepath.Join(s.out, strings.ReplaceAll(run.name, " ", "-"))
			root := cli.NewCmdRoot()
			root.SetArgs([]string{
				"discover", "azure", "--pick=false", "--allow-partial", "--resource-group=" + s.resourceGroup, "--services=" + run.services,
				"--check-public-access", "--out=" + out, "--selection=" + filepath.Join(out, "selection.yaml"),
			})
			if err := root.ExecuteContext(ctx); importer.ExitCode(err) != report.ExitOK && importer.ExitCode(err) != report.ExitPartial {
				t.Fatal(err)
			}
			checkPublicAnswers(t, out, "azurerm_linux_virtual_machine", machines)
		})
	}
	checkReachable(ctx, t, machines, 5*time.Minute)
}

// sandboxAzurePublicMachines returns the virtual machines of the estate and
// what is true of each.
func sandboxAzurePublicMachines(t *testing.T, created []*tfjson.StateResource) []publicMachine {
	t.Helper()
	ids, addresses := map[string]string{}, map[string]string{}
	for _, r := range created {
		switch r.Type {
		case "azurerm_linux_virtual_machine":
			ids[r.Address], _ = r.AttributeValues["id"].(string)
		case "azurerm_public_ip":
			addresses[r.Address], _ = r.AttributeValues["ip_address"].(string)
		}
	}
	machine := func(name, verdict string) publicMachine {
		m := publicMachine{
			name: name, verdict: verdict,
			id:      ids[`azurerm_linux_virtual_machine.main["`+name+`"]`],
			address: addresses[`azurerm_public_ip.main["`+name+`"]`],
		}
		if m.id == "" || m.address == "" && name != "private" {
			t.Fatalf("%s: the estate has no machine or no public address for it", name)
		}
		return m
	}

	nic := machine("nic_allowed", "yes")
	nic.ports, nic.open = []string{"tcp/8080", "tcp/8443"}, sandboxPublicPorts
	both := machine("both_allowed", "yes")
	both.ports, both.open, both.closed = []string{"tcp/8080"}, []int{8080}, []int{8443}
	private := machine("private", "no")
	noGroup := machine("no_group", "no")
	noGroup.closed = sandboxPublicPorts
	denied := machine("subnet_denied", "no")
	denied.closed = sandboxPublicPorts
	appliance := machine("appliance", "unknown")
	appliance.why, appliance.record = exposure.InspectionRoute, sandboxPublicPorts
	tag := machine("service_tag", "unknown")
	tag.why, tag.record = exposure.UnsupportedRule, sandboxPublicPorts

	return []publicMachine{nic, both, private, noGroup, denied, appliance, tag}
}

// waitForResourceGraphLinks waits, up to resourceGraphWait, for Resource
// Graph to show, on resourceGraphSettled polls in a row, what the check
// reads of created: each machine's interface, each interface's address and
// group, each group's rules, each route table's route and each subnet's
// group and route table. It lags behind Resource Manager, and an answer
// from an index without one of them would be another. It asks as the Azure
// CLI's sign-in, the fixture identity's.
func (s *azureSandbox) waitForResourceGraphLinks(ctx context.Context, t *testing.T, created []*tfjson.StateResource) {
	t.Helper()
	// want holds, by the ID of a row, what its properties must name, all
	// lower-case.
	want := map[string][]string{}
	link := func(holder, name any) {
		h, _ := holder.(string)
		n, _ := name.(string)
		if h == "" || n == "" {
			t.Fatal("the estate's state lacks an ID to wait for")
		}
		h = strings.ToLower(h)
		want[h] = append(want[h], strings.ToLower(n))
	}
	before := func(id any, part string) string {
		s, _ := id.(string)
		holder, _, _ := strings.Cut(s, part)
		return holder
	}
	for _, r := range created {
		v := r.AttributeValues
		switch r.Type {
		case "azurerm_linux_virtual_machine":
			nics, _ := v["network_interface_ids"].([]any)
			for _, nic := range nics {
				link(v["id"], nic)
			}
		case "azurerm_network_interface":
			configs, _ := v["ip_configuration"].([]any)
			for _, c := range configs {
				config, _ := c.(map[string]any)
				link(v["id"], config["subnet_id"])
				if ip, _ := config["public_ip_address_id"].(string); ip != "" {
					link(v["id"], ip)
					link(ip, "static")
				}
			}
		case "azurerm_network_interface_security_group_association":
			link(v["network_interface_id"], v["network_security_group_id"])
		case "azurerm_network_security_rule":
			link(before(v["id"], "/securityRules/"), v["id"])
		case "azurerm_route":
			link(before(v["id"], "/routes/"), v["id"])
		case "azurerm_subnet_network_security_group_association":
			link(before(v["subnet_id"], "/subnets/"), v["network_security_group_id"])
		case "azurerm_subnet_route_table_association":
			link(before(v["subnet_id"], "/subnets/"), v["route_table_id"])
		}
	}
	credential, err := azidentity.NewAzureCLICredential(nil)
	if err != nil {
		t.Fatal(err)
	}
	client, err := armresourcegraph.NewClient(credential, nil)
	if err != nil {
		t.Fatal(err)
	}
	query := "resources | where subscriptionId =~ '" + s.subscriptionID + "' and resourceGroup =~ '" + s.resourceGroup + "' | project id, properties"
	start := time.Now()
	for seen := 0; ; {
		rows := map[string]string{}
		resp, err := client.Resources(ctx, armresourcegraph.QueryRequest{
			Query:         to.Ptr(query),
			Subscriptions: []*string{to.Ptr(s.subscriptionID)},
			Options: &armresourcegraph.QueryRequestOptions{
				ResultFormat: to.Ptr(armresourcegraph.ResultFormatObjectArray),
				Top:          to.Ptr[int32](1000),
			},
		}, nil)
		if err == nil {
			data, _ := resp.Data.([]any)
			for _, row := range data {
				obj, _ := row.(map[string]any)
				id, _ := obj["id"].(string)
				properties, err := json.Marshal(obj["properties"])
				if err != nil {
					t.Fatal(err)
				}
				rows[strings.ToLower(id)] = strings.ToLower(string(properties))
			}
		}
		var missing []string
		for holder, names := range want {
			for _, name := range names {
				if !strings.Contains(rows[holder], name) {
					// The last parts alone: an ID holds the subscription's.
					missing = append(missing, filepath.Base(holder)+" without "+filepath.Base(name))
				}
			}
		}
		slices.Sort(missing)
		if len(missing) == 0 {
			seen++
		} else {
			seen = 0
		}
		if seen >= resourceGraphSettled {
			break
		}
		if time.Since(start) >= resourceGraphWait {
			t.Fatalf("after %v, Resource Graph lacks %v (error %v)", resourceGraphWait, missing, err != nil)
		}
		t.Logf("waiting for Resource Graph: %v", missing)
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(resourceGraphPoll):
		}
	}
	t.Logf("Resource Graph finds the estate after %v", time.Since(start).Round(time.Second))
}
