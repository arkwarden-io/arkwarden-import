// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/go-version"
)

func TestModuleImportsReason(t *testing.T) {
	t.Parallel()
	for v, supported := range map[string]bool{"1.15.9": false, "1.16.0": false, "1.16.1-rc1": false, "1.16.1": true, "1.16.6": true, "1.17.0": true} {
		got := moduleImportsReason("terraform", version.Must(version.NewVersion(v)))
		if (got == "") != supported {
			t.Errorf("terraform %s: reason %q, want supported=%v", v, got, supported)
		}
	}
}

func TestModuleImportsUnsupportedOnTofu(t *testing.T) {
	t.Parallel()
	got, err := TofuBinary.ModuleImportsUnsupported(context.Background(), "/does/not/run")
	if err != nil || !strings.Contains(got, "root module only") {
		t.Errorf("tofu: reason %q, err %v", got, err)
	}
}
