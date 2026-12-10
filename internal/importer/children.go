// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// withChildImports adds to each service's resources the child resources
// the provider lists for them (see harvest.ProviderWithChildImports),
// and returns each child's parent, by tagKey, and the resources it
// couldn't list children for as failures. Each resource takes calls of its
// own, such as an S3 bucket's configuration probes, so up to parallel
// resources are asked at once (one below 1); the children and the
// failures keep the order of the services, by name, and of their
// resources.
func withChildImports(ctx context.Context, provider harvest.Provider, resourcesByService map[string][]harvest.Resource, parallel int, timeout time.Duration) (map[string][]harvest.Resource, map[string]string, []error) {
	parents := map[string]string{}
	withChildren, ok := provider.(harvest.ProviderWithChildImports)
	if !ok {
		return resourcesByService, parents, nil
	}
	type ask struct {
		service  string
		r        harvest.Resource
		children []harvest.Resource
		err      error
	}
	var asks []ask
	for _, service := range slices.Sorted(maps.Keys(resourcesByService)) {
		for _, r := range resourcesByService[service] {
			asks = append(asks, ask{service: service, r: r})
		}
	}
	// A fixed number of workers, not one each: a call may list a hundred
	// thousand resources, most of them of types without children.
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(max(parallel, 1), len(asks)) {
		wg.Go(func() {
			for i := range next {
				asks[i].children, asks[i].err = childImportsSafely(ctx, withChildren, asks[i].r, timeout)
			}
		})
	}
	for i := range asks {
		// What Terraform's list resources returned has no children the
		// provider looks for: they are found by an import ID it lacks.
		if asks[i].r.Observed.Identity == nil {
			next <- i
		}
	}
	close(next)
	wg.Wait()
	var failures []error
	all := make(map[string][]harvest.Resource, len(resourcesByService))
	for service, resources := range resourcesByService {
		all[service] = append([]harvest.Resource(nil), resources...)
	}
	for _, a := range asks {
		if a.err != nil {
			failures = append(failures, fmt.Errorf("%s: %s %s: %w", a.service, a.r.Address.Type, a.r.Observed.ID, a.err))
		}
		for _, c := range a.children {
			parents[tagKey(c)] = tagKey(a.r)
		}
		all[a.service] = append(all[a.service], a.children...)
	}
	return all, parents, failures
}

// childParallel is how many resources withChildImports asks for their
// children at once: as many as services list at once (--list-parallel),
// where the provider lets them, else one.
func childParallel(provider harvest.Provider, options Options) int {
	if !provider.Profile().ConcurrentListing {
		return 1
	}
	return max(options.ListParallel, 1)
}

// childImportsSafely asks p for r's children within timeout (none if it
// is 0), turning a panic into the error, with the stack in the log: a
// provider's bug fails the one resource, as discovery does for a
// service, and the rest of the run goes on.
func childImportsSafely(ctx context.Context, p harvest.ProviderWithChildImports, r harvest.Resource, timeout time.Duration) (children []harvest.Resource, err error) {
	defer func() {
		if v := recover(); v != nil {
			slog.Error(fmt.Sprintf("listing the children of %s %s panicked: %v\n%s", r.Address.Type, r.Observed.ID, v, debug.Stack()))
			children, err = nil, fmt.Errorf("panic: %v (the log has the stack)", v)
		}
	}()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	children, err = p.ChildImports(ctx, r)
	if err != nil && timeout > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("took longer than --list-timeout %s, so it stopped: %w", timeout, err)
	}
	return children, err
}
