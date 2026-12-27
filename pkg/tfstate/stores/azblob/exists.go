// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azblob

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/storage/armstorage"
	sdkazblob "github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"

	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate"
)

// Blob is a blob and how to reach it, with the settings Terraform's azurerm
// backend takes.
type Blob struct {
	Account, Container, Name string
	// Suffix is the storage domain of the account's cloud, such as
	// core.windows.net, and Endpoint its Blob Storage URL where that isn't
	// https://<Account>.blob.<Suffix>/.
	Suffix, Endpoint string
	// Key is the account's access key and SAS a SAS token, which the
	// container is read with, the key first. With neither, it is read as
	// Credential where EntraID, else with the account's key, which
	// Credential lists from Resource Manager, as the backend does.
	Key, SAS   string
	Credential azcore.TokenCredential
	EntraID    bool
	// SubscriptionID and ResourceGroup are the account's, to list its key,
	// or, where LookupEndpoint, to ask Resource Manager for its endpoint.
	SubscriptionID, ResourceGroup string
	LookupEndpoint                bool
	// Options are the clients': the cloud, and in tests the transport.
	Options azcore.ClientOptions
}

// Exists reports whether the blob is there and has content: the backend
// writes a state over an empty one too. It writes nothing; a container that
// isn't there is an error.
func Exists(ctx context.Context, b Blob) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	listKey := b.Key == "" && b.SAS == "" && !b.EntraID
	if listKey || b.LookupEndpoint {
		if err := fromResourceManager(ctx, &b, listKey); err != nil {
			return false, err
		}
	}
	if b.Endpoint == "" {
		b.Endpoint = "https://" + b.Account + ".blob." + b.Suffix + "/"
	}
	client, err := blobClient(b)
	if err != nil {
		return false, err
	}
	pages := client.NewListBlobsFlatPager(b.Container, &sdkazblob.ListBlobsFlatOptions{Prefix: &b.Name})
	for pages.More() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			// A transport error quotes the URL, and with it a SAS token.
			return false, tfstate.WithoutURL(err)
		}
		for _, item := range page.Segment.BlobItems {
			if item != nil && item.Name != nil && *item.Name == b.Name {
				return item.Properties == nil || item.Properties.ContentLength == nil || *item.Properties.ContentLength > 0, nil
			}
		}
	}
	return false, nil
}

// fromResourceManager fills in the account's Blob Storage endpoint and,
// where listKey, its access key.
func fromResourceManager(ctx context.Context, b *Blob, listKey bool) error {
	accounts, err := armstorage.NewAccountsClient(b.SubscriptionID, b.Credential, &arm.ClientOptions{
		ClientOptions: b.Options,
		// Registering a resource provider would change the subscription.
		DisableRPRegistration: true,
	})
	if err != nil {
		return err
	}
	account, err := accounts.GetProperties(ctx, b.ResourceGroup, b.Account, nil)
	if err != nil {
		return fmt.Errorf("reading storage account %s: %w", b.Account, tfstate.WithoutURL(err))
	}
	p := account.Properties
	if p == nil || p.PrimaryEndpoints == nil || p.PrimaryEndpoints.Blob == nil {
		return fmt.Errorf("storage account %s has no blob endpoint", b.Account)
	}
	endpoint, err := url.Parse(*p.PrimaryEndpoints.Blob)
	if err != nil || endpoint.Scheme != "https" {
		return fmt.Errorf("storage account %s has no https blob endpoint", b.Account)
	}
	b.Endpoint = strings.TrimSuffix(endpoint.String(), "/") + "/"
	if !listKey {
		return nil
	}
	keys, err := accounts.ListKeys(ctx, b.ResourceGroup, b.Account, nil)
	if err != nil {
		return fmt.Errorf("listing the keys of storage account %s, as the backend does: %w", b.Account, tfstate.WithoutURL(err))
	}
	for _, k := range keys.Keys {
		if k != nil && k.Value != nil && k.Permissions != nil && strings.EqualFold(string(*k.Permissions), "full") {
			b.Key = *k.Value
			return nil
		}
	}
	return errors.New("storage account " + b.Account + " gave no key with full permission")
}

// blobClient is the client that reads b's container.
func blobClient(b Blob) (*sdkazblob.Client, error) {
	options := &sdkazblob.ClientOptions{ClientOptions: b.Options}
	switch {
	case b.Key != "":
		credential, err := sdkazblob.NewSharedKeyCredential(b.Account, b.Key)
		if err != nil {
			return nil, errors.New("the storage account's access key isn't base64")
		}
		return sdkazblob.NewClientWithSharedKeyCredential(b.Endpoint, credential, options)
	case b.SAS != "":
		return sdkazblob.NewClientWithNoCredential(b.Endpoint+"?"+strings.TrimPrefix(b.SAS, "?"), options)
	}
	return sdkazblob.NewClient(b.Endpoint, b.Credential, options)
}
