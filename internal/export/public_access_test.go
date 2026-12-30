// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
)

func writeAnswers(t *testing.T, out, name string, f exposure.File) {
	t.Helper()
	f.Version = exposure.Version
	content, err := f.Encode()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, exposure.Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// publicLabelsOf returns the labels of the check on the resource uid.
func publicLabelsOf(t *testing.T, doc ocsfDoc, uid string) []string {
	t.Helper()
	var labels []string
	for _, l := range eventOf(t, doc, uid).Resources[0].Labels {
		if strings.HasPrefix(l, "public") {
			labels = append(labels, l)
		}
	}
	return labels
}

func TestOCSFInventoryPublicAccess(t *testing.T) {
	t.Parallel()
	out := writeOCSFOut(t, ocsfDir)
	opts := Options{Out: out, Document: DocOCSFInventory}
	off := build(t, opts)
	if bytes.Contains(off, []byte("public")) {
		t.Fatalf("a run without the check says:\n%s", off)
	}

	writeAnswers(t, out, "aws-1.json", exposure.File{Provider: "aws", Scope: scope, Records: []exposure.Record{
		{Type: "aws_s3_bucket", ID: "logs-bucket", Public: "yes", Ports: []string{"tcp/22", "tcp/8000-8100"}},
		{Type: "aws_vpc", ID: ocsfStateVPC, Public: "unknown", Why: exposure.Stopped},
		{Type: "aws_vpc", ID: ocsfModuleVPCID, Public: "no"},
	}})
	// The same ID in another scope is another resource.
	writeAnswers(t, out, "aws-2.json", exposure.File{Provider: "aws", Scope: "aws/123456789012/us-east-1", Records: []exposure.Record{
		{Type: "aws_vpc", ID: "vpc-default", Public: "yes", Ports: []string{"all"}},
	}})
	content := build(t, opts)
	doc := decodeOCSF(t, content)
	for uid, want := range map[string][]string{
		"logs-bucket":   {"public_check:1", "public:yes", "public_port:tcp/22", "public_port:tcp/8000-8100"},
		ocsfStateVPC:    {"public_check:1", "public:unknown"},
		ocsfModuleVPCID: {"public_check:1", "public:no"},
		"vpc-default":   {"public_check:1"},
	} {
		if got := publicLabelsOf(t, doc, uid); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", uid, got, want)
		}
	}
	if bytes.Contains(content, []byte("stopped")) || bytes.Contains(content, []byte("public_why")) {
		t.Errorf("the reason left the runner:\n%s", content)
	}

	// IDs hashed, the answers still join.
	opts.HashKey = []byte("0123456789abcdef0123456789abcdef")
	if hashed := build(t, opts); !bytes.Contains(hashed, []byte(`"public:yes"`)) || !bytes.Contains(hashed, []byte(`"public:no"`)) {
		t.Errorf("hashed IDs lose the answers:\n%s", hashed)
	}
}
