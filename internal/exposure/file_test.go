// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package exposure

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRecordLabels(t *testing.T) {
	t.Parallel()
	var many Ports
	for i := range 20 {
		many = many.Union(PortRange(TCP, 1000+2*i, 1000+2*i))
	}
	for _, c := range []struct {
		record Record
		want   []string
	}{
		{NewRecord("t", "i", Open(PortRange(TCP, 22, 22))), []string{"public:yes", "public_port:tcp/22"}},
		{NewRecord("t", "i", Closed()), []string{"public:no"}},
		// The reason stays in the file.
		{NewRecord("t", "i", Unsure(Stopped)), []string{"public:unknown"}},
		// What a file says that no run writes gets no label.
		{Record{Public: "perhaps"}, nil},
		{Record{Public: "no", Ports: []string{"tcp/22"}}, []string{"public:no"}},
		{Record{Public: "yes", Ports: []string{"203.0.113.9", "tcp/22"}}, []string{"public:yes", "public_port:tcp/22"}},
	} {
		if got := c.record.Labels(); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %q, want %q", c.record, got, c.want)
		}
	}
	got := NewRecord("t", "i", Open(many)).Labels()
	if len(got) != 18 || got[17] != "public_port:more" {
		t.Errorf("20 ranges: %q", got)
	}
	if why := NewRecord("t", "i", Unsure(Stopped)).Why; why != Stopped {
		t.Errorf("why %q", why)
	}
}

func TestReadDir(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	files, err := ReadDir(out)
	if err != nil || files != nil {
		t.Fatalf("no directory: %v, %v", files, err)
	}
	dir := filepath.Join(out, Dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	content, err := File{Version: Version, Provider: "aws", Scope: "aws/1/r", Records: []Record{NewRecord("t", "i", Closed())}}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aws-1.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	files, err = ReadDir(out)
	if err != nil || len(files) != 1 || files[0].Records[0].Public != "no" {
		t.Fatalf("%+v, %v", files, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aws-2.json"), []byte(`{"version":9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDir(out); err == nil {
		t.Fatal("another version was read")
	}
}
