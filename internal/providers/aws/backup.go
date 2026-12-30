// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// BackupLister lists the region's AWS Backup vaults, and its backup plans
// with their selections, which say what a plan backs up (service backup).
type BackupLister struct {
	Service
	parts harvest.Parts
}

// List records vaults and plans on their own, so that one that can't be
// listed doesn't lose the other (see listKinds). The selections of a plan
// that can't be listed are gathered as a part that is missing.
func (g *BackupLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *BackupLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	client := backup.NewFromConfig(config)
	return listKinds(&g.parts,
		kindList{"backup vaults", func() error { return g.listVaults(client) }},
		kindList{"backup plans", func() error { return g.listPlans(client) }},
	)
}

// listVaults records every backup vault by its name, which Terraform
// imports it by. Logically air-gapped and restore access vaults, which
// aws_backup_vault can't manage, aren't asked for.
func (g *BackupLister) listVaults(client *backup.Client) error {
	input := &backup.ListBackupVaultsInput{ByVaultType: backuptypes.VaultTypeBackupVault}
	for page, err := range pagesOf(g.Context(), backup.NewListBackupVaultsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, vault := range page.BackupVaultList {
			name := aws.ToString(vault.BackupVaultName)
			g.Resources = append(g.Resources, harvest.RecordBare(name, name, "aws_backup_vault", "aws"))
		}
	}
	return nil
}

// listPlans records every backup plan by its ID, named after the plan, each
// followed by its selections.
func (g *BackupLister) listPlans(client *backup.Client) error {
	for page, err := range pagesOf(g.Context(), backup.NewListBackupPlansPaginator(client, &backup.ListBackupPlansInput{}, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, plan := range page.BackupPlansList {
			id, name := aws.ToString(plan.BackupPlanId), aws.ToString(plan.BackupPlanName)
			mark := len(g.Resources)
			g.Resources = append(g.Resources, harvest.Record(id, name, "aws_backup_plan", "aws", map[string]string{"name": name}))
			// A call per plan, for selections the import may not keep.
			if !g.Wants("aws_backup_selection") {
				continue
			}
			err := g.listSelections(client, id, name)
			if !dropIfGone(&g.Resources, mark, err) {
				g.parts.Add(awsCodes, "the selections of backup plan "+name, err)
			}
		}
	}
	return nil
}

// listSelections records the selections of the plan planID, called
// planName, by their own IDs, which is what Terraform's state has, with the
// plan's: the catalogue builds the import ID, <plan ID>|<selection ID>,
// from the two.
func (g *BackupLister) listSelections(client *backup.Client, planID, planName string) error {
	input := &backup.ListBackupSelectionsInput{BackupPlanId: aws.String(planID)}
	for page, err := range pagesOf(g.Context(), backup.NewListBackupSelectionsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, selection := range page.BackupSelectionsList {
			g.Resources = append(g.Resources, harvest.Record(
				aws.ToString(selection.SelectionId),
				aws.ToString(selection.SelectionName),
				"aws_backup_selection",
				"aws",
				map[string]string{"plan_id": planID, "plan_name": planName}))
		}
	}
	return nil
}
