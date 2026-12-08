// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	goversion "github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// fakeTerraformBinary writes an executable that answers terraform version -json.
func fakeTerraformBinary(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake terraform is a shell script, which Windows cannot run")
	}
	path := filepath.Join(t.TempDir(), "terraform")
	script := "#!/bin/sh\necho '{\"terraform_version\":\"1.9.0\",\"platform\":\"linux_amd64\",\"provider_selections\":{},\"terraform_outdated\":false}'\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// A module version whose constraint no release below the provider's cap
// satisfies is declined: the root keeps the cap, pinning the newest release
// under it, rather than pinning the release the cap exists to avoid.
func TestRootConfigKeepsTheCapWhenAModuleAcceptsNothingUnderIt(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/providers/hashicorp/aws/versions" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"versions":[{"version":"6.50.0"},{"version":"6.73.2"},{"version":"6.74.0"},{"version":"6.75.0"}]}`))
	}))
	defer registry.Close()
	needsNewer := moduleConstraint{module: "acme/bucket/aws", version: "3.0.0", constraint: goversion.MustConstraints(goversion.NewConstraint(">= 6.74"))}
	fine := moduleConstraint{module: "acme/role/aws", version: "1.0.0", constraint: goversion.MustConstraints(goversion.NewConstraint(">= 6.0"))}
	p := rootfile.Provider{Name: "aws", Source: "hashicorp/aws"}

	files, err := rootConfig(t.Context(), registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), p, []moduleConstraint{needsNewer, fine})
	if err != nil {
		t.Fatal(err)
	}
	if got := files.version.String(); got != "6.73.2" {
		t.Errorf("pinned %s, want the newest release under the cap, 6.73.2", got)
	}
	if got := files.provider.Version; got != "~> 6.73.2, <= 6.75.0" {
		t.Errorf("provider constraint %q, want one that keeps the cap", got)
	}
	if len(files.refused) != 1 || files.refused[0].module != needsNewer.module {
		t.Errorf("refused %+v, want only %s declined", files.refused, needsNewer.module)
	}
	if !strings.Contains(files.heldBack, "6.74.0") {
		t.Errorf("held back %q, want the cap's reason", files.heldBack)
	}
}

