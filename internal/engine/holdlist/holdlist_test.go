// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdlist

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-version"
)

func v(s string) *version.Version { return version.Must(version.NewVersion(s)) }

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

// A release of a HashiCorp provider is held when it is newer than the
// last one before the breach, or was published on or after 5 December;
// any provider's release waits out the minimum release age; lifting the
// hold keeps the age.
func TestReject(t *testing.T) {
	t.Parallel()
	now := day("2026-12-20")
	for _, tc := range []struct {
		name      string
		policy    Policy
		source    string
		version   string
		published string // "" for no date
		want      string // a part of the reason, "" for none
	}{
		{"last good release", Default(), "hashicorp/aws", "6.75.0", "2026-12-03", ""},
		{"newer than the last good release", Default(), "hashicorp/aws", "6.75.1", "", "newer than 6.75.0"},
		{"newer, with a date before the breach", Default(), "hashicorp/aws", "6.76.0", "2026-12-01", "newer than 6.75.0"},
		{"older version published after the breach", Default(), "hashicorp/azurerm", "5.10.0", "2026-12-06", "published 2026-12-06"},
		{"published at the hold's start", Default(), "hashicorp/google", "8.12.0", "2026-12-05", "published 2026-12-05"},
		{"published the day before", Default(), "hashicorp/google", "8.12.0", "2026-12-04", ""},
		{"registry host is ignored", Default(), "registry.opentofu.org/hashicorp/aws", "6.76.0", "", "newer than 6.75.0"},
		{"google-beta", Default(), "hashicorp/google-beta", "8.12.1", "", "newer than 8.12.0"},
		{"hcp", Default(), "registry.terraform.io/hashicorp/hcp", "0.116.0", "", "newer than 0.115.0"},
		{"another HashiCorp provider by date", Default(), "hashicorp/random", "3.9.0", "2026-12-06", "published 2026-12-06"},
		{"another HashiCorp provider before the breach", Default(), "hashicorp/random", "3.8.0", "2026-11-01", ""},
		{"another HashiCorp provider without a date", Default(), "hashicorp/random", "3.9.0", "", "no publication date"},
		{"another HashiCorp provider without a date, hold lifted", Policy{Lifted: true}, "hashicorp/random", "3.9.0", "", ""},
		{"a third party's provider is not held", Default(), "integrations/github", "7.0.0", "2026-12-06", ""},
		{"a third party's provider waits the age", Default(), "integrations/github", "7.0.0", "2026-12-18", "2 days ago; waiting 7 days"},
		{"old enough", Default(), "integrations/github", "7.0.0", "2026-12-13", ""},
		{"exactly old enough", Default(), "integrations/github", "7.0.0", "2026-12-13", ""},
		{"no date, no age check", Default(), "integrations/github", "7.0.0", "", ""},
		{"hold lifted, too young", Policy{Lifted: true, MinAge: DefaultMinAge}, "hashicorp/aws", "6.76.0", "2026-12-18", "2 days ago"},
		{"hold lifted, old enough", Policy{Lifted: true, MinAge: DefaultMinAge}, "hashicorp/aws", "6.76.0", "2026-12-06", ""},
		{"hold lifted, no age", Policy{Lifted: true}, "hashicorp/aws", "6.76.0", "2026-12-19", ""},
		{"no age", Policy{}, "hashicorp/aws", "6.75.0", "2026-12-19", "published 2026-12-19"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := tc.policy
			p.Now = func() time.Time { return now }
			var published time.Time
			if tc.published != "" {
				published = day(tc.published)
			}
			got := p.Reject(tc.source, v(tc.version), published)
			if tc.want == "" && got != "" {
				t.Errorf("rejected: %s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("reason %q lacks %q", got, tc.want)
			}
		})
	}
}

func TestRejectNamesTheIncident(t *testing.T) {
	t.Parallel()
	got := Default().Reject("hashicorp/aws", v("6.76.0"), time.Time{})
	if !strings.Contains(got, "HashiCorp CI breach") {
		t.Errorf("reason %q doesn't name the incident", got)
	}
}

func TestLastGood(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"hashicorp/aws":                       "6.75.0",
		"registry.terraform.io/hashicorp/aws": "6.75.0",
		"registry.opentofu.org/hashicorp/aws": "6.75.0",
		"hashicorp/azurerm":                   "5.16.0",
		"hashicorp/google":                    "8.12.0",
		"hashicorp/google-beta":               "8.12.0",
		"hashicorp/hcp":                       "0.115.0",
		"HashiCorp/AWS":                       "6.75.0",
		"hashicorp/random":                    "",
		"integrations/github":                 "",
		"aws":                                 "",
	} {
		got := ""
		if lg := Default().LastGood(source); lg != nil {
			got = lg.String()
		}
		if got != want {
			t.Errorf("%s: %q, want %q", source, got, want)
		}
	}
	if Default().LastGood("hashicorp/aws") == nil || (Policy{Lifted: true}).LastGood("hashicorp/aws") != nil {
		t.Error("a lifted hold has no last good release")
	}
}

