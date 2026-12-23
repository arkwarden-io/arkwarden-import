// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package sweep is the last look at what an import wrote. The verification
// gate's secrets check (G6) reads the files of each generated root; the
// promise ("a secret value is never written into the configuration, the
// report or the logs") covers everything else the run writes beside them:
// the report, the checkpoints under .arkwarden-import/, the selection file,
// the drift report and the README of each root. A cloud's error message
// that quotes a value, or a name that is a token, reaches those files
// without passing the gate, so the sweep reads them too, takes out every
// credential it finds and says which files held one, by name and format,
// never by value.
package sweep

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// maxFile is the largest file the sweep reads. A larger one is reported as
// unread, never skipped quietly.
const maxFile = 512 << 20

// Finding is a file that held a credential.
type Finding struct {
	// File is the path of the file, relative to the base the sweep was given,
	// with forward slashes.
	File string
	// Formats name what it held, such as "GitHub token", sorted. Never a
	// value.
	Formats []string
	// Scrubbed says the sweep took the credentials out of the file, and
	// found none when it looked at the file again. A configuration file
	// (.tf, .hcl) isn't edited: the gate's secrets check owns those, and a
	// finding there is for the caller to act on, as is one that isn't
	// Scrubbed.
	Scrubbed bool
}

// String is the finding as a log line, without any value.
func (f Finding) String() string {
	action := "credential not replaced"
	if f.Scrubbed {
		action = "credential replaced"
	}
	return fmt.Sprintf("%s: holds %s (%s)", f.File, strings.Join(f.Formats, ", "), action)
}

// Paths sweeps the files and the directories of paths, which hold what an
// import wrote, and returns what held a credential or one of values, the
// secrets the run knows. Names in the findings are relative to base. In a
// file that isn't configuration, each credential is replaced by
// secretdetect.Redacted, and each of values by the same, where the file is
// written; a JSON file stays valid JSON, with its layout. Terraform's own
// files, state included, are not read, nor are the files of leave, such as
// a root's git-ignored file of secret values, by the path they have under
// paths.
func Paths(base string, paths []string, values []string, leave ...string) ([]Finding, error) {
	var findings []Finding
	seen := map[string]bool{}
	for _, path := range leave {
		seen[filepath.Clean(path)] = true
	}
	visit := func(path string) error {
		if seen[path] {
			return nil
		}
		seen[path] = true
		f, err := sweepFile(base, path, values)
		if err != nil {
			return err
		}
		if f != nil {
			findings = append(findings, *f)
		}
		return nil
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if !info.IsDir() {
			if err := visit(p); err != nil {
				return nil, err
			}
			continue
		}
		err = filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".terraform" || d.Name() == tfrun.WorkspaceStateDir || d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Name() == tfrun.LockFileName || tfrun.LocalStateFile(d.Name()) || !d.Type().IsRegular() {
				return nil
			}
			return visit(path)
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].File < findings[j].File })
	return findings, nil
}

// sweepFile sweeps one file, returning a finding if it held a credential.
func sweepFile(base, path string, values []string) (*Finding, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(base, path)
	if err != nil {
		rel = path
	}
	rel = filepath.ToSlash(rel)
	if info.Size() > maxFile {
		return nil, fmt.Errorf("%s: %d bytes, more than the %d the sweep reads", rel, info.Size(), maxFile)
	}
	content, err := os.ReadFile(path) //nolint:gosec // G304: walks the user's own output directory
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(content, 0) >= 0 {
		return nil, nil // not text
	}
	text := string(content)
	if configuration(path) {
		// Not edited: what Generate moved out is the gate's, and a value the
		// sweep finds here came from outside it.
		found := formatsOf(text, values, false)
		if len(found) == 0 && len(secret.InFile(secret.NewMatcher(values), rel, text)) == 0 {
			return nil, nil
		}
		if len(found) == 0 {
			found = []string{"a secret value"}
		}
		return &Finding{File: rel, Formats: found}, nil
	}

	var (
		out      string
		found    []string
		leftover []string
	)
	if strings.EqualFold(filepath.Ext(path), ".json") {
		docID := secretdetect.JSONHasAWSAccessKeyID(text)
		out, found = scrubJSON(text, values, docID)
		// What is in the result is looked for again, string by string as the
		// JSON means them, as the file is what stays.
		secretdetect.MapJSONStrings(out, func(s string) (string, bool) {
			leftover = append(leftover, formatsOf(s, values, docID)...)
			return s, false
		})
	} else {
		found = formatsOf(text, values, false)
		out = scrubText(text, values, false)
		leftover = formatsOf(out, values, false)
	}
	if len(found) == 0 {
		return nil, nil
	}
	if out != text {
		if err := os.WriteFile(path, []byte(out), info.Mode().Perm()); err != nil { //nolint:gosec // G306: keeps the file's own mode
			return nil, err
		}
	}
	// Scrubbed only where nothing is found in what was written.
	return &Finding{File: rel, Formats: found, Scrubbed: out != text && len(leftover) == 0}, nil
}

// configuration reports whether path is a file of Terraform configuration
// or variables.
func configuration(path string) bool {
	switch {
	case filepath.Base(path) == rootfile.RejectedFileName:
		// What a root held that failed, written as comments and blocks that
		// nothing loads: a document, swept as text.
		return false
	case strings.HasSuffix(path, ".tf"), strings.HasSuffix(path, ".hcl"), strings.HasSuffix(path, ".tfvars"), strings.HasSuffix(path, ".tf.json"), strings.HasSuffix(path, ".tfvars.json"):
		return true
	}
	return false
}

// valueFormat names a value the run knew as a secret.
const valueFormat = "a value the provider marks sensitive"

// formatsOf names what text holds: credential formats, an AWS access key
// pair, and a known value; sorted, and each once.
func formatsOf(text string, values []string, docID bool) []string {
	set := map[string]bool{}
	for _, n := range secretdetect.Found(text) {
		set[n] = true
	}
	if docID && secretdetect.HasAWSSecretKey(text) {
		set["AWS access key pair"] = true
	}
	for _, v := range values {
		if len(v) >= secretdetect.MinSecretLength && strings.Contains(text, v) {
			set[valueFormat] = true
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// redactText is what replaces credentials in a text; a variable so that a
// test can stand in an incomplete one.
var redactText = secretdetect.Redact

// scrubText replaces the credentials and the known values in text.
func scrubText(text string, values []string, docID bool) string {
	for _, v := range values {
		if len(v) >= secretdetect.MinSecretLength {
			text = strings.ReplaceAll(text, v, secretdetect.Redacted)
		}
	}
	out, _ := redactText(text)
	if docID {
		out, _ = secretdetect.RedactAWSSecretKeys(out)
	}
	return out
}

// scrubJSON is scrubText for a JSON document: it works on the value of each
// string, as the JSON means it (an escaped `\u0026` is `&`), and writes
// back only the strings it changes, so that the layout stays.
func scrubJSON(text string, values []string, docID bool) (string, []string) {
	set := map[string]bool{}
	out := secretdetect.MapJSONStrings(text, func(s string) (string, bool) {
		names := formatsOf(s, values, docID)
		for _, n := range names {
			set[n] = true
		}
		return scrubText(s, values, docID), len(names) > 0
	})
	found := make([]string, 0, len(set))
	for n := range set {
		found = append(found, n)
	}
	sort.Strings(found)
	return out, found
}
