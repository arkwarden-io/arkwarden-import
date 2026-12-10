// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// Engine is a Runner that also says which release it is, which the
// findings are stamped with.
type Engine interface {
	Runner
	// Version describes the engine's releases in one line, such as
	// "conftest 0.71.1, OPA 1.21.1".
	Version(ctx context.Context) (string, error)
}

// Version returns the releases of conftest and OPA, as `conftest
// --version` says them.
func (c Conftest) Version(ctx context.Context) (string, error) {
	path, err := c.path()
	if err != nil {
		return "", err
	}
	// In a directory of its own, so that it reads no file of the one
	// arkwarden-import runs in.
	dir, err := os.MkdirTemp("", "arkwarden-import-policy-version-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	out, err := gate.RunScanner(ctx, dir, path, "--version")
	if err != nil {
		return "", err
	}
	return parseVersion(string(out)), nil
}

// parseVersion turns the lines "Conftest: 0.71.1" and "OPA: 1.21.1" of
// `conftest --version` into "conftest 0.71.1, OPA 1.21.1". Output of
// another shape is kept as it is, on one line.
func parseVersion(out string) string {
	var parts []string
	for _, line := range strings.Split(out, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if name, value = strings.TrimSpace(name), strings.TrimSpace(value); ok && name != "" && value != "" {
			if strings.EqualFold(name, "conftest") {
				name = "conftest"
			}
			parts = append(parts, name+" "+value)
		}
	}
	if len(parts) == 0 {
		return strings.Join(strings.Fields(out), " ")
	}
	return strings.Join(parts, ", ")
}

// Digest returns the digest the policy header of a selection file has:
// sha256 over the engine's version and the Rego files in the directories
// policies, by their paths in their directory and their content. The
// order of the directories doesn't matter. A policy that changes, or
// another engine, gives another digest.
func Digest(engine string, policies []string) (string, error) {
	dirs := make([]string, 0, len(policies))
	for _, dir := range policies {
		h := sha256.New()
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".rego" {
				return err
			}
			// Follows a symlink, as conftest does: an edited target is an
			// edited policy.
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			content, err := os.ReadFile(path) //nolint:gosec // G122: walks the user's own directory and reads regular files; no untrusted concurrent writer
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(content))
			h.Write(content)
			return nil
		})
		if err != nil {
			return "", fmt.Errorf("policy digest: %w", err)
		}
		dirs = append(dirs, hex.EncodeToString(h.Sum(nil)))
	}
	slices.Sort(dirs)
	h := sha256.New()
	fmt.Fprintf(h, "engine %s\x00", engine)
	for _, d := range dirs {
		fmt.Fprintf(h, "dir %s\x00", d)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// InputsDigest returns the digest of what the policies see of the entries
// of f: sha256 over their inputs, in the order Inputs gives them. The
// findings on the entries and the notes don't enter it, so it changes
// when an entry is edited in what a policy sees, and not when it is judged
// again.
func InputsDigest(f *selection.File) (string, error) {
	content, err := json.Marshal(Inputs(f))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Verify checks that the policies in the directories policies can run:
// that conftest can be run and the policies compile, by running them on
// one input that stands for no resource, whatever they say about it. It
// judges nothing: a rule that finds fault with the empty entry is not a
// finding. A policy that doesn't compile is an error with OPA's words,
// as is one without a rule in package inventory.
func Verify(ctx context.Context, runner Runner, policies []string) error {
	if len(policies) == 0 {
		return errors.New("policy check: no policy directory")
	}
	for _, p := range policies {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("policy check: %s isn't an absolute path", p)
		}
	}
	empty := Input{Version: InputVersion, Resource: Resource{Key: "empty", Tags: map[string]string{}, Unread: []string{}}}
	_, err := run(ctx, runner, []Input{empty}, policies)
	return err
}

// Evaluate judges the entries of f against the policies in the
// directories policies, as Check does, and records what they said on the
// entries and in f's policy header (see Apply). It returns the summary of
// the findings on the entries that include a resource. It decides
// nothing: no entry's include changes.
func Evaluate(ctx context.Context, engine Engine, f *selection.File, policies []string) (*report.DiscoveryPolicy, error) {
	summary, _, err := judge(ctx, engine, f, policies, false)
	return summary, err
}

// Judge is Evaluate for the import that is about to read the cloud: when
// the policy header of f says the same policies and engine judged the
// entries as they are now (the digests of both match), it trusts the
// findings on the entries and runs nothing, and says so; else it judges
// and records, as Evaluate does. The findings are those of the entries
// that include a resource.
func Judge(ctx context.Context, engine Engine, f *selection.File, policies []string) (summary *report.DiscoveryPolicy, reused bool, err error) {
	return judge(ctx, engine, f, policies, true)
}

func judge(ctx context.Context, engine Engine, f *selection.File, policies []string, reuse bool) (*report.DiscoveryPolicy, bool, error) {
	version, err := engine.Version(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("policy check: %w", err)
	}
	digest, err := Digest(version, policies)
	if err != nil {
		return nil, false, err
	}
	inputs, err := InputsDigest(f)
	if err != nil {
		return nil, false, err
	}
	if reuse && f.Policy != nil && f.Policy.Digest == digest && f.Policy.Inputs == inputs {
		return Summarize(f), true, nil
	}
	findings, err := Check(ctx, engine, f, policies)
	if err != nil {
		return nil, false, err
	}
	Apply(f, findings, selection.PolicyRun{Digest: digest, Inputs: inputs, Engine: version})
	return Summarize(f), false, nil
}

// Apply records findings on the entries of f they are about, each entry's
// sorted by rule, message and level, replaces what an earlier judgement
// left there, and sets f's policy header to run. Entries without findings
// have none, and no entry's include changes.
func Apply(f *selection.File, findings []Finding, run selection.PolicyRun) {
	byKey := map[string][]selection.PolicyFinding{}
	for _, finding := range findings {
		byKey[finding.Resource] = append(byKey[finding.Resource], selection.PolicyFinding{
			Rule: finding.Rule, Level: string(finding.Level), Message: finding.Message, Stage: finding.Stage,
		})
	}
	for k, list := range byKey {
		slices.SortFunc(list, func(a, b selection.PolicyFinding) int {
			return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Message, b.Message), cmp.Compare(a.Level, b.Level), cmp.Compare(a.Stage, b.Stage))
		})
		byKey[k] = slices.Compact(list)
	}
	for i := range f.Resources {
		f.Resources[i].Policy = byKey[keyOf(f.Resources[i])]
	}
	f.Policy = &run
}

