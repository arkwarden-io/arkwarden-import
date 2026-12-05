// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package permissions checks the permission templates' deny lists against
// what the clouds define.
package permissions

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/cloud-copilot/iam-data-go/iamdata"
)

// dataReadName matches the names of the actions that read what a resource
// stores, not how it is configured: the verbs and objects the AWS deny list
// already names (Decrypt, ReceiveMessage, GetObject, GetItem, GetRecords,
// GetSecretValue, GetLogEvents, GetMedia, Select), and the same names on
// services it doesn't list yet. Searches, previews and Get actions of
// configuration (GetObjectAcl, GetFunction) are not data reads by name.
var dataReadName = regexp.MustCompile(`^(` +
	`Decrypt|ReceiveMessage|Select|Scan|Query|Retrieve|ReadData(ViaQuery)?|ReadResource|Download[A-Za-z]*|` +
	`(Batch)?Get(Objects?|ObjectVersion|ObjectAnnotation|ObjectVersionAnnotation|Items?|Records?|SecretValues?|` +
	`LogEvents|LogRecord|Media|Clips?|Content|Contents|Document|Blob|Messages?|Shadow|Transcript|` +
	`QueryResults|StatementResult|Password[A-Za-z]*)` +
	`)$`)

// notDataRead lists the actions dataReadName matches that the AWS deny list
// leaves alone, each with why: they read configuration, public data or
// metadata, or the list's documentation (docs/permissions.md) names them as
// reads the read-only role needs. Add to it only after reading what the
// action returns.
var notDataRead = map[string]string{
	"cassandra:Select":                                        "Amazon Keyspaces lists tables through its system tables, which the importer reads",
	"elemental-activations:DownloadKickstart":                 "AWS's software, not customer data",
	"elemental-activations:DownloadSoftware":                  "AWS's software, not customer data",
	"elemental-support-content:Query":                         "AWS's support articles",
	"iot-device-tester:DownloadTestSuite":                     "AWS's test suite",
	"trustedadvisor:DownloadRisk":                             "Trusted Advisor's own findings, not customer data",
	"migrationhub-orchestrator:GetMessage":                    "a workflow's status messages",
	"migrationhub-strategy:GetMessage":                        "an assessment's status messages",
	"sms:GetMessages":                                         "a replication job's status messages",
	"ssm:GetDocument":                                         "an SSM document's content is configuration, which aws_ssm_document imports",
	"imagebuilder:GetImage":                                   "an image's configuration",
	"amplifygen3:GetFile":                                     "an app's source file",
	"aws-external-anthropic:GetFile":                          "a file's metadata",
	"tax:GetDocument":                                         "a tax registration's document",
	"internetmonitor:GetQueryResults":                         "network measurements, not customer data",
	"lookoutmetrics:GetSampleData":                            "a sample of a detector's source data",
	"sagemaker-mlflow:GetDownloadURIForModelVersionArtifacts": "a link to a model artifact, as lambda:GetFunction gives one to code",
	"workdocs:GetDocument":                                    "a document's metadata and link",
	// Doubtful: left allowed until someone decides they are data reads.
	"iq:DownloadAttachment":         "doubtful: a presigned link to a chat attachment",
	"support:DownloadAttachment":    "doubtful: a presigned link to a support case attachment",
	"qbusiness:GetMedia":            "doubtful: the media of a system message",
	"wisdom:GetContent":             "doubtful: knowledge content and a presigned link to it",
	"s3:GetObjectAnnotation":        "doubtful: an annotation on an object, not its content",
	"s3:GetObjectVersionAnnotation": "doubtful: an annotation on an object version, not its content",
}

// deniedAWS returns the AWS deny list's actions.
func deniedAWS(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile("../../permissions/aws/deny-data-reads.json")
	if err != nil {
		t.Fatal(err)
	}
	var policy struct {
		Statement []struct {
			Effect string
			Action []string
		}
	}
	if err := json.Unmarshal(b, &policy); err != nil {
		t.Fatal(err)
	}
	denied := map[string]bool{}
	for _, s := range policy.Statement {
		if s.Effect != "Deny" {
			continue
		}
		for _, a := range s.Action {
			denied[a] = true
		}
	}
	if len(denied) == 0 {
		t.Fatal("permissions/aws/deny-data-reads.json denies no action")
	}
	return denied
}

// TestAWSDenyListCoversDataReads fails when AWS defines a data read the
// deny list doesn't name, which ReadOnlyAccess would allow. The actions
// come from the iam-data-go module, pinned in go.mod, so the test reads no
// network and a newer release of the module is what finds new actions: when
// it does, add each data read to permissions/aws/deny-data-reads.json, or
// to notDataRead with why it isn't one.
func TestAWSDenyListCoversDataReads(t *testing.T) {
	t.Parallel()
	denied := deniedAWS(t)
	services, err := iamdata.ServiceKeys()
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, service := range services {
		names, err := iamdata.ActionsForService(service)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if !dataReadName.MatchString(name) {
				continue
			}
			action := service + ":" + name
			details, err := iamdata.ActionDetails(service, name)
			if err != nil {
				t.Fatal(err)
			}
			if denied[action] {
				continue
			}
			if _, ok := notDataRead[action]; ok {
				continue
			}
			missing = append(missing, fmt.Sprintf("%s\t%s", action, details.Description))
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("permissions/aws/deny-data-reads.json doesn't deny %d data reads AWS defines (deny each, or list it in notDataRead with why it isn't one):\n%s",
			len(missing), strings.Join(missing, "\n"))
	}
	// An entry the list denies now is stale.
	for action, why := range notDataRead {
		if denied[action] {
			t.Errorf("notDataRead lists %s (%s), which the deny list denies now: drop it", action, why)
		}
	}
}
