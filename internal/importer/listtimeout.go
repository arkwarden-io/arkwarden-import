// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// WithinListTimeout runs call with ctx bounded by timeout (none if it is
// 0), as a service's listing is by --list-timeout, and says so in the
// error of a call the timeout stopped: a connection that stalls fails the
// call at the deadline instead of stalling the run.
func WithinListTimeout[T any](ctx context.Context, timeout time.Duration, call func(context.Context) (T, error)) (T, error) {
	if timeout <= 0 {
		return call(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := call(ctx)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("took longer than --list-timeout %s, so it stopped: %w", timeout, err)
	}
	return v, err
}