func TestIsHashiCorp(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]bool{
		"hashicorp/aws": true, "registry.terraform.io/hashicorp/random": true, "HashiCorp/aws": true,
		"integrations/github": false, "aws": false, "": false, "registry.terraform.io/acme/hashicorp": false,
	} {
		if got := IsHashiCorp(source); got != want {
			t.Errorf("%q: %v, want %v", source, got, want)
		}
	}
}

func TestTerraformLast(t *testing.T) {
	t.Parallel()
	if got := Default().TerraformLastGood(); got == nil || got.String() != "1.17.3" {
		t.Errorf("got %v, want 1.17.3", got)
	}
	if (Policy{Lifted: true}).TerraformLastGood() != nil {
		t.Error("a lifted hold holds Terraform")
	}
}

func TestContextPolicyWinsOverTheDefault(t *testing.T) {
	t.Parallel()
	want := Policy{Lifted: true, MinAge: time.Hour}
	got := From(WithPolicy(context.Background(), want))
	if !got.Lifted || got.MinAge != time.Hour {
		t.Errorf("got %+v", got)
	}
	if def := From(context.Background()); def.Lifted || def.MinAge != DefaultMinAge {
		t.Errorf("default policy %+v", def)
	}
}

// A bound is always added, whatever the constraint says: a range such as
// ">= 8.12.1, < 8.12.5" admits releases the hold keeps out, and no probe of
// "newer" versions finds every such range. A constraint that already ends
// with the exact bound stays as it is.
func TestBounded(t *testing.T) {
	t.Parallel()
	bound := v("6.75.0")
	for _, tc := range []struct {
		constraint string
		bound      *version.Version
		want       string
	}{
		{"~> 6.73", bound, "~> 6.73, <= 6.75.0"},
		{"~> 6.0", bound, "~> 6.0, <= 6.75.0"},
		{">= 6.0", bound, ">= 6.0, <= 6.75.0"},
		{"~> 6.75.0", bound, "~> 6.75.0, <= 6.75.0"},
		{"~> 6.73.0", bound, "~> 6.73.0, <= 6.75.0"},
		{"< 6.74.0", bound, "< 6.74.0, <= 6.75.0"},
		{"~> 5.0", bound, "~> 5.0, <= 6.75.0"},
		{">= 6.76.1, < 6.80", bound, ">= 6.76.1, < 6.80, <= 6.75.0"},
		{">= 6.75.1, < 6.75.5", bound, ">= 6.75.1, < 6.75.5, <= 6.75.0"},
		{"~> 6.73, <= 6.75.0", bound, "~> 6.73, <= 6.75.0"},
		{"~> 6.73,<= 6.75.0", bound, "~> 6.73,<= 6.75.0"},
		{"~> 6.73, <= 6.75.1", bound, "~> 6.73, <= 6.75.1, <= 6.75.0"},
		{"~> 6.73", nil, "~> 6.73"},
		{"not a constraint", bound, "not a constraint, <= 6.75.0"},
	} {
		if got := Bounded(tc.constraint, tc.bound); got != tc.want {
			t.Errorf("%q bounded by %v: got %q, want %q", tc.constraint, tc.bound, got, tc.want)
		}
	}
}

// An existing root keeps the release it locked, and no newer one the hold
// keeps out: the bound is the newer of the last good release and the
// locked one, for a HashiCorp provider while the hold is on.
func TestExistingBound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		policy Policy
		source string
		locked string
		want   string
	}{
		{"locked below the last good release", Default(), "hashicorp/aws", "6.30.1", "6.75.0"},
		{"locked above it", Default(), "hashicorp/aws", "6.76.0", "6.76.0"},
		{"locked at it", Default(), "hashicorp/aws", "6.75.0", "6.75.0"},
		{"a provider the table lacks is bounded by its lock", Default(), "hashicorp/random", "3.8.0", "3.8.0"},
		{"registry host", Default(), "registry.terraform.io/hashicorp/google-beta", "8.1.0", "8.12.0"},
		{"hold lifted", Policy{Lifted: true}, "hashicorp/aws", "6.30.1", ""},
		{"third party", Default(), "integrations/github", "7.0.0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.policy.ExistingBound(tc.source, v(tc.locked))
			if (got == nil) != (tc.want == "") || (got != nil && got.String() != tc.want) {
				t.Errorf("got %v, want %q", got, tc.want)
			}
		})
	}
}

// A HashiCorp provider the table lacks needs release dates under the hold.
func TestNeedsDates(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		policy Policy
		source string
		want   bool
	}{
		{Default(), "hashicorp/random", true},
		{Default(), "registry.opentofu.org/hashicorp/random", true},
		{Default(), "hashicorp/aws", false},
		{Default(), "integrations/github", false},
		{Policy{Lifted: true}, "hashicorp/random", false},
	} {
		if got := tc.policy.NeedsDates(tc.source); got != tc.want {
			t.Errorf("%+v %q: got %v, want %v", tc.policy, tc.source, got, tc.want)
		}
	}
}
