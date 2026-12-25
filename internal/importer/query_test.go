// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/tfquery"
)

// queryProvider is a provider with the query service, whose vpc service
// lists fake_vpc.
type queryProvider struct {
	fakeProvider
}

func (*queryProvider) ServiceNames() []string {
	return []string{harvest.QueryService, "vpc"}
}

func (*queryProvider) Profile() harvest.Profile {
	return harvest.Profile{OptInServices: []string{harvest.QueryService}, ListedTypes: map[string]string{"fake_vpc": "vpc"}}
}

func (*queryProvider) ProviderBlock() map[string]interface{} {
	return map[string]interface{}{"provider": map[string]interface{}{"fake": map[string]interface{}{"region": "eu-west-2"}}}
}

func (p *queryProvider) Lister(name string) (harvest.Lister, error) {
	if name == harvest.QueryService {
		return &harvest.QueryLister{}, nil
	}
	return p.fakeProvider.Lister(name)
}

// The query service needs --query-types, and --query-types the query
// service; OpenTofu, which has no terraform query, is refused, as are
// types of another provider and those a service of arkwarden-import's lists,
// which the error names.
func TestCheckQuery(t *testing.T) {
	t.Parallel()
	query := []string{"vpc", harvest.QueryService}
	for name, tc := range map[string]struct {
		options Options
		want    string
	}{
		"listed":              {Options{Mode: ModeAll, Services: query, QueryTypes: []string{"fake_volume"}}, ""},
		"not used":            {Options{Mode: ModeAll, Services: []string{"vpc"}}, ""},
		"types without query": {Options{Mode: ModeAll, Services: []string{"vpc"}, QueryTypes: []string{"fake_volume"}}, "--query-types names the types the query service lists: add query to --services"},
		"query skipped":       {Options{Mode: ModeAll, Services: query, Skip: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"}}, "add query to --services"},
		"query without types": {Options{Mode: ModeAll, Services: query}, "the query service lists the resource types --query-types names, such as fake_...: name at least one"},
		"tofu":                {Options{Mode: ModeAll, Services: query, QueryTypes: []string{"fake_volume"}, Engine: EngineTofu}, "which OpenTofu doesn't have: use --engine terraform"},
		"another provider's":  {Options{Mode: ModeAll, Services: query, QueryTypes: []string{"aws_ebs_volume"}}, "--query-types: aws_ebs_volume isn't a resource type of fake"},
		"listed by a service": {Options{Mode: ModeAll, Services: query, QueryTypes: []string{"fake_volume", "fake_vpc"}}, "--query-types: fake_vpc is listed by the vpc service: use --services vpc"},
		"wildcard leaves it":  {Options{Mode: ModeAll, Services: []string{"*"}, QueryTypes: []string{"fake_volume"}}, "add query to --services"},
		"wildcard and query":  {Options{Mode: ModeAll, Services: []string{"*", harvest.QueryService}, QueryTypes: []string{"fake_volume"}}, ""},
	} {
		err := checkOnly(&queryProvider{}, tc.options)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

// The query service's lister lists with the query the call gives its
// provider, and the other services list as they do.
func TestListServicesGivesTheQueryServiceItsQuery(t *testing.T) {
	t.Parallel()
	provider := &queryProvider{}
	options := Options{Services: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"}}
	c := callOf(options, "")
	volume := harvest.RecordIdentity(map[string]string{"id": "vol-1", "region": "eu-west-2"}, "vol-1", "fake_volume", "fake")
	var asked harvest.Provider
	c.query = func(p harvest.Provider, _ []harvest.Resource) harvest.Query {
		asked = p
		return func(context.Context) ([]harvest.Resource, error) { return []harvest.Resource{volume}, nil }
	}
	resources, failures, err := listServices(t.Context(), provider, c, 1)
	if err != nil || len(failures) > 0 {
		t.Fatalf("%v, %v", err, failures)
	}
	got := resources[harvest.QueryService]
	if !reflect.DeepEqual(got, []harvest.Resource{volume}) {
		t.Errorf("listed %+v", got)
	}
	if asked != harvest.Provider(provider) {
		t.Error("the query isn't the call's provider's")
	}
}

// The query lists with Terraform at 1.14 or newer, at --terraform-path
// if set, as the toolchain then generates with too.
func TestQueryFindsTerraformWithQuery(t *testing.T) {
	t.Parallel()
	var minimum, explicit string
	r := NewRun()
	r.tools = &callTools{findBinary: func(_ context.Context, b tfrun.Binary, path, _ string) (string, error) {
		minimum, explicit = b.Minimum.String(), path
		return "", errStub
	}}
	options := Options{Services: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"}, TerraformPath: "/opt/terraform", Out: t.TempDir()}
	if _, err := r.query(callOf(options, ""), &queryProvider{}, nil)(t.Context()); !errors.Is(err, errStub) {
		t.Fatalf("got %v", err)
	}
	if minimum != "1.14.0" || explicit != "/opt/terraform" {
		t.Errorf("found Terraform %s at %q", minimum, explicit)
	}
	if got := engineBinaryOf(options).Minimum.String(); got != "1.14.0" {
		t.Errorf("generates with Terraform %s", got)
	}
	if got := engineBinaryOf(Options{Services: []string{"vpc"}}).Minimum.String(); got != "1.5.0" {
		t.Errorf("without the query service, generates with Terraform %s", got)
	}
}

// The query lists with the provider release the call's roots pin, which
// the toolchain then takes as it is, rather than the newest: listing and
// import run one release of the provider.
func TestQueryListsWithTheRootsProvider(t *testing.T) {
	t.Parallel()
	var pins int
	var listedWith rootfile.Provider
	r := NewRun()
	r.tools = &callTools{
		findBinary: func(context.Context, tfrun.Binary, string, string) (string, error) { return "/opt/terraform", nil },
		rootConfig: func(_ context.Context, _, _ string, p rootfile.Provider, _ []moduleConstraint) (*rootFiles, error) {
			pins++
			p.Version = "~> 6.14"
			return &rootFiles{provider: p}, nil
		},
		query: func(_ context.Context, req tfquery.Request) ([]harvest.Resource, error) {
			listedWith = req.Provider
			return nil, nil
		},
	}
	options := Options{Services: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"}, Modules: ModulesNone, Out: t.TempDir()}
	c := callOf(options, "")
	if _, err := r.query(c, &queryProvider{}, nil)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if listedWith.Version != "~> 6.14" || listedWith.Config["region"] != "eu-west-2" {
		t.Errorf("listed with %+v", listedWith)
	}
	tools, err := r.toolchain(t.Context(), &queryProvider{}, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if pins != 1 || tools.root.provider.Version != "~> 6.14" {
		t.Errorf("pinned %d times, the roots at %q", pins, tools.root.provider.Version)
	}
}

// moduleQueryProvider is queryProvider with the curated modules of aws.
type moduleQueryProvider struct{ queryProvider }

func (*moduleQueryProvider) Profile() harvest.Profile {
	return harvest.Profile{OptInServices: []string{harvest.QueryService}, ListedTypes: map[string]string{"fake_vpc": "vpc"}, Modules: "aws", Source: "hashicorp/aws"}
}

// The query service and the toolchain resolve the roots' pin from the
// same modules, and calls run at once: each module's releases are looked
// up in the registry once for the command, a module the registry doesn't
// have too, and every call resolves what it would looking them up itself.
func TestModuleReleasesLookedUpOncePerCommand(t *testing.T) {
	t.Parallel()
	tested := map[string]string{}
	for _, a := range adapters.Builtin().For("aws") {
		module, _, _ := strings.Cut(a.Source, "//")
		tested["/v1/modules/"+module+"/versions"] = a.Version
	}
	missing := "/v1/modules/terraform-aws-modules/s3-bucket/aws/versions"
	var mu sync.Mutex
	requests := map[string]int{}
	answer := func(w http.ResponseWriter, r *http.Request) {
		version, ok := tested[r.URL.Path]
		if !ok || r.URL.Path == missing {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"modules":[{"versions":[{"version":"99.0.0"},{"version":%q,"root":{"providers":[{"name":"aws","source":"hashicorp/aws","version":">= 6.0"}]}}]}]}`, version)
	}
	// The engine remembers the registry's answers by URL, so what the
	// calls should resolve comes from a registry of its own.
	reference := httptest.NewServer(http.HandlerFunc(answer))
	defer reference.Close()
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path]++
		mu.Unlock()
		answer(w, r)
	}))
	defer registry.Close()
	lookUpIn := func(server *httptest.Server) func(context.Context, string) ([]versions.ModuleRelease, error) {
		return func(ctx context.Context, source string) ([]versions.ModuleRelease, error) {
			return versions.ModuleReleases(ctx, server.Client(), server.URL, source)
		}
	}
	provider := &moduleQueryProvider{}
	listed := []harvest.Resource{
		harvest.RecordBare("vpc-1", "main", "aws_vpc", "aws"),
		harvest.RecordBare("logs", "logs", "aws_s3_bucket", "aws"),
	}
	selected := map[string][]harvest.Resource{"vpc": listed}
	_, wantNewer, wantConstraints := resolveAdapters(t.Context(), lookUpIn(reference), applicableAdapters(adapters.Builtin().For("aws"), selected), "hashicorp/aws", false, nil)
	if len(wantConstraints) != 1 || len(wantNewer) != 1 {
		t.Fatalf("looking up without the memo: %+v, %+v", wantNewer, wantConstraints)
	}

	var pinned [][]moduleConstraint
	r := NewRun()
	r.tools = &callTools{
		findBinary:     func(context.Context, tfrun.Binary, string, string) (string, error) { return "/opt/terraform", nil },
		moduleReleases: lookUpIn(registry),
		rootConfig: func(_ context.Context, _, _ string, p rootfile.Provider, constraints []moduleConstraint) (*rootFiles, error) {
			mu.Lock()
			pinned = append(pinned, constraints)
			mu.Unlock()
			return &rootFiles{provider: p}, nil
		},
		query: func(context.Context, tfquery.Request) ([]harvest.Resource, error) { return nil, nil },
	}
	options := Options{Services: []string{"vpc", harvest.QueryService}, QueryTypes: []string{"fake_volume"}, Modules: ModulesRegistry, Out: t.TempDir()}
	const calls = 4
	newer := make([][]report.ModuleVersion, calls)
	errs := make([]error, calls)
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			c := callOf(options, "")
			if _, errs[i] = r.query(c, provider, listed)(t.Context()); errs[i] != nil {
				return
			}
			var tools *toolchain
			if tools, errs[i] = r.toolchain(t.Context(), provider, c, selected); errs[i] == nil {
				newer[i] = tools.newer
			}
		})
	}
	wg.Wait()

	for i := range calls {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if !reflect.DeepEqual(newer[i], wantNewer) {
			t.Errorf("call %d: newer releases %+v, want %+v", i, newer[i], wantNewer)
		}
	}
	if len(pinned) != calls {
		t.Errorf("pinned %d times for %d calls", len(pinned), calls)
	}
	for _, constraints := range pinned {
		if got, want := fmt.Sprint(constraintStrings(constraints)), fmt.Sprint(constraintStrings(wantConstraints)); got != want {
			t.Errorf("pinned with %s, want %s", got, want)
		}
	}
	if len(requests) != 2 {
		t.Errorf("looked up %v", requests)
	}
	for path, n := range requests {
		if n != 1 {
			t.Errorf("%s: looked up %d times", path, n)
		}
	}
}

// constraintStrings are the module versions of constraints and what they
// accept, to compare.
func constraintStrings(constraints []moduleConstraint) []string {
	var s []string
	for _, c := range constraints {
		s = append(s, c.module+" "+c.version+" "+c.constraint.String())
	}
	return s
}

// A resource Terraform's list resources returned is imported by its
// identity, told by the identity's ID whatever the catalogue says of its
// type, and has no fallback; discover's inventory keeps its identity.
func TestImportBlocksByIdentity(t *testing.T) {
	t.Parallel()
	identity := map[string]string{"account_id": "123456789012", "name": "/app", "region": "eu-west-2"}
	r := harvest.RecordIdentity(identity, "/app", "aws_cloudwatch_log_group", "aws")
	cat := catalogue.MustBuiltin("aws")
	importID := importIDFunc(cat)
	id, ok := importID(r)
	if !ok || id != "account_id=123456789012,name=/app,region=eu-west-2" {
		t.Fatalf("import ID %q, %v", id, ok)
	}
	blocks := importBlocks{provider: "aws", cat: cat, importID: importID, nameOf: rawName, fileOf: noFile}
	imp, ok := blocks.of(harvest.QueryService, r)
	if !ok || !reflect.DeepEqual(imp.Identity, identity) || imp.ID != id || imp.Fallback != "" {
		t.Errorf("import %+v, %v", imp, ok)
	}

	listed := listing{resources: map[string][]harvest.Resource{harvest.QueryService: {r}}}
	back := listingOf(listed.records(importID), []string{harvest.QueryService}).resources[harvest.QueryService]
	if len(back) != 1 || !reflect.DeepEqual(back[0].Observed.Identity, identity) || back[0].Observed.ID != id {
		t.Errorf("from the inventory: %+v", back)
	}
}

// What Terraform's list resources returned isn't asked for children: the
// provider finds them by an import ID it doesn't have.
func TestChildImportsSkipsIdentities(t *testing.T) {
	t.Parallel()
	r := harvest.RecordIdentity(map[string]string{"name": "lone"}, "lone", "fake_volume", "fake")
	got, _, failures := withChildImports(t.Context(), &childrenProvider{}, map[string][]harvest.Resource{harvest.QueryService: {r}}, 1, 0)
	if len(failures) > 0 || len(got[harvest.QueryService]) != 1 {
		t.Errorf("got %v, %v", got, failures)
	}
}

// What the query service listed of a type another service of the call
// listed too, under another name of the type as well, is left out; the
// rest is kept.
func TestLeaveOutQueryOverlap(t *testing.T) {
	t.Parallel()
	vm := harvest.RecordIdentity(map[string]string{"name": "vm"}, "vm", "azurerm_linux_virtual_machine", "azurerm")
	key := harvest.RecordIdentity(map[string]string{"name": "key"}, "key", "azurerm_storage_account_customer_managed_key", "azurerm")
	resources := map[string][]harvest.Resource{
		"resource_graph":     {harvest.RecordBare("/subscriptions/s/vm", "vm", "azurerm_virtual_machine", "azurerm")},
		harvest.QueryService: {vm, key},
	}
	leaveOutQueryOverlap("azurerm", resources)
	if got := resources[harvest.QueryService]; !reflect.DeepEqual(got, []harvest.Resource{key}) {
		t.Errorf("kept %+v", got)
	}
	if len(resources["resource_graph"]) != 1 {
		t.Error("the other service lost what it listed")
	}
}

// planFromCloud is a scope whose accounts only the cloud knows.
type planFromCloud struct{}

func (planFromCloud) ScopesFromCloud() string { return "--organization" }

// --check says how many list calls the query service makes: one for each
// type named and each call that lists the service, over every scope. Where
// only the cloud says which scopes there are, it asks nothing and says so.
func TestCheckPrintsTheQueryListCalls(t *testing.T) {
	t.Parallel()
	options := Options{
		Mode: ModeAll, Out: t.TempDir(), Format: FormatJSON,
		Services: []string{"vpc", harvest.QueryService}, QueryTypes: []string{"fake_volume", "fake_disk", "fake_volume"},
	}
	withQuery, without := options, options
	without.Services = []string{"vpc"}
	plan := Plan{Scopes: []string{"a", "b"}, Calls: func(string) []Call {
		return []Call{{Options: without}, {Options: withQuery}, {Options: withQuery}}
	}}
	check := func(options Options) string {
		var out strings.Builder
		options.Stdout = &out
		err := NewRun().Import(t.Context(), Command{Options: options, Provider: &queryProvider{}, CheckOnly: true,
			Plan: func(context.Context, Options) (Plan, error) {
				if options.ProviderScope != nil {
					t.Error("--check planned the scopes, which reads the cloud")
				}
				return plan, nil
			}})
		if err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for want, got := range map[string]string{
		`{"query":{"types":2,"scopes":4,"list_calls":8}}`:      check(options),
		`{"query":{"types":2,"scopes_from":"--organization"}}`: check(func() Options { o := options; o.ProviderScope = planFromCloud{}; return o }()),
	} {
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(got)); err != nil || compact.String() != want {
			t.Errorf("got %q (%v), want %s", got, err, want)
		}
	}
}

// discover's JSON summary says how many list calls the query service made.
func TestDiscoverSummaryHasTheQueryListCalls(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	options := Options{
		Mode: ModeDiscover, Out: t.TempDir(), Format: FormatJSON, Stdout: &out,
		Services: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"},
	}
	options.Selection = filepath.Join(options.Out, "selection.yaml")
	steps := newFakeSteps()
	cmd := Command{Options: options, Provider: &queryProvider{}, steps: steps.steps(),
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope(fakeCalls(options, "eu-west-1", "eu-west-2")), nil
		}}
	run := NewRun()
	t.Cleanup(run.unlockOut)
	if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
		t.Fatal(err)
	}
	var summary struct {
		Query *report.QueryCost `json:"query"`
	}
	if err := json.Unmarshal([]byte(out.String()), &summary); err != nil {
		t.Fatal(err)
	}
	if want := (report.QueryCost{Types: 1, Scopes: 2, ListCalls: 2}); summary.Query == nil || *summary.Query != want {
		t.Errorf("query in the summary: %+v, want %+v", summary.Query, want)
	}
}

// @catalogued names the types of the provider's preset that no service of
// it lists, beside those the run names; the preset's are optional.
func TestExpandCataloguedQueryTypes(t *testing.T) {
	t.Parallel()
	preset := catalogued["aws"].Types
	if len(preset) < 2 {
		t.Fatalf("the aws preset has %v", preset)
	}
	provider := &namedQueryProvider{name: "aws", listed: map[string]string{preset[0]: "vpc"}}
	options := Options{Services: []string{harvest.QueryService}, QueryTypes: []string{"aws_named", "@catalogued"}}
	if err := expandQueryTypes(provider, &options); err != nil {
		t.Fatal(err)
	}
	if want := append([]string{"aws_named"}, preset[1:]...); !slices.Equal(options.QueryTypes, want) {
		t.Errorf("types %v, want %v", options.QueryTypes, want)
	}
	for _, typ := range options.QueryTypes {
		if got, want := options.optionalQueryTypes[typ], typ != "aws_named"; got != want {
			t.Errorf("%s optional %v, want %v", typ, got, want)
		}
	}

	empty := Options{Services: []string{harvest.QueryService}, QueryTypes: []string{"@catalogued"}}
	if err := checkOnly(&queryProvider{}, Options{Mode: ModeAll, Services: empty.Services, QueryTypes: empty.QueryTypes}); err == nil ||
		!strings.Contains(err.Error(), "@catalogued has no types for fake") {
		t.Errorf("a provider with no preset: %v", err)
	}
	if err := checkOnly(&queryProvider{}, Options{Mode: ModeAll, Services: []string{"vpc"}, QueryTypes: empty.QueryTypes}); err == nil ||
		!strings.Contains(err.Error(), "add query to --services") {
		t.Errorf("without the query service: %v", err)
	}
}

// namedQueryProvider is a provider by another name, which lists listed.
type namedQueryProvider struct {
	queryProvider
	name   string
	listed map[string]string
}

func (p *namedQueryProvider) Name() string { return p.name }

func (p *namedQueryProvider) Profile() harvest.Profile {
	return harvest.Profile{ListedTypes: p.listed}
}

// queryTagsProvider reads the tags of the query results it has some for.
type queryTagsProvider struct {
	queryProvider
	tags map[string]map[string]string
}

func (p *queryTagsProvider) Tags(context.Context, []harvest.Resource) (map[string]map[string]string, error) {
	return p.tags, nil
}

// --tag applies to the query results whose tags the provider read, which
// list resources don't return; those whose tags weren't read are kept, as
// the filter can't tell.
func TestTagFilterOnQueryResults(t *testing.T) {
	t.Parallel()
	volume := func(id string) harvest.Resource {
		return harvest.RecordIdentity(map[string]string{"id": id}, id, "fake_volume", "fake")
	}
	prod, dev, unread := volume("prod"), volume("dev"), volume("unread")
	provider := &queryTagsProvider{tags: map[string]map[string]string{
		tagKey(prod): {"env": "prod"},
		tagKey(dev):  {"env": "dev"},
	}}
	options := Options{
		Out: t.TempDir(), Services: []string{harvest.QueryService}, QueryTypes: []string{"fake_volume"},
		TagFilters: []string{"env=prod"},
	}
	c := callOf(options, "")
	c.query = func(harvest.Provider, []harvest.Resource) harvest.Query {
		return func(context.Context) ([]harvest.Resource, error) { return []harvest.Resource{prod, dev, unread}, nil }
	}
	listed, failures, err := listResources(t.Context(), provider, c, testSettings{"eu-west-2"})
	if err != nil || len(failures) > 0 {
		t.Fatalf("%v, %v", err, failures)
	}
	if got, want := listed.resources[harvest.QueryService], []harvest.Resource{prod, unread}; !reflect.DeepEqual(got, want) {
		t.Errorf("kept %+v, want %+v", got, want)
	}
}
