// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package estate ranks the resources of a cloud that no Terraform state
// manages, from what discover already listed: it reads the selection file
// and, where it is there, the inventories discover saved, and makes no cloud
// call and no network call. A resource's rank comes from a table of what its
// type is (a role, a key, a bucket, a log group), and nothing else: no
// attribute is read and nothing is guessed, so the same listing always
// gives the same order, and nothing in it can hold a secret.
package estate

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Tier says how much it matters that nothing manages a resource, by what
// its type is.
type Tier string

// The tiers, from the one that matters most.
const (
	TierCritical Tier = "critical"
	TierHigh     Tier = "high"
	TierMedium   Tier = "medium"
	TierLow      Tier = "low"
)

// Tiers are the tiers, the most important first.
var Tiers = []Tier{TierCritical, TierHigh, TierMedium, TierLow}

// Points is what the tier adds to a resource's score.
func (t Tier) Points() int {
	switch t {
	case TierCritical:
		return 4
	case TierHigh:
		return 3
	case TierMedium:
		return 2
	}
	return 1
}

// Kind is what a resource type is, which sets its tier (see kinds).
type Kind string

// The kinds of resource type, grouped by their tier.
const (
	KindIAM           Kind = "iam"
	KindKeys          Kind = "keys"
	KindNetworkEdge   Kind = "network_edge"
	KindSecrets       Kind = "secrets"
	KindData          Kind = "data"
	KindCompute       Kind = "compute"
	KindMessaging     Kind = "messaging"
	KindNetwork       Kind = "network"
	KindAudit         Kind = "audit"
	KindObservability Kind = "observability"
	KindDNS           Kind = "dns"
	KindOther         Kind = "other"
)

// Kinds are the kinds in the order the ranking puts them, within a score: the
// order of their tiers, and in a tier the order they are listed in here.
var Kinds = []Kind{
	KindIAM, KindKeys, KindNetworkEdge, KindSecrets, KindData,
	KindCompute, KindMessaging, KindNetwork, KindAudit, KindObservability, KindDNS, KindOther,
}

// kinds says each kind's tier.
var kinds = map[Kind]Tier{
	KindIAM:           TierCritical,
	KindKeys:          TierCritical,
	KindNetworkEdge:   TierCritical,
	KindSecrets:       TierCritical,
	KindData:          TierHigh,
	KindCompute:       TierMedium,
	KindMessaging:     TierMedium,
	KindNetwork:       TierMedium,
	KindAudit:         TierMedium,
	KindObservability: TierLow,
	KindDNS:           TierLow,
	KindOther:         TierLow,
}

// Rating is what the table says of a resource type.
type Rating struct {
	Tier Tier
	Kind Kind
	// Known is whether the table has the type. A type it lacks, such as one
	// a user's catalogue adds, is low and other.
	Known bool
}

// Reason is the code that says why the type has its tier: tier:iam, tier:data.
// A code, never text, so that nothing from the cloud gets into it.
func (r Rating) Reason() string {
	return "tier:" + string(r.Kind)
}

//go:embed tiers.txt
var tiersFile string

// tierTable is the table, read once from tiersFile.
var tierTable = sync.OnceValue(func() map[string]Rating {
	table, err := parseTiers(tiersFile)
	if err != nil {
		// The file is built into the binary and a test reads it.
		panic("estate: tiers.txt: " + err.Error())
	}
	return table
})

// parseTiers reads a table: one type and its kind to a line, # for comments.
func parseTiers(content string) (map[string]Rating, error) {
	table := map[string]Rating{}
	for n, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("line %d: want a type and a kind, got %q", n+1, line)
		}
		kind := Kind(fields[1])
		tier, ok := kinds[kind]
		if !ok {
			return nil, fmt.Errorf("line %d: %q is not a kind", n+1, fields[1])
		}
		if _, dup := table[fields[0]]; dup {
			return nil, fmt.Errorf("line %d: %s is in the table twice", n+1, fields[0])
		}
		table[fields[0]] = Rating{Tier: tier, Kind: kind, Known: true}
	}
	return table, nil
}

// Rate returns what the table says of typ.
func Rate(typ string) Rating {
	if r, ok := tierTable()[typ]; ok {
		return r
	}
	return Rating{Tier: kinds[KindOther], Kind: KindOther}
}

// RatedTypes returns the types the table has, sorted.
func RatedTypes() []string {
	table := tierTable()
	types := make([]string, 0, len(table))
	for typ := range table {
		types = append(types, typ)
	}
	slices.Sort(types)
	return types
}

// Origin is how a resource was made, from the audit log. Nothing reads the
// audit log yet, so every resource has OriginNotLooked.
type Origin string

// The origins, and what each adds to the score.
const (
	// OriginNotLooked: the origin wasn't looked up.
	OriginNotLooked Origin = ""
	OriginClickOps  Origin = "clickops"
	OriginAPI       Origin = "api"
	OriginUnknown   Origin = "unknown"
	OriginOtherIaC  Origin = "other_iac"
	OriginIaC       Origin = "iac"
)

// Signals are what a resource's score is worked out from, besides its tier.
type Signals struct {
	Tier   Tier
	Origin Origin
	// ChangedRecently is whether it changed in the last 14 days.
	ChangedRecently bool
}

// Score is the one place the weights are: the tier's points, 2 more for a
// resource made by hand in a console, 1 more for one made by a script or an
// API call, or whose origin was looked up and couldn't be told, and 1 more for
// a recent change. A resource whose origin was made with infrastructure as
// code and isn't imported is a missing import, not a risk, so it ranks by
// its tier alone, as does one whose origin wasn't looked up.
func Score(s Signals) int {
	score := s.Tier.Points()
	switch s.Origin {
	case OriginClickOps:
		score += 2
	case OriginAPI, OriginUnknown:
		score++
	}
	if s.ChangedRecently {
		score++
	}
	return score
}
