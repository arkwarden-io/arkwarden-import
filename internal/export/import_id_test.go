// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// A resource whose import ID isn't the ID its lister found is one resource
// in the inventory, with the name and tags the saved inventory has, the
// outcome the report has and the findings about it, whichever of the two
// IDs the saved record carries: the report and the findings know it by its
// import ID, so the record is keyed by that, and by the lister's only where
// it has no import ID (an inventory saved before it was recorded, or a
// resource Terraform can't import).
func TestInventoryJoinsByImportID(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, typ, address string
		// listerID and importID are the IDs of the saved record, importID
		// "" for a record without one; reportID is the ID the report has.
		listerID, importID, reportID string
	}{
		{"ECS service", "aws_ecs_service", "aws_ecs_service.web", "arn:aws:ecs:eu-west-2:123456789012:service/prod/web", "prod/web", "prod/web"},
		{"Lambda permission", "aws_lambda_permission", "aws_lambda_permission.s3", "fn:AllowS3", "fn/AllowS3", "fn/AllowS3"},
		{"Route 53 record", "aws_route53_record", "aws_route53_record.www", "rec-www", "Z1_www.example.com_A", "Z1_www.example.com_A"},
		{"a record saved without its import ID", "aws_ecs_service", "aws_ecs_service.web", "prod/web", "", "prod/web"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := t.TempDir()
			r := &report.Report{}
			r.Tool = report.Component{Name: "arkwarden-import", Version: "v0.1.0"}
			r.Directories = []report.Directory{{
				Path:     "aws/123456789012/eu-west-2",
				Scope:    scope,
				Imported: []report.Resource{{Address: tc.address, ID: tc.reportID}},
			}}
			r.Findings = []report.Finding{{Root: "aws/123456789012/eu-west-2", Type: tc.typ, ID: tc.reportID, Scope: scope, Scanner: "trivy", Rule: "AVD-1", Severity: "high"}}
			r.AddDiscovered(scope, 1)
			r.Finish(map[string]int{tc.typ: 1}, nil, false)
			if err := r.WriteFiles(out); err != nil {
				t.Fatal(err)
			}
			record := map[string]any{"service": "svc", "provider": "aws", "type": tc.typ, "id": tc.listerID, "name": "listed-name", "tags": map[string]string{keepTagKey: keepTagValue}}
			if tc.importID != "" {
				record["import_id"] = tc.importID
			}
			content, err := json.Marshal(map[string]any{"version": 2, "provider": "aws", "scope": scope, "services": []string{"svc"}, "records": []any{record}})
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(out, inventoryDir)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "aws-0123456789abcdef.json"), content, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, inventoryListFile), []byte("aws-0123456789abcdef.json\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			doc := decodeInventory(t, build(t, Options{Out: out, Document: DocInventory}))
			if len(doc.Resources) != 1 {
				t.Fatalf("%d resources, want 1: %+v", len(doc.Resources), doc.Resources)
			}
			res := doc.Resources[0]
			if res.ID != tc.reportID || res.Name != "listed-name" || res.Tags[keepTagKey] != keepTagValue {
				t.Errorf("resource %+v: want ID %q with the inventory's name and tags", res, tc.reportID)
			}
			if res.Findings == nil || res.Findings.Total != 1 {
				t.Errorf("findings %+v, want the one about it", res.Findings)
			}
		})
	}
}
