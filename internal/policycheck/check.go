// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// Namespace is the OPA package the policies of this stage are in, which
// conftest runs and no other.
const Namespace = gate.InventoryNamespace

// Request is one run of the policies.
type Request struct {
	// Dir holds the input files, one per entry, named as inputFile does
	// (00000000.json, ...), and nothing else.
	Dir string
	// Policies are the directories of the Rego policies, absolute paths.
	Policies []string
}

// Runner runs the policies on the files of a request and returns
// conftest's JSON report of them.
type Runner interface {
	Run(ctx context.Context, req Request) ([]byte, error)
}

// Conftest runs conftest as the gate does its policies: local policies
// only, nothing fetched, without the built-in functions that reach the
// network or read files, and with the environment without credentials.
type Conftest struct {
	// Path is the conftest binary: gate.ConftestBinary on PATH if empty.
	Path string
}

// ErrNoConftest says conftest isn't installed. A check asked for is never
// left out quietly.
var ErrNoConftest = errors.New("conftest isn't installed, and the policy check needs it on PATH")

// path returns the conftest binary to run.
func (c Conftest) path() (string, error) {
	if c.Path != "" {
		return c.Path, nil
	}
	path, err := exec.LookPath(gate.ConftestBinary)
	if errors.Is(err, exec.ErrNotFound) {
		return "", ErrNoConftest
	}
	if err != nil {
		return "", fmt.Errorf("finding %s: %w", gate.ConftestBinary, err)
	}
	return path, nil
}

// Run runs conftest on the input files of req, in the namespace
// "inventory".
func (c Conftest) Run(ctx context.Context, req Request) ([]byte, error) {
	path, err := c.path()
	if err != nil {
		return nil, err
	}
	content, err := gate.ConftestCapabilities()
	if err != nil {
		return nil, fmt.Errorf("OPA capabilities: %w", err)
	}
	// Beside the inputs, not among them: conftest tests the directory it
	// is given.
	scratch, err := os.MkdirTemp("", "arkwarden-import-policy-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	capabilities := filepath.Join(scratch, "capabilities.json")
	if err := os.WriteFile(capabilities, content, 0o600); err != nil {
		return nil, err
	}
	args := []string{"test", "--parser=json", "--namespace=" + Namespace, "--output=json", "--no-color", "--no-fail", "--capabilities=" + capabilities}
	for _, p := range req.Policies {
		args = append(args, "--policy="+p)
	}
	args = append(args, "--", ".")
	return gate.RunScanner(ctx, req.Dir, path, args...)
}

// Check judges the entries of f against the policies in the directories
// policies, which must be absolute paths, and returns the findings in a
// stable order: by resource, rule, level and message. The same file and
// policies give the same findings in the same order. It makes no cloud
// call.
//
// A policy that doesn't compile, or conftest missing, is an error, not an
// empty result: a check asked for isn't skipped. A file without entries
// has nothing to judge, and runs nothing.
func Check(ctx context.Context, runner Runner, f *selection.File, policies []string) ([]Finding, error) {
	if len(policies) == 0 {
		return nil, errors.New("policy check: no policy directory")
	}
	for _, p := range policies {
		if !filepath.IsAbs(p) {
			return nil, fmt.Errorf("policy check: %s isn't an absolute path", p)
		}
	}
	inputs := Inputs(f)
	if len(inputs) == 0 {
		return nil, nil
	}
	return run(ctx, runner, inputs, policies)
}

// run runs the policies on inputs and returns their findings.
func run(ctx context.Context, runner Runner, inputs []Input, policies []string) ([]Finding, error) {
	dir, err := os.MkdirTemp("", "arkwarden-import-policy-input-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	keys := make([]string, len(inputs))
	for i, in := range inputs {
		keys[i] = in.Resource.Key
		content, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, inputFile(i)), content, 0o600); err != nil {
			return nil, err
		}
	}
	out, err := runner.Run(ctx, Request{Dir: dir, Policies: policies})
	if err != nil {
		return nil, fmt.Errorf("policy check: %w", err)
	}
	return parseReport(out, keys)
}
