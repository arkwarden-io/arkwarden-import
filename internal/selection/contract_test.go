// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

const contractPath = "testdata/import-ignore.json"

// The cases ArkWarden Cloud keeps too (contracts/import-ignore.json): what
// its answer leaves out of a listing, and what it doesn't.
func TestIgnoreContract(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name, Provider, ListedAccount string
			Ignored                       Ignored
			Inventory                     []struct {
				Account, Type, UID string
				Alt                *string
				Match              bool
			}
		}
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) == 0 {
		t.Fatal("no cases")
	}
	clouds := map[string]string{"AWS": "aws", "Azure": "azure", "GCP": "google"}
	for _, c := range doc.Cases {
		entry := c.Ignored
		entry.Provider, entry.Account = c.Provider, c.ListedAccount
		answer, err := json.Marshal(map[string]any{"version": 1, "resources": []Ignored{entry}, "next": nil})
		if err != nil {
			t.Fatal(err)
		}
		list, err := parseIgnore(answer)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		for _, row := range c.Inventory {
			account := row.Account
			if account == "" {
				account = c.ListedAccount
			}
			// A listing knows the import ID, and an AWS resource's ARN.
			id, attrs := row.UID, map[string]string(nil)
			if row.Alt != nil {
				id = *row.Alt
				if c.Provider == "AWS" {
					attrs = map[string]string{"arn": row.UID}
				}
			}
			// Listed in the region the row's ARN names, or the entry's.
			region := arnRegion(row.UID)
			if region == "" {
				region = arnRegion(entry.ID)
			}
			if region == "" {
				region = "r1"
			}
			scope := clouds[c.Provider] + "/" + account + "/" + region
			got := list.Of([]OwnedItem{item(scope, row.Type, id, nil, attrs)}, []string{"/subscriptions/"})
			if got[0] != row.Match {
				t.Errorf("%s: %s %s in %s: left out %v, want %v", c.Name, row.Type, row.UID, account, got[0], row.Match)
			}
		}
	}
}

func TestIgnoreContractIsTheCloudsCopy(t *testing.T) {
	t.Parallel()
	theirs, err := os.ReadFile(filepath.Join("..", "..", "..", "arkwarden-cloud", "contracts", "import-ignore.json"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("../arkwarden-cloud isn't checked out")
	}
	if err != nil {
		t.Fatal(err)
	}
	ours, err := os.ReadFile(contractPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ours, theirs) {
		t.Errorf("%s differs from ../arkwarden-cloud/contracts/import-ignore.json", contractPath)
	}
}