// Summarize counts what the policies said about the entries of f that
// include a resource, from the findings on the entries. The findings are
// in the order of the resources' keys, then rule, message and level: the
// same file gives the same summary. Counting a resource once: it fails if
// any of its findings is a deny, else it is a warning.
func Summarize(f *selection.File) *report.DiscoveryPolicy {
	s := &report.DiscoveryPolicy{Findings: []report.DiscoveryPolicyFinding{}}
	if f.Policy != nil {
		s.Digest, s.Engine = f.Policy.Digest, f.Policy.Engine
	}
	entries := slices.Clone(f.Resources)
	sort.SliceStable(entries, func(i, j int) bool { return keyOf(entries[i]) < keyOf(entries[j]) })
	for _, r := range entries {
		if !r.Include {
			continue
		}
		s.Selected++
		if len(r.Policy) == 0 {
			continue
		}
		s.Breaking++
		if slices.ContainsFunc(r.Policy, func(p selection.PolicyFinding) bool { return Level(p.Level) == Deny }) {
			s.Failures++
		} else {
			s.Warnings++
		}
		for _, p := range r.Policy {
			s.Findings = append(s.Findings, report.DiscoveryPolicyFinding{Resource: keyOf(r), Rule: p.Rule, Level: p.Level, Message: p.Message, Stage: p.Stage})
		}
	}
	return s
}
