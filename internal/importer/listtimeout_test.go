// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// hang is a call on a stalled connection: it returns only when ctx ends.
func hang(ctx context.Context) ([]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestWithinListTimeoutStopsAHungCall(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		_, err := WithinListTimeout(t.Context(), 50*time.Millisecond, hang)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "--list-timeout 50ms") || !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err %v, want the timeout's", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("WithinListTimeout didn't stop a hanging call at the timeout")
	}
}

func TestWithinListTimeoutPassesOtherResultsOn(t *testing.T) {
	failed := errors.New("access denied")
	if _, err := WithinListTimeout(t.Context(), time.Minute, func(context.Context) ([]string, error) { return nil, failed }); err != failed { //nolint:errorlint // the same error, not wrapped
		t.Errorf("err %v, want the call's own, unwrapped", err)
	}
	got, err := WithinListTimeout(t.Context(), 0, func(ctx context.Context) ([]string, error) {
		if _, ok := ctx.Deadline(); ok {
			t.Error("0 set a deadline, want none")
		}
		return []string{"a"}, nil
	})
	if err != nil || len(got) != 1 {
		t.Errorf("got %v, %v", got, err)
	}
}
