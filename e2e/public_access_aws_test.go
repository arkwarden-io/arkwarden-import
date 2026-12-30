// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
)

// TestAWSPublicAccess checks the wiring of --check-public-access against the
// emulator, not its answers, which real accounts must prove: discover runs
// with it and logs counts.
func TestAWSPublicAccess(t *testing.T) {
	localAWS(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	out := t.TempDir()
	var err error
	logged := logDuring(func() {
		root := cli.NewCmdRoot()
		root.SetArgs([]string{"discover", "aws", "--regions=us-east-1", "--services=ec2_instance", "--check-public-access", "--out=" + out, "--selection=" + filepath.Join(out, "selection.yaml")})
		err = root.ExecuteContext(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged, "Public access: ") || !strings.Contains(logged, " unknown (details: .arkwarden-import/exposure/).") {
		t.Errorf("no counts in the log:\n%s", logged)
	}
}
