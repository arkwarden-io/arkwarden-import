// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"context"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/stdinstop"
)

// interruptContext returns ctx, cancelled on the first interrupt or
// SIGTERM, for a whole command: every Import call it makes stops, and the
// run still writes its report. The cause of the cancellation is an
// *importer.Interrupt naming the signal, which importer.Interrupted turns
// into the exit code. After that first signal the handler is removed, so a
// second one stops the process at once, as when a lister or a Terraform
// child doesn't stop. stop releases the handler.
//
// When ctx has standard input reserved (see stdinstop), the end of standard
// input, or an error reading it, is the first interrupt too (see
// watchStdin).
func interruptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	if stdinstop.Reserved(ctx) {
		go watchStdin(os.Stdin, signals)
	}
	return interruptOn(ctx, signals, func() { signal.Stop(signals) })
}

// watchStdin reads in until it ends, or fails, discarding what it reads,
// and then sends an interrupt on signals, as the first Ctrl+C does: a
// program that can't send one, such as a client library on Windows,
// closes the standard input of the process instead. The send never blocks,
// so a signal already waiting is the one that counts. The read can't be
// interrupted: the goroutine ends with the process.
func watchStdin(in io.Reader, signals chan<- os.Signal) {
	_, _ = io.Copy(io.Discard, in)
	select {
	case signals <- os.Interrupt:
	default:
	}
}

// interruptOn returns ctx, cancelled with an *importer.Interrupt by the
// first signal on signals, and the function that releases it; release
// stops the signals, after the first or when the context ends.
func interruptOn(ctx context.Context, signals <-chan os.Signal, release func()) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	var once sync.Once
	stop := func() {
		once.Do(release)
		cancel(context.Canceled)
	}
	go func() {
		select {
		case sig := <-signals:
			cancel(&importer.Interrupt{Signal: sig})
		case <-ctx.Done():
		}
		stop()
	}()
	return ctx, stop
}
