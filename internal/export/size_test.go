// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// writeEstate writes an output directory of n resources of eight types over
// ten scopes, as an estate looks on a real account: ARNs for IDs, a name
// each, and five tags of the length people give them. Imported resources are
// the first half of each scope; the rest are listed only.
func writeEstate(tb testing.TB, n, extraTags int) string {
	tb.Helper()
	out := tb.TempDir()
	r := &report.Report{}
	r.Tool = report.Component{Name: "arkwarden-import", Version: "v0.1.0"}
	r.Engine = report.Component{Name: "terraform", Version: "1.17.0"}
	r.Provider = report.Provider{Source: "hashicorp/aws", Constraint: "~> 6.0"}
	types := []struct{ service, typ, arn string }{
		{"sqs", "aws_sqs_queue", "arn:aws:sqs:eu-west-2:%s:orders-queue-%d-%d"},
		{"sns", "aws_sns_topic", "arn:aws:sns:eu-west-2:%s:payments-topic-%d-%d"},
		{"s3", "aws_s3_bucket", "arn:aws:s3:::acme-payments-prod-logs-%[2]d-%[3]d%.0[1]s"},
		{"lambda", "aws_lambda_function", "arn:aws:lambda:eu-west-2:%s:function:order-processor-%d-%d"},
		{"ec2", "aws_security_group", "sg-%.0[1]s%016x%.0[3]d"},
		{"ec2", "aws_subnet", "subnet-%.0[1]s%016x%.0[3]d"},
		{"iam", "aws_iam_role", "arn:aws:iam::%s:role/service-role/app-role-%d-%d"},
		{"dynamodb", "aws_dynamodb_table", "arn:aws:dynamodb:eu-west-2:%s:table/sessions-%d-%d"},
	}
	const scopes = 10
	records := make([][]map[string]any, scopes)
	for s := range scopes {
		account := fmt.Sprintf("1234567890%02d", s)
		sc := fmt.Sprintf("aws/%s/eu-west-2", account)
		d := report.Directory{Path: sc, Scope: sc}
		for i := range n / scopes {
			t := types[i%len(types)]
			id := fmt.Sprintf(t.arn, account, s, i)
			rec := map[string]any{
				"service": t.service, "provider": "aws", "type": t.typ, "id": id, "name": fmt.Sprintf("%s-%d-%d", t.service, s, i),
				"tags": map[string]string{
					"Name": fmt.Sprintf("%s-%d-%d", t.service, s, i), "Environment": "production", "Owner": "platform-engineering@example.com",
					"CostCenter": "cc-4821", "Application": "order-management",
				},
			}
			for k := range extraTags {
				rec["tags"].(map[string]string)[fmt.Sprintf("team-label-%d", k)] = fmt.Sprintf("value-of-label-number-%d-for-%s", k, t.service)
			}
			records[s] = append(records[s], rec)
			if i%2 == 0 {
				d.Imported = append(d.Imported, report.Resource{Address: fmt.Sprintf("%s.r_%d", t.typ, i), ID: id})
			}
		}
		r.Directories = append(r.Directories, d)
		r.AddDiscovered(sc, n/scopes)
	}
	r.Finish(map[string]int{"aws_sqs_queue": n}, nil, false)
	if err := r.WriteFiles(out); err != nil {
		tb.Fatal(err)
	}
	dir := filepath.Join(out, inventoryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		tb.Fatal(err)
	}
	for s, recs := range records {
		content, err := json.Marshal(map[string]any{
			"version": 2, "provider": "aws", "scope": fmt.Sprintf("aws/1234567890%02d/eu-west-2", s), "services": []string{"sqs"}, "records": recs,
		})
		if err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("aws-%02d.json", s)), content, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	return out
}

// uploadCaps reads the limits action/control-plane.sh sends no more than,
// from the script, so that the test and the script can't disagree.
func uploadCaps(t *testing.T) (gzipped, plain int) {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "..", "action", "control-plane.sh"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) int {
		m := regexp.MustCompile(`(?m)^` + name + `=([0-9]+)$`).FindSubmatch(script)
		if m == nil {
			t.Fatalf("control-plane.sh sets no %s", name)
		}
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return read("max_gzip_bytes"), read("max_plain_bytes")
}

// gzipped returns the size of content gzipped as the action sends it.
func gzipped(t *testing.T, content []byte) int {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Len()
}

// The documents of a 5,000-resource estate (the size docs/performance.md
// measures) fit what the action uploads: 2 MB gzipped and 128 MB plain, as
// control-plane.sh checks them. -v prints the sizes.
func TestDocumentsOfAFiveThousandResourceEstateFitTheUploadCaps(t *testing.T) {
	out := writeEstate(t, 5000, 0)
	capGzip, capPlain := uploadCaps(t)
	for _, document := range []string{DocInventory, DocOCSFInventory, DocGraph, DocRun} {
		content := build(t, Options{Out: out, Document: document})
		z := gzipped(t, content)
		t.Logf("%-15s %9d bytes, %8d gzipped", document, len(content), z)
		if z > capGzip || len(content) > capPlain {
			t.Errorf("%s: %d bytes plain, %d gzipped; the action sends at most %d plain and %d gzipped", document, len(content), z, capPlain, capGzip)
		}
	}
}

// More tags to a resource cost the plain cap first, not the gzipped one:
// the OCSF inventory is the largest document and compresses about 90 to 1.
// This measures 15 more tags to each resource and only reports it (-v).
func TestOCSFInventorySizeWithManyTags(t *testing.T) {
	if !testing.Verbose() {
		t.Skip("a measurement, shown with -v")
	}
	out := writeEstate(t, 5000, 15)
	content := build(t, Options{Out: out, Document: DocOCSFInventory})
	t.Logf("%s with 20 tags to a resource: %d bytes, %d gzipped", DocOCSFInventory, len(content), gzipped(t, content))
}
