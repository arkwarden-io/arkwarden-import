// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package stdinstop carries, in a command's context, that its standard
// input is reserved: a program that started arkwarden-import, such as a
// client library on Windows, where it can't send Ctrl+C to a child, closes
// it to ask the command to stop (see --stop-on-stdin-close). While it is
// reserved, nothing reads standard input for a prompt.
package stdinstop

import "context"

type key struct{}

// Reserve returns ctx marked as having its standard input reserved for the
// stop request.
func Reserve(ctx context.Context) context.Context {
	return context.WithValue(ctx, key{}, true)
}

// Reserved reports whether ctx has its standard input reserved: the code
// that would prompt there must fail or take its default instead.
func Reserved(ctx context.Context) bool {
	reserved, _ := ctx.Value(key{}).(bool)
	return reserved
}
