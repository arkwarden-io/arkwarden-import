// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfstate

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// timedStore is a bucket in memory that streams its objects with the time
// each was last written, where at has one.
type timedStore struct {
	fakeStore
	at map[string]time.Time
}

func (s timedStore) Open(ctx context.Context, bucket, key string) (io.ReadCloser, error) {
	content, err := s.Get(ctx, bucket, key)
	if err != nil || content == nil {
		return nil, err
	}
	return WithModTime(io.NopCloser(bytes.NewReader(content)), s.at[key]), nil
}

// Read gives each Document the time its store says the state was last
// written, in UTC: an object's, or a file's modification time. An object
// the store gives no time for, a store that does not stream, and Parse
// give none.
func TestReadSetsModifiedAt(t *testing.T) {
	t.Parallel()
	modules := string(fixture(t, "modules.tfstate"))
	at := time.Date(2025, 4, 2, 11, 30, 0, 0, time.FixedZone("CET", 3600))
	s3 := timedStore{
		fakeStore: fakeStore{bucket: "acme", keys: map[string]string{"a/terraform.tfstate": modules, "b/terraform.tfstate": modules}},
		at:        map[string]time.Time{"a/terraform.tfstate": at},
	}
	gcs := fakeStore{bucket: "acme", keys: map[string]string{"a/default.tfstate": modules}}
	stores := Stores{
		S3:  func(context.Context, string, string) (ObjectStore, error) { return s3, nil },
		GCS: func(context.Context) (ObjectStore, error) { return gcs, nil },
	}

	docs, err := Read(t.Context(), "s3://acme/", stores)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]time.Time{}
	for _, d := range docs {
		got[d.Source] = d.ModifiedAt
	}
	if a := got["s3://acme/a/terraform.tfstate"]; !a.Equal(at) || a.Location() != time.UTC {
		t.Errorf("an object with a time: %v, want %v in UTC", a, at)
	}
	if b, ok := got["s3://acme/b/terraform.tfstate"]; !ok || !b.IsZero() {
		t.Errorf("an object without a time: %v (read %t), want none", b, ok)
	}

	docs, err = Read(t.Context(), "gs://acme/", stores)
	if err != nil || len(docs) != 1 || !docs[0].ModifiedAt.IsZero() {
		t.Errorf("a store that does not stream: %+v, %v", docs, err)
	}

	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(path, []byte(modules), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	for _, location := range []string{path, filepath.Dir(path)} {
		docs, err = Read(t.Context(), location, stores)
		if err != nil || len(docs) != 1 || !docs[0].ModifiedAt.Equal(at) || docs[0].ModifiedAt.Location() != time.UTC {
			t.Errorf("%s: a file's time is %+v, %v; want %v", location, docs, err, at)
		}
	}

	doc, err := Parse([]byte(modules), "w")
	if err != nil || !doc.ModifiedAt.IsZero() {
		t.Errorf("Parse: %v, %v", doc.ModifiedAt, err)
	}
}

// WithModTime returns a reader as it is for a zero time, and ModTime gives
// a reader without one none.
func TestWithModTime(t *testing.T) {
	t.Parallel()
	rc := io.NopCloser(strings.NewReader("x"))
	if WithModTime(rc, time.Time{}) != rc {
		t.Error("a zero time wraps the reader")
	}
	if WithModTime(nil, time.Now()) != nil {
		t.Error("a nil reader is wrapped")
	}
	if !ModTime(rc).IsZero() {
		t.Error("a reader without a time has one")
	}
	at := time.Date(2025, 4, 2, 10, 30, 0, 0, time.UTC)
	timed := WithModTime(rc, at)
	if !ModTime(timed).Equal(at) {
		t.Errorf("ModTime: %v, want %v", ModTime(timed), at)
	}
	if content, err := io.ReadAll(timed); err != nil || string(content) != "x" {
		t.Errorf("content: %q, %v", content, err)
	}
}
