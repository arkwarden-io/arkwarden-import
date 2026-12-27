// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build !minimal || google

package providers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/drift"
	"github.com/arkwarden-io/arkwarden-import/pkg/tfstate/stores/gcs"
)

// gcsStateLookup looks for the state object of a gcs backend, only listing
// its bucket: Terraform's and OpenTofu's backend writes an empty state where
// it is missing.
func gcsStateLookup(ctx context.Context, state drift.BackendState) (bool, error) {
	object, err := gcsStateObject(state)
	if err != nil {
		return false, err
	}
	exists, err := gcs.Exists(ctx, object)
	if err != nil {
		return false, fmt.Errorf("looking for gs://%s/%s, which needs storage.objects.list: %w", object.Bucket, object.Name, err)
	}
	return exists, nil
}

// gcsStateObject returns the state object of a gcs backend, and how the
// backend reaches it: its settings, else the environment variables it reads.
func gcsStateObject(state drift.BackendState) (gcs.Object, error) {
	var object gcs.Object
	for _, name := range []string{"GOOGLE_BACKEND_UNIVERSE_DOMAIN", "GOOGLE_UNIVERSE_DOMAIN"} {
		if os.Getenv(name) != "" {
			return object, fmt.Errorf("%s is set, which drift doesn't read: unset it", name)
		}
	}
	values := map[string]string{}
	for name, v := range state.Settings {
		switch name {
		case "bucket", "prefix", "credentials", "access_token", "impersonate_service_account", "storage_custom_endpoint":
			if v.Type() != cty.String {
				return object, fmt.Errorf("the backend's %s isn't a string", name)
			}
			values[name] = v.AsString()
		case "impersonate_service_account_delegates":
			if !v.CanIterateElements() {
				return object, fmt.Errorf("the backend's %s isn't a list", name)
			}
			for it := v.ElementIterator(); it.Next(); {
				_, e := it.Element()
				if e.Type() != cty.String || e.IsNull() {
					return object, fmt.Errorf("the backend's %s isn't a list of strings", name)
				}
				object.Delegates = append(object.Delegates, e.AsString())
			}
		case "encryption_key", "kms_encryption_key":
			// Listing a bucket needs no key.
		default:
			return object, fmt.Errorf("drift doesn't know the backend's %s", name)
		}
	}
	// setting is what the backend takes for name: the configuration's, else
	// the first of the environment variables that is set.
	setting := func(name string, variables ...string) string {
		value := values[name]
		for _, v := range variables {
			value = cmp.Or(value, os.Getenv(v))
		}
		return value
	}
	object.Bucket = values["bucket"]
	if object.Bucket == "" {
		return object, errors.New("the backend names no bucket: set it in the backend block, or in the environment's backend.hcl")
	}
	// As the backend names it: under the prefix, without its leading "/".
	object.Name = path.Join(strings.TrimLeft(values["prefix"], "/"), state.Workspace+".tfstate")
	if object.AccessToken = setting("access_token", "GOOGLE_OAUTH_ACCESS_TOKEN"); object.AccessToken == "" {
		object.Credentials = setting("credentials", "GOOGLE_BACKEND_CREDENTIALS", "GOOGLE_CREDENTIALS")
	}
	object.ImpersonateServiceAccount = setting("impersonate_service_account", "GOOGLE_BACKEND_IMPERSONATE_SERVICE_ACCOUNT", "GOOGLE_IMPERSONATE_SERVICE_ACCOUNT")
	object.Endpoint = setting("storage_custom_endpoint", "GOOGLE_BACKEND_STORAGE_CUSTOM_ENDPOINT", "GOOGLE_STORAGE_CUSTOM_ENDPOINT")
	return object, nil
}
