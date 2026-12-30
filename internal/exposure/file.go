// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package exposure

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Dir is where the answers are kept, in the output directory: one private
// file for each Import call, named as the call's inventory is. They hold no
// rule and no IP address.
var Dir = filepath.Join(".arkwarden-import", "exposure")

// Version is the format of the files.
const Version = 1

// File is the answers of one Import call.
type File struct {
	Version  int      `json:"version"`
	Provider string   `json:"provider"`
	Scope    string   `json:"scope,omitempty"`
	Records  []Record `json:"resources"`
}

// Record is the answer for one resource.
type Record struct {
	Type string `json:"type"`
	// ID is the ID Terraform imports the resource by, or the ID listed for
	// one it can't import.
	ID     string   `json:"id"`
	Public string   `json:"public"`
	Ports  []string `json:"ports,omitempty"`
	Why    Reason   `json:"why,omitempty"`
}

// NewRecord is a as the file keeps it.
func NewRecord(typ, id string, a Answer) Record {
	return Record{Type: typ, ID: id, Public: a.Verdict().String(), Ports: a.Ports().Strings(), Why: a.Why()}
}

// maxPortLabels is how many ranges a resource's labels name before
// public_port:more.
const maxPortLabels = 16

// portRange is a range as Ports.Strings writes it.
var portRange = regexp.MustCompile(`^(all|(tcp|udp)/[0-9]{1,5}(-[0-9]{1,5})?)$`)

// Labels are what an export says of the resource: public:yes, no or
// unknown, and for yes public_port: for each range, 16 at most and then
// public_port:more. The reason is not among them. A file is read from the
// output directory, so anything no run writes is left out.
func (r Record) Labels() []string {
	switch r.Public {
	case Yes.String(), No.String(), Unknown.String():
	default:
		return nil
	}
	labels := []string{"public:" + r.Public}
	if r.Public != Yes.String() {
		return labels
	}
	n := 0
	for _, p := range r.Ports {
		if !portRange.MatchString(p) {
			continue
		}
		if n == maxPortLabels {
			return append(labels, "public_port:more")
		}
		labels = append(labels, "public_port:"+p)
		n++
	}
	return labels
}

// Encode is the content of the file.
func (f File) Encode() ([]byte, error) { return json.Marshal(f) }

// ReadFile reads one file.
func ReadFile(path string) (File, error) {
	var f File
	content, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(content, &f); err != nil {
		return f, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	if f.Version != Version {
		return f, fmt.Errorf("%s: public access file version %d, want %d: run discover or import again", filepath.Base(path), f.Version, Version)
	}
	return f, nil
}

// ReadDir reads the files of the output directory out, in the order of
// their names; none when the last run did not check.
func ReadDir(out string) ([]File, error) {
	dir := filepath.Join(out, Dir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []File
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		f, err := ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}
