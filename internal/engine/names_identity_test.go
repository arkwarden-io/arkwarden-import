// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"math/rand/v2"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/tftypes"
)

// The imports of what Terraform's list resources returned, by identity,
// are labelled and written the same in whatever order they come, such as
// the two log groups that share a name, and with tidy labels or without.
func TestIdentityImportsInAnyOrderWriteTheSameBlocks(t *testing.T) {
	t.Parallel()
	identity := func(typ, name string, kv ...string) rootfile.Import {
		values := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			values[kv[i]] = kv[i+1]
		}
		return rootfile.Import{Type: typ, Name: name, ID: tftypes.IdentityID(values), Identity: values}
	}
	imports := []rootfile.Import{
		identity("aws_cloudwatch_log_group", "/app/logs", "account_id", "123456789012", "name", "/app/logs", "region", "eu-west-2"),
		identity("aws_cloudwatch_log_group", "/app/logs", "account_id", "123456789012", "name", "/app/logs", "region", "eu-west-1"),
		identity("aws_cloudwatch_log_group", "/app/logs", "account_id", "210987654321", "name", "/app/logs", "region", "eu-west-2"),
		identity("aws_ebs_volume", "vol-0a1", "id", "vol-0a1", "region", "eu-west-2"),
		identity("aws_ebs_volume", "vol-0b2", "id", "vol-0b2", "region", "eu-west-2"),
		identity("aws_ecr_repository", "shop/api", "name", "shop/api", "region", "eu-west-2"),
		identity("aws_sqs_queue", "jobs", "region", "eu-west-2", "name", "jobs", "account_id", "123456789012"),
	}
	for _, tidy := range []bool{false, true} {
		write := func(imports []rootfile.Import) string {
			text, err := rootfile.ImportsFile(labelled(imports, nil, tidy))
			if err != nil {
				t.Fatal(err)
			}
			return string(text)
		}
		want := write(append([]rootfile.Import(nil), imports...))
		rng := rand.New(rand.NewPCG(3, 5))
		for i := range 20 {
			shuffled := append([]rootfile.Import(nil), imports...)
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			if got := write(shuffled); got != want {
				t.Errorf("tidy %v, shuffle %d:\n%s\nwant:\n%s", tidy, i, got, want)
			}
		}
	}
}
