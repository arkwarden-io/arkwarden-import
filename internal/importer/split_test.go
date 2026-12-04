// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// splitResources returns n resources of the services of a call, as even a
// share of each as there is, in a map by service.
func splitResources(n int, services ...string) map[string][]harvest.Resource {
	byService := map[string][]harvest.Resource{}
	for i := range n {
		service := services[i%len(services)]
		byService[service] = append(byService[service], harvest.RecordBare(fmt.Sprintf("id-%d", i), fmt.Sprintf("r%d", i), "aws_instance", "aws"))
	}
	return byService
}

// placeSplit places n resources of two services by the default layout of a
// call, with options, and returns the roots and what the placement says
// was split.
func placeSplit(t *testing.T, options Options, n int) *placement {
	t.Helper()
	options.Out = "out"
	c := &callContext{options: options, cat: catalogue.MustBuiltin("aws"), importID: listerID, scope: "aws/1/eu-west-2"}
	root := "{out}/{provider}/1/eu-west-2/"
	layout := callLayout{pattern: DefaultLayout, root: root}
	p, err := NewRun().place(t.Context(), &rootsProvider{}, c, layout, listing{}, callResources{byService: splitResources(n, "ec2", "sqs")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A root of the default layout with more resources than --split-threshold
// becomes a root for each service under its directory; one with as many,
// or fewer, stays one root.
func TestPlaceSplitsARootOverTheThreshold(t *testing.T) {
	one := filepath.Join("out", "fake", "1", "eu-west-2")
	for _, tc := range []struct {
		name      string
		resources int
		want      []string
	}{
		{"one under", 9, []string{one}},
		{"at the threshold", 10, []string{one}},
		{"one over", 11, []string{filepath.Join(one, "ec2"), filepath.Join(one, "sqs")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := placeSplit(t, Options{Layout: DefaultLayout, SplitThreshold: 10}, tc.resources)
			var got []string
			for dir := range p.byDir {
				got = append(got, dir)
			}
			slices.Sort(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("roots %v, want %v", got, tc.want)
			}
			if split := len(tc.want) > 1; split != (len(p.split) == 1) {
				t.Fatalf("split roots %+v, want split: %v", p.split, split)
			}
			if len(p.split) == 1 {
				want := report.SplitRoot{Path: "fake/1/eu-west-2", Resources: tc.resources, Threshold: 10, Roots: []string{"fake/1/eu-west-2/ec2", "fake/1/eu-west-2/sqs"}, Scope: "aws/1/eu-west-2"}
				if !reflect.DeepEqual(p.split[0], want) {
					t.Errorf("split %+v, want %+v", p.split[0], want)
				}
			}
			total := 0
			for _, imports := range p.byDir {
				total += len(imports)
			}
			if total != tc.resources {
				t.Errorf("%d imports, want %d: a split must keep every resource", total, tc.resources)
			}
		})
	}
}

// A threshold of 0 never splits, a --layout of the command's own is never
// split, and the default layout, spelt out or left empty, is; neither are
// the roots of the configuration file's environments, which merge by
// stack.
func TestPlaceSplitNeverOverridesWhatItShouldNot(t *testing.T) {
	for name, tc := range map[string]struct {
		options Options
		envs    []string
		split   bool
	}{
		"threshold 0":      {Options{Layout: DefaultLayout}, nil, false},
		"explicit layout":  {Options{Layout: "{out}/{provider}/{account}/{region}/{service}/x/", SplitThreshold: 10}, nil, false},
		"empty layout":     {Options{SplitThreshold: 10}, nil, true},
		"default layout":   {Options{Layout: DefaultLayout, SplitThreshold: 10}, nil, true},
		"file environment": {Options{Layout: DefaultLayout, SplitThreshold: 10}, []string{"dev"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if len(tc.envs) > 0 {
				// The file's environments name accounts this test has none
				// of: it only checks what splitDirs makes of them.
				tc.options.Out = "out"
				dirOf := func(string, harvest.Resource) string { return "out/x" }
				got, splits := splitDirs(tc.options, callLayout{root: "{out}/", envNames: tc.envs}, &rootsProvider{}, "", splitResources(20, "ec2"), dirOf, nil)
				if len(splits) != 0 || got("ec2", harvest.RecordBare("i", "n", "aws_instance", "aws")) != "out/x" {
					t.Errorf("split %+v with the file's environments", splits)
				}
				return
			}
			p := placeSplit(t, tc.options, 20)
			if split := len(p.split) > 0; split != tc.split {
				t.Errorf("split roots %+v, want split: %v", p.split, tc.split)
			}
			if want := map[bool]int{true: 2, false: 1}[tc.split]; len(p.byDir) != want {
				t.Errorf("%d roots, want %d", len(p.byDir), want)
			}
		})
	}
}

// With environment tags, each environment's root is counted and split on
// its own, and a small one next to a large one stays whole.
func TestPlaceSplitCountsEachEnvironmentsRoot(t *testing.T) {
	prod := splitResources(12, "ec2", "sqs")
	dev := splitResources(3, "ec2")
	byService := map[string][]harvest.Resource{}
	tags := map[string]map[string]string{}
	for env, resources := range map[string]map[string][]harvest.Resource{"prod": prod, "dev": dev} {
		for service, rs := range resources {
			for _, r := range rs {
				r.Observed.ID = env + r.Observed.ID
				tags[tagKey(r)] = map[string]string{"Env": env}
				byService[service] = append(byService[service], r)
			}
		}
	}
	options := Options{Out: "out", Layout: DefaultLayout, EnvTags: []string{"Env"}, SplitThreshold: 10}
	c := &callContext{options: options, cat: catalogue.MustBuiltin("aws"), importID: listerID}
	root := "{out}/envs/{env}/{provider}/1/eu-west-2/"
	layout := callLayout{pattern: root, root: root}
	p, err := NewRun().place(t.Context(), &rootsProvider{}, c, layout, listing{tags: tags}, callResources{byService: byService}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for dir := range p.byDir {
		got = append(got, filepath.ToSlash(dir))
	}
	slices.Sort(got)
	want := []string{"out/envs/dev/fake/1/eu-west-2", "out/envs/prod/fake/1/eu-west-2/ec2", "out/envs/prod/fake/1/eu-west-2/sqs"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("roots %v, want %v", got, want)
	}
}

// What a split produces doesn't depend on the order the services are
// visited in.
func TestPlaceSplitIsDeterministic(t *testing.T) {
	first := placeSplit(t, Options{Layout: DefaultLayout, SplitThreshold: 5}, 30)
	for range 20 {
		again := placeSplit(t, Options{Layout: DefaultLayout, SplitThreshold: 5}, 30)
		if !reflect.DeepEqual(first.byDir, again.byDir) || !reflect.DeepEqual(first.split, again.split) {
			t.Fatalf("a second placement differs:\n%+v\n%+v", first.split, again.split)
		}
	}
}
