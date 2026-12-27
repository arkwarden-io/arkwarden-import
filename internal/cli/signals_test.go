// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/stdinstop"
)

// The command's context ends with its parent's, and stop releases it.
func TestInterruptContext(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	ctx, stop := interruptContext(parent)
	defer stop()
	cancel()
	<-ctx.Done()

	ctx, stop = interruptContext(t.Context())
	stop()
	if ctx.Err() == nil {
		t.Error("stop left the context running")
	}
}

// The first signal cancels the context with the signal as the cause, and
// releases the handler, so that a second one stops the process.
func TestInterruptOnTheFirstSignal(t *testing.T) {
	signals := make(chan os.Signal, 1)
	released := make(chan struct{})
	ctx, stop := interruptOn(t.Context(), signals, func() { close(released) })
	defer stop()

	signals <- syscall.SIGTERM
	<-ctx.Done()
	var interrupt *importer.Interrupt
	if !errors.As(context.Cause(ctx), &interrupt) || interrupt.Signal != syscall.SIGTERM {
		t.Fatalf("cause %v, want the SIGTERM", context.Cause(ctx))
	}
	select {
	case <-released:
	case <-time.After(10 * time.Second):
		t.Fatal("the handler is still there after the first signal")
	}
	stop() // releases only once
}

// The end of standard input is the first interrupt: what is written before
// it is discarded, and the interrupt is the one Ctrl+C is, with its exit
// code.
func TestInterruptContextStopsOnStdinClose(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	stdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = stdin }()

	ctx, stop := interruptContext(stdinstop.Reserve(t.Context()))
	defer stop()
	if _, err := w.WriteString("some data, which is not a request\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
		t.Fatal("the command stopped before standard input closed")
	case <-time.After(100 * time.Millisecond):
	}
	w.Close()
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the command did not stop when standard input closed")
	}
	var interrupt *importer.Interrupt
	if !errors.As(context.Cause(ctx), &interrupt) || interrupt.Signal != os.Interrupt {
		t.Fatalf("cause %v, want the interrupt", context.Cause(ctx))
	}
	if err := importer.Interrupted(ctx, ctx.Err()); importer.ExitCode(err) != report.ExitInterrupted {
		t.Errorf("exit code %d, want %d", importer.ExitCode(err), report.ExitInterrupted)
	}
}

// Without the option, standard input is not read: it closing changes
// nothing.
func TestInterruptContextIgnoresStdinWithoutTheOption(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	stdin := os.Stdin
	os.Stdin = r
	defer func() { os.Stdin = stdin }()

	ctx, stop := interruptContext(t.Context())
	defer stop()
	w.Close()
	select {
	case <-ctx.Done():
		t.Fatal("the command stopped on standard input closing, without the option")
	case <-time.After(200 * time.Millisecond):
	}
}

// A read error ends the watch too, as an end does; a signal already waiting
// stays the first one, and the send never blocks.
func TestWatchStdin(t *testing.T) {
	signals := make(chan os.Signal, 1)
	watchStdin(errReader{}, signals)
	if got := <-signals; got != os.Interrupt {
		t.Errorf("signal %v, want the interrupt", got)
	}

	signals <- syscall.SIGTERM
	watchStdin(strings.NewReader("data"), signals) // must not block
	if got := <-signals; got != syscall.SIGTERM {
		t.Errorf("signal %v, want the SIGTERM that was waiting", got)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("closed") }

// TestHelperWaitsForAStop is the child process of
// TestStopOnStdinCloseEndsTheProcess: the root command with a command that
// waits to be stopped, which exits as main does. It does nothing in a normal
// test run.
func TestHelperWaitsForAStop(t *testing.T) {
	if os.Getenv("ARKWARDEN_IMPORT_TEST_WAIT") == "" {
		t.Skip("a helper for TestStopOnStdinCloseEndsTheProcess")
	}
	root := NewCmdRoot()
	root.AddCommand(&cobra.Command{
		Use: "wait-for-stop",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := interruptContext(cmd.Context())
			defer stop()
			fmt.Fprintln(os.Stderr, "ready")
			<-ctx.Done()
			return importer.Interrupted(ctx, ctx.Err())
		},
	})
	root.SetArgs(strings.Fields(os.Getenv("ARKWARDEN_IMPORT_TEST_WAIT")))
	if err := root.Execute(); err != nil {
		os.Exit(importer.ExitCode(err))
	}
}

// A process started with the option exits with the interrupt's code when
// its standard input closes, by the flag or by the environment; one started
// without it stays until it is killed.
func TestStopOnStdinCloseEndsTheProcess(t *testing.T) {
	for name, tc := range map[string]struct {
		args string
		env  string
		stop bool
	}{
		"flag":              {"wait-for-stop --stop-on-stdin-close", "", true},
		"environment":       {"wait-for-stop", stopOnStdinCloseEnv + "=true", true},
		"flag over env":     {"wait-for-stop --stop-on-stdin-close=false", stopOnStdinCloseEnv + "=true", false},
		"off":               {"wait-for-stop", "", false},
		"environment false": {"wait-for-stop", stopOnStdinCloseEnv + "=false", false},
	} {
		t.Run(name, func(t *testing.T) {
			c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestHelperWaitsForAStop$")
			c.Env = append(os.Environ(), "ARKWARDEN_IMPORT_TEST_WAIT="+tc.args)
			if tc.env != "" {
				c.Env = append(c.Env, tc.env)
			}
			stdin, err := c.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			stderr, err := c.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := c.Start(); err != nil {
				t.Fatal(err)
			}
			waited := make(chan struct{})
			ready := make(chan struct{})
			go func() {
				sc := bufio.NewScanner(stderr)
				for sc.Scan() {
					if sc.Text() == "ready" {
						close(ready)
						break
					}
				}
				_, _ = io.Copy(io.Discard, stderr)
				close(waited)
			}()
			select {
			case <-ready:
			case <-time.After(30 * time.Second):
				_ = c.Process.Kill()
				t.Fatal("the process never started waiting")
			}
			_, _ = io.WriteString(stdin, "not a request\n")
			stdin.Close()
			done := make(chan error, 1)
			go func() { <-waited; done <- c.Wait() }()
			// Long for the process to stop on a busy machine, short to see that it doesn't.
			wait := time.Second
			if tc.stop {
				wait = 30 * time.Second
			}
			select {
			case err := <-done:
				var exitErr *exec.ExitError
				if !tc.stop {
					t.Fatalf("the process ended on standard input closing, without the option: %v", err)
				}
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != report.ExitInterrupted {
					t.Errorf("process ended with %v, want exit code %d", err, report.ExitInterrupted)
				}
			case <-time.After(wait):
				if tc.stop {
					_ = c.Process.Kill()
					t.Fatal("the process did not stop when standard input closed")
				}
				_ = c.Process.Kill()
				if err := <-done; err == nil {
					t.Error("the killed process reported success")
				}
			}
		})
	}
}
