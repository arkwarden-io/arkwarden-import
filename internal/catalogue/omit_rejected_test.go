// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package catalogue_test

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

// TestOmitDropsWhatTheProviderRejects checks that the zero values the AWS
// provider rejects in what Terraform generates, which cost a validation
// round that is slow on many resources, are left out before the first
// plan, and that the same arguments stay where they hold a setting.
func TestOmitDropsWhatTheProviderRejects(t *testing.T) {
	t.Parallel()
	c, err := catalogue.Builtin("aws")
	if err != nil {
		t.Fatal(err)
	}
	omit := c.Omit(nil)
	for _, tc := range []struct {
		file string
		gone []string // patterns of lines that must not be left
		kept []string // patterns of lines that must stay
	}{
		{
			file: "aws_subnet.generated.tf",
			gone: []string{`enable_lni_at_device_index\s*=`, `(?m)^\s*map_customer_owned_ip_on_launch\s*=\s*false\n(?s:.*)resource "aws_subnet" "on_outpost"`},
			// The second subnet is on an Outpost, where all three are set.
			kept: []string{`outpost_arn\s*=\s*"arn:`, `customer_owned_ipv4_pool\s*=\s*"ipv4pool`, `(?s)on_outpost.*map_customer_owned_ip_on_launch\s*=\s*false`, `map_public_ip_on_launch\s*=\s*false`},
		},
		{
			file: "aws_sns_topic.generated.tf",
			gone: []string{`maximum_message_size`, `signature_version\s*=\s*0`},
			kept: []string{`signature_version\s*=\s*1`, `signature_version\s*=\s*2`, `content_based_deduplication\s*=\s*false`},
		},
	} {
		got := string(omitted(t, filepath.Join("testdata", "aws", tc.file), omit))
		for _, g := range tc.gone {
			if regexp.MustCompile(g).MatchString(got) {
				t.Errorf("%s: %q was not left out:\n%s", tc.file, g, got)
			}
		}
		for _, k := range tc.kept {
			if !regexp.MustCompile(k).MatchString(got) {
				t.Errorf("%s: %q was left out:\n%s", tc.file, k, got)
			}
		}
	}
}
