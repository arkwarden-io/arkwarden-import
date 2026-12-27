// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gcs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Exists only lists, finds the object by its whole name, and fails for a
// bucket that isn't there.
func TestExists(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/storage/v1/b/state/o" {
			t.Logf("%s %s", r.Method, r.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"name":"app/default.tfstate.backup"},{"name":"app/blue.tfstate"}]}`))
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	for name, want := range map[string]bool{"app/blue.tfstate": true, "app/default.tfstate": false} {
		got, err := Exists(context.Background(), Object{Bucket: "state", Name: name})
		if err != nil || got != want {
			t.Errorf("Exists(%s) = %v, %v", name, got, err)
		}
	}
	if _, err := Exists(context.Background(), Object{Bucket: "gone", Name: "app/blue.tfstate"}); err == nil {
		t.Error("no error for a missing bucket")
	}
}
