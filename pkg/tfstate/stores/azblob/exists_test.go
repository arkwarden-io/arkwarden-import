// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azblob

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

type fakeToken struct{}

func (fakeToken) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "entra", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

// fakeAzure is Blob Storage, under /blob/, and Resource Manager, which
// record what was asked of them.
func fakeAzure(t *testing.T, asked *[]string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth, _, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if sig := r.URL.Query().Get("sig"); sig != "" {
			auth = "SAS"
		}
		*asked = append(*asked, r.Method+" "+r.URL.Path+" "+auth)
		const account = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/tfstate"
		switch {
		case r.URL.Path == account && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"properties":{"primaryEndpoints":{"blob":"` + server.URL + `/blob/"}}}`))
		case r.URL.Path == account+"/listKeys" && r.Method == http.MethodPost:
			_, _ = w.Write([]byte(`{"keys":[{"permissions":"Read","value":"cmVhZA=="},{"permissions":"Full","value":"` + base64.StdEncoding.EncodeToString([]byte("key")) + `"}]}`))
		case r.URL.Path == "/blob/state" && r.Method == http.MethodGet:
			// The listing is by prefix: it holds longer names too.
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?><EnumerationResults><Blobs>` +
				`<Blob><Name>app.tfstate</Name><Properties><Content-Length>180</Content-Length></Properties></Blob>` +
				`<Blob><Name>app.tfstateenv:blue</Name><Properties><Content-Length>180</Content-Length></Properties></Blob>` +
				`<Blob><Name>empty.tfstate</Name><Properties><Content-Length>0</Content-Length></Properties></Blob>` +
				`</Blobs><NextMarker /></EnumerationResults>`))
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func armBlob(server *httptest.Server) Blob {
	return Blob{
		Account: "tfstate", Container: "state", Name: "app.tfstate", Endpoint: server.URL + "/blob/",
		Options: azcore.ClientOptions{
			Transport: server.Client(),
			Cloud: cloud.Configuration{Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
				cloud.ResourceManager: {Endpoint: server.URL, Audience: "https://management.azure.com/"},
			}},
		},
	}
}

func TestExists(t *testing.T) {
	t.Parallel()
	list := "GET /blob/state "
	const account = "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/tfstate"
	for name, c := range map[string]struct {
		set    func(*Blob)
		exists bool
		asked  []string
	}{
		"access key": {set: func(b *Blob) { b.Key = "a2V5" }, exists: true, asked: []string{list + "SharedKey"}},
		"sas token":  {set: func(b *Blob) { b.SAS = "?sv=1&sig=secret" }, exists: true, asked: []string{list + "SAS"}},
		"entra id":   {set: func(b *Blob) { b.Credential, b.EntraID = fakeToken{}, true }, exists: true, asked: []string{list + "Bearer"}},
		"missing":    {set: func(b *Blob) { b.Key, b.Name = "a2V5", "other.tfstate" }, asked: []string{list + "SharedKey"}},
		"empty blob": {set: func(b *Blob) { b.Key, b.Name = "a2V5", "empty.tfstate" }, asked: []string{list + "SharedKey"}},
		"listed key": {
			set:    func(b *Blob) { b.Credential, b.SubscriptionID, b.ResourceGroup = fakeToken{}, "sub", "rg" },
			exists: true, asked: []string{"GET " + account + " Bearer", "POST " + account + "/listKeys Bearer", list + "SharedKey"},
		},
		"looked up endpoint": {
			set: func(b *Blob) {
				b.Key, b.Endpoint, b.LookupEndpoint = "a2V5", "", true
				b.Credential, b.SubscriptionID, b.ResourceGroup = fakeToken{}, "sub", "rg"
			},
			exists: true, asked: []string{"GET " + account + " Bearer", list + "SharedKey"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var asked []string
			blob := armBlob(fakeAzure(t, &asked))
			c.set(&blob)
			exists, err := Exists(context.Background(), blob)
			if err != nil || exists != c.exists {
				t.Errorf("Exists = %v, %v, want %v", exists, err, c.exists)
			}
			if !slices.Equal(asked, c.asked) {
				t.Errorf("asked %q, want %q", asked, c.asked)
			}
		})
	}
}

// A container that can't be listed is an error, never a missing state, and
// the error quotes no SAS token.
func TestExistsErrors(t *testing.T) {
	t.Parallel()
	var asked []string
	blob := armBlob(fakeAzure(t, &asked))
	blob.Container, blob.SAS = "other", "sv=1&sig=secret"
	exists, err := Exists(context.Background(), blob)
	if err == nil || exists || strings.Contains(err.Error(), "secret") {
		t.Errorf("Exists = %v, %v", exists, err)
	}
}
