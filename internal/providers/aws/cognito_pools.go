// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// cognitoPageSize is the page size of the three Cognito lists. They
// require MaxResults, and 60 is the largest every one of them accepts.
const cognitoPageSize = 60

// CognitoLister lists the region's Cognito identity pools, user pools,
// user pool clients and user pool domains.
type CognitoLister struct {
	Service
}

// List records the identity pools, then the user pools, then the
// clients and domain of each user pool in the order the pools were listed.
// A user pool whose parts can't be read keeps those read before the failure,
// and the failure makes the listing partial (see harvest.Parts); a pool
// deleted since it was listed is left out. The identity pools and the user
// pools are each listed on their own: a list that fails leaves out only its
// kind, and the listing reads as partial (see listKinds); both failing fails
// the service.
func (g *CognitoLister) List(ctx context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	return g.Run(ctx, s, g.list)
}

func (g *CognitoLister) list() error {
	config, err := g.sdkConfig()
	if err != nil {
		return err
	}
	idp := cognitoidentityprovider.NewFromConfig(config)
	var parts harvest.Parts
	var poolIDs []string
	if err := listKinds(&parts,
		kindList{"identity pools", func() error { return g.listCognitoIdentityPools(cognitoidentity.NewFromConfig(config)) }},
		kindList{"user pools", func() error {
			var err error
			poolIDs, err = g.listCognitoUserPools(idp)
			return err
		}},
	); err != nil && !harvest.IsPartial(err) {
		return err
	}
	// A call per pool for each of its parts, for those the import may not
	// keep.
	clients := g.Wants("aws_cognito_user_pool_client")
	domains := g.Wants("aws_cognito_user_pool_domain")
	for _, poolID := range poolIDs {
		if clients {
			from := len(g.Resources)
			err := g.listCognitoUserPoolClients(idp, poolID)
			if !dropRecorded(&g.Resources, "aws_cognito_user_pool", poolID, from, err) {
				parts.Add(awsCodes, "the clients of user pool "+poolID, err)
			}
		}
		if domains {
			from := len(g.Resources)
			err := g.listCognitoUserPoolDomain(idp, poolID)
			if !dropRecorded(&g.Resources, "aws_cognito_user_pool", poolID, from, err) {
				parts.Add(awsCodes, "the domain of user pool "+poolID, err)
			}
		}
	}
	return parts.Err()
}

// listCognitoUserPoolDomain records the domain of one user pool, if it has
// one, by the domain: its custom domain, or else the prefix of the domain
// Cognito hosts, which is what Terraform imports it by. A pool's domain is
// only in its description: no call lists them. The pool's ID is its
// user_pool_id.
func (g *CognitoLister) listCognitoUserPoolDomain(client *cognitoidentityprovider.Client, poolID string) error {
	out, err := client.DescribeUserPool(g.Context(), &cognitoidentityprovider.DescribeUserPoolInput{UserPoolId: aws.String(poolID)})
	if err != nil {
		return err
	}
	if out.UserPool == nil {
		return nil
	}
	domain := aws.ToString(out.UserPool.CustomDomain)
	if domain == "" {
		domain = aws.ToString(out.UserPool.Domain)
	}
	if domain == "" {
		return nil
	}
	g.Resources = append(g.Resources, harvest.Record(
		domain,
		domain,
		"aws_cognito_user_pool_domain",
		"aws",
		map[string]string{"user_pool_id": poolID}))
	return nil
}

// listCognitoIdentityPools records each identity pool by ID, named
// <name>_<ID> because pool names need not be unique.
func (g *CognitoLister) listCognitoIdentityPools(client *cognitoidentity.Client) error {
	input := &cognitoidentity.ListIdentityPoolsInput{MaxResults: aws.Int32(cognitoPageSize)}
	for page, err := range pagesOf(g.Context(), cognitoidentity.NewListIdentityPoolsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, pool := range page.IdentityPools {
			id := aws.ToString(pool.IdentityPoolId)
			g.Resources = append(g.Resources, harvest.RecordBare(
				id,
				aws.ToString(pool.IdentityPoolName)+"_"+id,
				"aws_cognito_identity_pool",
				"aws"))
		}
	}
	return nil
}

// listCognitoUserPools records each user pool by ID, named <name>_<ID>,
// and returns the IDs in listing order so that their clients can be
// listed next, those listed before an error included.
func (g *CognitoLister) listCognitoUserPools(client *cognitoidentityprovider.Client) ([]string, error) {
	var poolIDs []string
	input := &cognitoidentityprovider.ListUserPoolsInput{MaxResults: aws.Int32(cognitoPageSize)}
	for page, err := range pagesOf(g.Context(), cognitoidentityprovider.NewListUserPoolsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return poolIDs, err
		}
		for _, pool := range page.UserPools {
			id := aws.ToString(pool.Id)
			poolIDs = append(poolIDs, id)
			g.Resources = append(g.Resources, harvest.RecordBare(
				id,
				aws.ToString(pool.Name)+"_"+id,
				"aws_cognito_user_pool",
				"aws"))
		}
	}
	return poolIDs, nil
}

// listCognitoUserPoolClients records each client of one user pool by its
// client ID, named <name>_<ID>, with its pool's ID as user_pool_id: the
// catalogue builds Terraform's import ID, <user_pool_id>/<client_id>, from
// the two.
func (g *CognitoLister) listCognitoUserPoolClients(client *cognitoidentityprovider.Client, poolID string) error {
	input := &cognitoidentityprovider.ListUserPoolClientsInput{
		UserPoolId: aws.String(poolID),
		MaxResults: aws.Int32(cognitoPageSize),
	}
	for page, err := range pagesOf(g.Context(), cognitoidentityprovider.NewListUserPoolClientsPaginator(client, input, stopOnDuplicateToken)) {
		if err != nil {
			return err
		}
		for _, poolClient := range page.UserPoolClients {
			id := aws.ToString(poolClient.ClientId)
			g.Resources = append(g.Resources, harvest.Record(
				id,
				aws.ToString(poolClient.ClientName)+"_"+id,
				"aws_cognito_user_pool_client",
				"aws",
				map[string]string{"user_pool_id": aws.ToString(poolClient.UserPoolId)}))
		}
	}
	return nil
}
