// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/quicksight"
	quicksighttypes "github.com/aws/aws-sdk-go-v2/service/quicksight/types"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// quickSightNoAnalyses is the code QuickSight answers with when the
// account's edition has no analyses to list.
const quickSightNoAnalyses = "UnsupportedUserEditionException"

// QuickSightLister lists the region's QuickSight analyses (service
// quicksight).
type QuickSightLister struct {
	Service
}

// List records each analysis by its ID, named <name>_<ID> because analysis
// names need not be unique, with the account's ID as account_id: the
// catalogue builds Terraform's import ID, <account ID>,<analysis ID>, from
// the two. ListAnalyses requires the account, which STS gives, once for the
// run; one call a page lists the analyses, so nothing is read per
// analysis. A deleted analysis, which QuickSight lists while it can still
// be restored, is left out, and an edition without analyses has nothing to
// list.
func (g *QuickSightLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *QuickSightLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	account, err := g.callerAccount(config)
	if err != nil {
		return err
	}
	client := quicksight.NewFromConfig(config)
	input := &quicksight.ListAnalysesInput{AwsAccountId: account}
	for page, err := range pagesOf(g.Context(), quicksight.NewListAnalysesPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			if apiErrorCode(err) == quickSightNoAnalyses {
				return nil
			}
			return err
		}
		for _, analysis := range page.AnalysisSummaryList {
			if analysis.Status == quicksighttypes.ResourceStatusDeleted {
				continue
			}
			id := aws.ToString(analysis.AnalysisId)
			g.Resources = append(g.Resources, harvest.Record(
				id,
				aws.ToString(analysis.Name)+"_"+id,
				"aws_quicksight_analysis",
				"aws",
				map[string]string{"account_id": aws.ToString(account)}))
		}
	}
	return nil
}
