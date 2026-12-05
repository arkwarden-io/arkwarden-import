// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"reflect"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

func TestNodeOf(t *testing.T) {
	r := harvest.Record("rtb-1", "main", "aws_route_table", "aws", map[string]string{
		"vpc_id": "vpc-1", "main": "true", "as_created": "true", "target_group_arn": "arn:tg", "empty_id": "",
	})
	got := NodeOf(r, "rtb-1")
	want := Node{IDs: []string{"rtb-1"}, Inside: []string{"rtb-1"}, Refs: []string{"arn:tg", "vpc-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// An import ID that isn't the lister's ID names the resource too.
	got = NodeOf(harvest.RecordBare("lister-id", "x", "aws_x", "aws"), "import-id")
	if !reflect.DeepEqual(got.IDs, []string{"import-id", "lister-id"}) {
		t.Errorf("IDs = %v", got.IDs)
	}
}

func TestDependencies(t *testing.T) {
	const (
		vnet   = "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Network/virtualNetworks/vn"
		subnet = vnet + "/subnets/sn"
		group  = "/subscriptions/s/resourceGroups/rg"
	)
	azure := []string{"/subscriptions/"}
	node := func(id string, refs ...string) Node { return Node{IDs: []string{id}, Inside: []string{id}, Refs: refs} }
	for _, tc := range []struct {
		name         string
		chosen, left []Node
		fold         []string
		limit        int
		want         []int
		more         bool
	}{
		{
			name:   "an attribute names a resource that was left out",
			chosen: []Node{node("subnet-1", "vpc-1")},
			left:   []Node{node("vpc-0"), node("vpc-1")},
			limit:  10, want: []int{1},
		},
		{
			name:   "an ID inside another's, through two levels, case aside",
			chosen: []Node{node(subnet)},
			left:   []Node{node("/SUBSCRIPTIONS/s/resourcegroups/RG"), node(vnet), node("/subscriptions/s/resourceGroups/other")},
			fold:   azure, limit: 10, want: []int{1, 0},
		},
		{
			name:   "case counts where nothing says it doesn't",
			chosen: []Node{node("a/b")},
			left:   []Node{node("A")},
			limit:  10,
		},
		{
			name:   "what a dependency refers to goes in too",
			chosen: []Node{node("i-1", "subnet-1")},
			left:   []Node{node("vpc-1"), node("subnet-1", "vpc-1"), node("sg-1")},
			limit:  10, want: []int{1, 0},
		},
		{
			name:   "a cycle ends",
			chosen: []Node{node("a", "b")},
			left:   []Node{node("b", "c"), node("c", "b", "a")},
			limit:  10, want: []int{0, 1},
		},
		{
			name:   "an equal ID is the resource's own, not a reference",
			chosen: []Node{node("bucket-1")},
			left:   []Node{node("bucket-1")},
			limit:  10,
		},
		{
			name:   "a parent doesn't pull in the children inside its ID",
			chosen: []Node{node(group)},
			left:   []Node{node(vnet), node(subnet)},
			fold:   azure, limit: 10,
		},
		{
			name:   "it stops at the limit and says more is left",
			chosen: []Node{node("a", "x-1", "x-2", "x-3")},
			left:   []Node{node("x-1"), node("x-2"), node("x-3")},
			limit:  2, want: []int{0, 1}, more: true,
		},
		{
			name:   "at the limit exactly there is no more",
			chosen: []Node{node("a", "x-1", "x-2")},
			left:   []Node{node("x-1"), node("x-2")},
			limit:  2, want: []int{0, 1},
		},
		{
			name:  "nothing chosen, nothing added",
			left:  []Node{node("x-1")},
			limit: 10,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, more := Dependencies(tc.chosen, tc.left, tc.fold, tc.limit)
			if !reflect.DeepEqual(got, tc.want) || more != tc.more {
				t.Errorf("got %v (more: %v), want %v (more: %v)", got, more, tc.want, tc.more)
			}
		})
	}
}