// holdRegistryFor answers the Terraform Registry's lists of releases and
// release dates for source ("hashicorp/google"), dates by version.
func holdRegistryFor(t *testing.T, source string, dates map[string]string, list ...string) *httptest.Server {
	t.Helper()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/providers/" + source + "/versions":
			var entries []string
			for _, v := range list {
				entries = append(entries, `{"version":"`+v+`"}`)
			}
			_, _ = w.Write([]byte(`{"versions":[` + strings.Join(entries, ",") + `]}`))
		case "/v2/providers/" + source:
			var entries []string
			for v, at := range dates {
				entries = append(entries, `{"attributes":{"version":"`+v+`","published-at":"`+at+`"}}`)
			}
			_, _ = w.Write([]byte(`{"included":[` + strings.Join(entries, ",") + `]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(registry.Close)
	return registry
}

// A HashiCorp release published after the breach is not pinned, and the
// constraint the roots get admits nothing newer than the last good
// release, so that a later terraform init can't install one: until the
// hold is lifted, when the newest release is pinned as before.
func TestRootConfigHoldsHashiCorpReleases(t *testing.T) {
	registry := holdRegistryFor(t, "hashicorp/google", map[string]string{
		"8.11.0": "2026-11-03T00:00:00Z", "8.12.0": "2026-11-17T00:00:00Z", "8.13.0": "2026-12-09T00:00:00Z",
	}, "8.11.0", "8.12.0", "8.13.0")
	now := func() time.Time { return time.Date(2026, time.December, 30, 0, 0, 0, 0, time.UTC) }
	for name, tc := range map[string]struct {
		policy             holdlist.Policy
		wantVersion, wantC string
	}{
		"held":        {holdlist.Policy{MinAge: holdlist.DefaultMinAge, Now: now}, "8.12.0", "~> 8.12, <= 8.12.0"},
		"lifted":      {holdlist.Policy{Lifted: true, MinAge: holdlist.DefaultMinAge, Now: now}, "8.13.0", "~> 8.13"},
		"lifted, age": {holdlist.Policy{Lifted: true, MinAge: 30 * 24 * time.Hour, Now: now}, "8.12.0", "~> 8.12"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := holdlist.WithPolicy(t.Context(), tc.policy)
			files, err := rootConfig(ctx, registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), rootfile.Provider{Name: "google", Source: "hashicorp/google"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := files.version.String(); got != tc.wantVersion {
				t.Errorf("pinned %s, want %s", got, tc.wantVersion)
			}
			if got := files.provider.Version; got != tc.wantC {
				t.Errorf("constraint %q, want %q", got, tc.wantC)
			}
			if held := strings.Contains(files.heldBack, "HashiCorp CI breach"); held != strings.Contains(tc.wantC, "<=") {
				t.Errorf("held back %q: names the breach %v", files.heldBack, held)
			}
			if !strings.Contains(string(files.files[rootfile.VersionsFileName]), tc.wantC) {
				t.Errorf("versions.tf lacks %q:\n%s", tc.wantC, files.files[rootfile.VersionsFileName])
			}
		})
	}
}

// The AWS and AzureRM caps stay, under the hold: the cap's release is what
// is pinned, and the hold's last good release is the bound.
func TestRootConfigKeepsTheCapsUnderTheHold(t *testing.T) {
	for source, tc := range map[string]struct {
		list        []string
		want, wantC string
	}{
		"hashicorp/aws":     {[]string{"6.73.2", "6.74.0", "6.75.0", "6.76.0"}, "6.73.2", "~> 6.73.2, <= 6.75.0"},
		"hashicorp/azurerm": {[]string{"5.15.0", "5.15.1", "5.16.0", "5.17.0"}, "5.15.1", "~> 5.15.1, <= 5.16.0"},
	} {
		t.Run(source, func(t *testing.T) {
			registry := holdRegistryFor(t, source, nil, tc.list...)
			name := strings.TrimPrefix(source, "hashicorp/")
			ctx := holdlist.WithPolicy(t.Context(), holdlist.Default())
			files, err := rootConfig(ctx, registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), rootfile.Provider{Name: name, Source: source}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if files.version.String() != tc.want || files.provider.Version != tc.wantC || !files.capped {
				t.Errorf("pinned %s with %q (capped %v), want %s with %q", files.version, files.provider.Version, files.capped, tc.want, tc.wantC)
			}
		})
	}
}

// A HashiCorp provider the hold list lacks, whose release dates the
// registry doesn't give, is not pinned to a release nobody can show to
// predate the breach: the import stops and says what to do.
func TestRootConfigRefusesAnUnverifiableHashiCorpRelease(t *testing.T) {
	registry := holdRegistryFor(t, "hashicorp/random", nil, "3.7.0", "3.8.0")
	// The registry has no v2 answer for it.
	ctx := holdlist.WithPolicy(t.Context(), holdlist.Default())
	_, err := rootConfig(ctx, registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), rootfile.Provider{Name: "random", Source: "hashicorp/random"}, nil)
	if err == nil || !strings.Contains(err.Error(), "--lift-hashicorp-hold") {
		t.Errorf("got %v, want an error that says to lift the hold, retry or pin", err)
	}
	lifted := holdlist.WithPolicy(t.Context(), holdlist.Policy{Lifted: true})
	if _, err := rootConfig(lifted, registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), rootfile.Provider{Name: "random", Source: "hashicorp/random"}, nil); err != nil {
		t.Errorf("hold lifted: %v", err)
	}
}

// The caps stay when the minimum release age leaves a newest release under
// a cap: ~> would admit the release the cap keeps out, which terraform init
// would then install, so the constraint stops at the cap's patch releases.
func TestRootConfigKeepsTheCapsWhenTheMinimumAgeLeavesAReleaseUnderThem(t *testing.T) {
	now := func() time.Time { return time.Date(2026, time.December, 8, 0, 0, 0, 0, time.UTC) }
	for source, tc := range map[string]struct {
		dates       map[string]string
		list        []string
		want, wantC string
		below       string
	}{
		"hashicorp/aws": {
			map[string]string{"6.73.2": "2026-11-20T00:00:00Z", "6.74.0": "2026-12-04T00:00:00Z", "6.75.0": "2026-12-04T12:00:00Z"},
			[]string{"6.73.2", "6.74.0", "6.75.0"}, "6.73.2", "~> 6.73.2, <= 6.75.0", "6.74.0",
		},
		"hashicorp/azurerm": {
			map[string]string{"5.15.0": "2026-11-20T00:00:00Z", "5.16.0": "2026-12-04T00:00:00Z"},
			[]string{"5.15.0", "5.16.0"}, "5.15.0", "~> 5.15.0, <= 5.16.0", "5.16.0",
		},
	} {
		t.Run(source, func(t *testing.T) {
			registry := holdRegistryFor(t, source, tc.dates, tc.list...)
			name := strings.TrimPrefix(source, "hashicorp/")
			ctx := holdlist.WithPolicy(t.Context(), holdlist.Policy{MinAge: holdlist.DefaultMinAge, Now: now})
			files, err := rootConfig(ctx, registry.Client(), "registry.terraform.io", registry.URL, fakeTerraformBinary(t), rootfile.Provider{Name: name, Source: source}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if files.version.String() != tc.want || files.provider.Version != tc.wantC || !files.capped {
				t.Fatalf("pinned %s with %q (capped %v), want %s with %q", files.version, files.provider.Version, files.capped, tc.want, tc.wantC)
			}
			// Whatever else the constraint says, it admits nothing from the cap's release on.
			cs, err := goversion.NewConstraint(files.provider.Version)
			if err != nil {
				t.Fatal(err)
			}
			if cs.Check(goversion.Must(goversion.NewVersion(tc.below))) {
				t.Errorf("%q admits %s, which the cap keeps out", files.provider.Version, tc.below)
			}
		})
	}
}
