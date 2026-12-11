// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package stdinstop

import "testing"

func TestReserved(t *testing.T) {
	if Reserved(t.Context()) {
		t.Error("a plain context has its standard input reserved")
	}
	if !Reserved(Reserve(t.Context())) {
		t.Error("Reserve did not reserve standard input")
	}
}
