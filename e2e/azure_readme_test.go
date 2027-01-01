// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || azure)

package e2e

import "testing"

// TestAzureReadme follows the README of an Azure root as written.
func TestAzureReadme(t *testing.T) {
	e := seedAzure(t)
	out := importAzure(t, e, "", "--all")
	followNextSteps(t, out, azureRoot(out), e.execPath, e.plugins)
}
