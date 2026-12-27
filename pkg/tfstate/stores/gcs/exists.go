// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gcs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/oauth2"
	"google.golang.org/api/impersonate"
	"google.golang.org/api/option"
	"google.golang.org/api/storage/v1"
)

// Object is an object and how to reach it, with the settings Terraform's
// gcs backend takes.
type Object struct {
	Bucket, Name string
	// Credentials is a key file's path or its JSON, and AccessToken an
	// OAuth 2.0 token, which comes first; with neither, the application
	// default credentials.
	Credentials, AccessToken string
	// ImpersonateServiceAccount is the service account impersonated with
	// them, through Delegates; "" for none.
	ImpersonateServiceAccount string
	Delegates                 []string
	// Endpoint is Cloud Storage's JSON API, "" for Google's, or the
	// emulator STORAGE_EMULATOR_HOST names.
	Endpoint string
}

// Exists reports whether the object o is in its bucket. It only lists the
// bucket, read-only; a bucket that isn't there is an error.
func Exists(ctx context.Context, o Object) (bool, error) {
	opts, err := clientOptions(ctx, o)
	if err != nil {
		return false, err
	}
	service, err := storage.NewService(ctx, opts...)
	if err != nil {
		return false, err
	}
	names, err := (&Store{service: service}).List(ctx, o.Bucket, o.Name)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if name == o.Name {
			return true, nil
		}
	}
	return false, nil
}

// clientOptions are the options of a client that reads as o says.
func clientOptions(ctx context.Context, o Object) ([]option.ClientOption, error) {
	if host := os.Getenv("STORAGE_EMULATOR_HOST"); host != "" && o.Endpoint == "" {
		endpoint, err := emulatorEndpoint(host)
		if err != nil {
			return nil, err
		}
		return []option.ClientOption{option.WithEndpoint(endpoint), option.WithoutAuthentication()}, nil
	}
	// The scope of the credentials that impersonate; reading needs less.
	scope := storage.DevstorageReadOnlyScope
	if o.ImpersonateServiceAccount != "" {
		scope = storage.CloudPlatformScope
	}
	credentials := []option.ClientOption{option.WithScopes(scope)}
	switch {
	case o.AccessToken != "":
		credentials = append(credentials, option.WithTokenSource(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: o.AccessToken})))
	case o.Credentials != "":
		key, keyType, err := readCredentials(o.Credentials)
		if err != nil {
			return nil, err
		}
		credentials = append(credentials, option.WithAuthCredentialsJSON(keyType, key))
	}
	if o.ImpersonateServiceAccount != "" {
		source, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
			TargetPrincipal: o.ImpersonateServiceAccount, Delegates: o.Delegates, Scopes: []string{storage.DevstorageReadOnlyScope},
		}, credentials...)
		if err != nil {
			return nil, fmt.Errorf("impersonating %s: %w", o.ImpersonateServiceAccount, err)
		}
		credentials = []option.ClientOption{option.WithTokenSource(source)}
	}
	if o.Endpoint != "" {
		credentials = append(credentials, option.WithEndpoint(o.Endpoint))
	}
	return credentials, nil
}

// readCredentials returns the key of value, the JSON itself or the path of
// a file that holds it, as the backend takes either, and its type. No
// error quotes it.
func readCredentials(value string) ([]byte, option.CredentialsType, error) {
	key := []byte(value)
	if !strings.HasPrefix(strings.TrimSpace(value), "{") {
		path := value
		if rest, ok := strings.CutPrefix(path, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, "", err
			}
			path = filepath.Join(home, rest)
		}
		content, err := os.ReadFile(path) //nolint:gosec // G304: the key file the backend is configured with
		if err != nil {
			return nil, "", errors.New("the backend's credentials are neither JSON nor a file that can be read")
		}
		key = content
	}
	var header struct {
		Type option.CredentialsType `json:"type"`
	}
	if json.Unmarshal(key, &header) != nil || header.Type == "" {
		return nil, "", errors.New("the backend's credentials aren't a JSON key with a type")
	}
	return key, header.Type, nil
}
