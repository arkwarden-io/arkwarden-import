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
		{"another HashiCorp provider without a date", Default(), "hashicorp/random", "3.9.0", "", ""},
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

func TestContextPolicyWinsOverTheProcessOne(t *testing.T) {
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

// A constraint that admits releases newer than the bound gets "<= bound";
// one that already stops at or below it stays as it is.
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
		{"~> 6.73.0", bound, "~> 6.73.0"},
		{"< 6.74.0", bound, "< 6.74.0"},
		{"~> 5.0", bound, "~> 5.0"},
		{"~> 6.73", nil, "~> 6.73"},
		{"not a constraint", bound, "not a constraint"},
	} {
		if got := Bounded(tc.constraint, tc.bound); got != tc.want {
			t.Errorf("%q bounded by %v: got %q, want %q", tc.constraint, tc.bound, got, tc.want)
		}
	}
}
