// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

const (
	backupPlanA      = "11111111-1111-4111-8111-111111111111"
	backupPlanB      = "22222222-2222-4222-8222-222222222222"
	backupSelectionA = "33333333-3333-4333-8333-333333333333"
	backupSelectionB = "44444444-4444-4444-8444-444444444444"
	backupSelectionC = "55555555-5555-4555-8555-555555555555"
)

// fakeBackup answers AWS Backup's lists: two pages of vaults, of plans, and
// of the first plan's selections. failing maps a path to the error code it
// gives instead.
func fakeBackup(t *testing.T, failing map[string]string) func(apiCall) string {
	return func(call apiCall) string {
		path := strings.TrimSuffix(call.Path, "/")
		if code := failing[path]; code != "" {
			return recordJSONError(code)
		}
		second := recordSecondPage(call)
		switch path {
		case "/backup-vaults":
			if got := call.Query.Get("vaultType"); got != "BACKUP_VAULT" {
				t.Errorf("listed vaults of type %q, want only the ones aws_backup_vault manages", got)
			}
			if second {
				return `{"BackupVaultList":[{"BackupVaultName":"archive"}]}`
			}
			return `{"BackupVaultList":[{"BackupVaultName":"Default"}],"NextToken":"` + nextPageToken + `"}`
		case "/backup/plans":
			if second {
				return `{"BackupPlansList":[{"BackupPlanId":"` + backupPlanB + `","BackupPlanName":"weekly"}]}`
			}
			return `{"BackupPlansList":[{"BackupPlanId":"` + backupPlanA + `","BackupPlanName":"daily"}],"NextToken":"` + nextPageToken + `"}`
		case "/backup/plans/" + backupPlanA + "/selections":
			if second {
				return `{"BackupSelectionsList":[{"BackupPlanId":"` + backupPlanA + `","SelectionId":"` + backupSelectionB + `","SelectionName":"volumes"}]}`
			}
			return `{"BackupSelectionsList":[{"BackupPlanId":"` + backupPlanA + `","SelectionId":"` + backupSelectionA + `","SelectionName":"databases"}],"NextToken":"` + nextPageToken + `"}`
		case "/backup/plans/" + backupPlanB + "/selections":
			return `{"BackupSelectionsList":[{"BackupPlanId":"` + backupPlanB + `","SelectionId":"` + backupSelectionC + `","SelectionName":"files"}]}`
		}
		return recordUnexpected(t, call)
	}
}

func recordedPlan(id, name string) recordedResource {
	return recordedResource{"aws_backup_plan", id, name, map[string]string{"name": name}}
}

func recordedSelection(id, name, planID, planName string) recordedResource {
	return recordedResource{"aws_backup_selection", id, name, map[string]string{"plan_id": planID, "plan_name": planName}}
}

// The lister records the vaults, and each plan followed by its selections
// with the plan they belong to, across pages.
func TestRecordBackupListsVaultsPlansAndSelections(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, fakeBackup(t, nil))

	resources, err := listChecked(ctx, t, &BackupLister{}, harvest.Settings{})
	if err != nil {
		t.Fatal(err)
	}

	assertRecorded(t, resources,
		recordedResource{"aws_backup_vault", "Default", "Default", nil},
		recordedResource{"aws_backup_vault", "archive", "archive", nil},
		recordedPlan(backupPlanA, "daily"),
		recordedSelection(backupSelectionA, "databases", backupPlanA, "daily"),
		recordedSelection(backupSelectionB, "volumes", backupPlanA, "daily"),
		recordedPlan(backupPlanB, "weekly"),
		recordedSelection(backupSelectionC, "files", backupPlanB, "weekly"),
	)
}

// A plan whose selections can't be read keeps the plan and everything else,
// and the listing reads as incomplete; a plan deleted since it was listed is
// left out, and is no failure.
func TestRecordBackupKeepsTheRestWhenSelectionsFail(t *testing.T) {
	t.Parallel()
	path := "/backup/plans/" + backupPlanA + "/selections"

	ctx := useFakeAPI(t, fakeBackup(t, map[string]string{path: "AccessDeniedException"}))
	resources, err := (&BackupLister{}).List(ctx, harvest.Settings{})
	if !harvest.IsPartial(err) || !strings.Contains(err.Error(), "the selections of backup plan daily") {
		t.Errorf("got error %v, want a partial one that names the plan", err)
	}
	assertRecorded(t, resources,
		recordedResource{"aws_backup_vault", "Default", "Default", nil},
		recordedResource{"aws_backup_vault", "archive", "archive", nil},
		recordedPlan(backupPlanA, "daily"),
		recordedPlan(backupPlanB, "weekly"),
		recordedSelection(backupSelectionC, "files", backupPlanB, "weekly"),
	)

	ctx = useFakeAPI(t, fakeBackup(t, map[string]string{path: "ResourceNotFoundException"}))
	resources, err = (&BackupLister{}).List(ctx, harvest.Settings{})
	if err != nil {
		t.Errorf("got error %v for a plan deleted since it was listed", err)
	}
	if slices.ContainsFunc(resources, func(r harvest.Resource) bool { return r.Observed.ID == backupPlanA }) {
		t.Error("recorded a plan that is gone")
	}
}

func TestRecordBackupReturnsErrors(t *testing.T) {
	t.Parallel()
	ctx := useFakeAPI(t, func(apiCall) string { return recordJSONError("AccessDeniedException") })

	assertRecordedError(t, listError(ctx, &BackupLister{}), "AccessDeniedException")
}

// The physical ID CloudFormation gives a selection holds its plan's ID and
// its own, in a form AWS doesn't document: whatever it is, the selection is
// the stack's, and nothing else is.
func TestStackManagesBackupSelection(t *testing.T) {
	t.Parallel()
	cat := awsCatalogue()
	types := cat.CloudFormationTypes()
	for _, physicalID := range []string{
		backupSelectionA,
		backupSelectionA + "_" + backupPlanA,
		backupPlanA + "|" + backupSelectionA,
	} {
		managed := map[string][]stackResource{}
		for _, id := range listedIDs(backupSelectionType, physicalID) {
			managed[id] = append(managed[id], stackResource{"backups", backupSelectionType})
		}
		if stack, ok := managingStack(managed[backupSelectionA], cat, types, "aws_backup_selection"); !ok || stack != "backups" {
			t.Errorf("physical ID %s: the selection isn't the stack's", physicalID)
		}
		if _, ok := managingStack(managed[backupPlanA], cat, types, "aws_backup_plan"); ok {
			t.Errorf("physical ID %s: the plan reads as the stack's, which only names it", physicalID)
		}
	}
	if got := listedIDs("AWS::Backup::BackupPlan", backupPlanA); !slices.Equal(got, []string{backupPlanA}) {
		t.Errorf("another type's IDs are %v, want its physical ID alone", got)
	}
}
