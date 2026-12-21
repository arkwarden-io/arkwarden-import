// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// cloudAccount is one cloud account, subscription or project a document is
// about: the provider as the OCSF inventory names it, and the ID the
// inventory's events carry as cloud.account.uid. The run, the gate and the
// drift summary name theirs, so that a control plane can hold every one of
// them to the plan's limit on cloud accounts, as it holds the inventory's.
type cloudAccount struct {
	Provider   string `json:"provider"`
	AccountUID string `json:"account_uid"`
}

// errNoAccount is the failure of a document that would name no cloud account:
// the schemas want at least one, so nothing is written for it.
var errNoAccount = errors.New("it names no cloud account")

// accountSet gathers distinct accounts.
type accountSet map[cloudAccount]bool

// addScope adds the account of a scope such as aws/123456789012/eu-west-2;
// a scope that names none (a provider that can't say) adds nothing.
func (s accountSet) addScope(scope string) {
	cloud, _, _ := strings.Cut(scope, "/")
	if account, _ := scopeParts(scope); account != "" {
		if provider := providerOfDir(cloud); provider != "" {
			s[cloudAccount{Provider: provider, AccountUID: account}] = true
		}
	}
}

// addPath adds the account of a root's path in the output directory, which
// runs <cloud>/<account>/<region>, below envs/<env>/ for an environment's
// own root.
func (s accountSet) addPath(path string) {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i, part := range parts {
		if providerOfDir(part) == "" || i+1 >= len(parts) {
			continue
		}
		s[cloudAccount{Provider: providerOfDir(part), AccountUID: parts[i+1]}] = true
		return
	}
}

// sorted returns the accounts by provider and ID, so the same run says the same
// thing every time; or errNoAccount.
func (s accountSet) sorted() ([]cloudAccount, error) {
	if len(s) == 0 {
		return nil, errNoAccount
	}
	accounts := make([]cloudAccount, 0, len(s))
	for a := range s {
		accounts = append(accounts, a)
	}
	slices.SortFunc(accounts, func(a, b cloudAccount) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.AccountUID, b.AccountUID))
	})
	return accounts, nil
}

// providerOfDir names a cloud as the OCSF inventory's cloud.provider does,
// from the first part of a scope or of a root's path; "" for any other.
func providerOfDir(cloud string) string {
	switch cloud {
	case "aws":
		return "AWS"
	case "azure", "azurerm":
		return "Azure"
	case "google", "gcp":
		return "GCP"
	}
	return ""
}

// reportAccounts are the accounts an import's report is of: those whose scopes
// it counted, listed, generated roots for, or left resources out of.
func reportAccounts(r *report.Report) ([]cloudAccount, error) {
	set := accountSet{}
	for _, s := range r.Scopes {
		set.addScope(s.Scope)
	}
	for _, l := range r.Listings {
		set.addScope(l.Scope)
	}
	for _, d := range r.Directories {
		set.addScope(d.Scope)
	}
	for _, e := range r.Excluded {
		set.addScope(e.Scope)
	}
	for _, f := range r.Findings {
		set.addScope(f.Scope)
	}
	accounts, err := set.sorted()
	if err != nil {
		return nil, fmt.Errorf("the report: %w", err)
	}
	return accounts, nil
}

// discoveredAccounts are the accounts the inventories discover saved are of.
func discoveredAccounts(d *discovery) ([]cloudAccount, error) {
	set := accountSet{}
	for _, scope := range d.scopes {
		set.addScope(scope)
	}
	for _, l := range d.resources {
		set.addScope(l.Scope)
	}
	accounts, err := set.sorted()
	if err != nil {
		return nil, fmt.Errorf("the saved inventories: %w", err)
	}
	return accounts, nil
}

// rootAccounts are the accounts of the roots drift or verify checked, from the
// report an import left in the output directory where it names the root's
// scope, else from the root's path.
func rootAccounts(out string, paths []string) ([]cloudAccount, error) {
	scopes := map[string]string{}
	if content, err := os.ReadFile(filepath.Join(out, report.Dir, reportFile)); err == nil {
		var r struct {
			Directories []struct {
				Path  string `json:"path"`
				Scope string `json:"scope"`
			} `json:"directories"`
		}
		if json.Unmarshal(content, &r) == nil {
			for _, d := range r.Directories {
				scopes[d.Path] = d.Scope
			}
		}
	}
	set := accountSet{}
	for _, path := range paths {
		if scope, ok := scopes[path]; ok && scope != "" {
			set.addScope(scope)
			continue
		}
		set.addPath(path)
	}
	accounts, err := set.sorted()
	if err != nil {
		return nil, fmt.Errorf("the checked roots: %w", err)
	}
	return accounts, nil
}
