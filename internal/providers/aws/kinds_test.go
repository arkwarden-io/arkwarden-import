// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package aws

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/smithy-go"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// kindFailure is one kind of a lister that lists several: failing is what
// a fake fails to fail the kind's list, and typ the type of the resources
// the fake lists for it.
type kindFailure struct {
	failing, typ string
}

// assertKindFailures lists with a fake that fails the list of each kind in
// turn, the others answering with resources: the kinds that listed are
// kept, those of the failed kind are not, and the listing reads as partial,
// with the failure of the kind that failed. ctxFor makes the fake that
// fails failing with an error whose code is code. A kind whose failing is
// "" is one the fake can't fail: it is only checked to be kept.
func assertKindFailures(t *testing.T, newLister func() harvest.Lister, ctxFor func(t *testing.T, failing string) context.Context, code string, kinds ...kindFailure) {
	t.Helper()
	for _, failed := range kinds {
		if failed.failing == "" {
			continue
		}
		t.Run(failed.failing, func(t *testing.T) {
			t.Parallel()
			resources, err := listChecked(ctxFor(t, failed.failing), t, newLister(), harvest.Settings{})
			assertRecordedError(t, err, code)
			if !harvest.IsPartial(err) {
				t.Errorf("the listing failed whole, want it partial: %v", err)
			}
			for _, kind := range kinds {
				got := resourceIDs(resources, kind.typ)
				if kind == failed && len(got) > 0 {
					t.Errorf("listed %s %v, whose list failed", kind.typ, got)
				}
				if kind != failed && len(got) == 0 {
					t.Errorf("left out %s, whose list did not fail", kind.typ)
				}
			}
		})
	}
}

// A kind that fails leaves out only itself, and the listing reads as
// partial, with the failures of the others it was given; every kind
// failing is the listing's failure, and an error that leaves nothing out is
// no failure.
func TestListKinds(t *testing.T) {
	t.Parallel()
	denied := &smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"}
	gone := &smithy.GenericAPIError{Code: "ResourceNotFoundException"}
	ok := func() error { return nil }
	fail := func(err error) func() error { return func() error { return err } }

	t.Run("none fail", func(t *testing.T) {
		t.Parallel()
		if err := listKinds(&harvest.Parts{}, kindList{"a", ok}, kindList{"b", ok}); err != nil {
			t.Errorf("want no error, got %v", err)
		}
	})
	t.Run("some fail", func(t *testing.T) {
		t.Parallel()
		var ran []string
		err := listKinds(&harvest.Parts{},
			kindList{"a", func() error { ran = append(ran, "a"); return denied }},
			kindList{"b", func() error { ran = append(ran, "b"); return nil }},
			kindList{"c", func() error { ran = append(ran, "c"); return denied }},
		)
		if !harvest.IsPartial(err) || !strings.Contains(err.Error(), "a: api error AccessDenied") || !strings.Contains(err.Error(), "c: api error AccessDenied") {
			t.Errorf("want a partial error naming a and c, got %v", err)
		}
		if strings.Join(ran, "") != "abc" {
			t.Errorf("a failed list stopped the others: ran %v", ran)
		}
	})
	t.Run("all fail", func(t *testing.T) {
		t.Parallel()
		err := listKinds(&harvest.Parts{}, kindList{"a", fail(denied)}, kindList{"b", fail(denied)})
		if err == nil || harvest.IsPartial(err) || !errors.Is(err, denied) {
			t.Errorf("want the listing failed whole, got %v", err)
		}
	})
	t.Run("the parts of the listing stay", func(t *testing.T) {
		t.Parallel()
		var parts harvest.Parts
		parts.Add(nil, "tags of x", errors.New("boom"))
		err := listKinds(&parts, kindList{"a", fail(denied)}, kindList{"b", ok})
		if !harvest.IsPartial(err) || !strings.Contains(err.Error(), "tags of x: boom") || !strings.Contains(err.Error(), "a: api error") {
			t.Errorf("want a partial error with both failures, got %v", err)
		}
		// Every kind failing is the listing's failure, with the parts'.
		err = listKinds(&parts, kindList{"a", fail(denied)})
		if err == nil || harvest.IsPartial(err) || !strings.Contains(err.Error(), "tags of x: boom") {
			t.Errorf("want the listing failed whole, naming the parts, got %v", err)
		}
	})
	t.Run("nothing left out", func(t *testing.T) {
		t.Parallel()
		if err := listKinds(&harvest.Parts{}, kindList{"a", fail(gone)}, kindList{"b", ok}); err != nil {
			t.Errorf("want a list that says it is gone to be no failure, got %v", err)
		}
		if err := listKinds(&harvest.Parts{}, kindList{"a", fail(gone)}); err != nil {
			t.Errorf("want no error for the only list saying it is gone, got %v", err)
		}
	})
}
