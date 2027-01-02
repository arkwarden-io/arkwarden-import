// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/hashicorp/terraform-exec/tfexec"

	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const (
	readOnlyAccount = "585858585858"
	readOnlyProfile = "arkwarden-import-e2e-readonly"
)

// readAction is an API action that changes nothing.
var readAction = regexp.MustCompile(`^(Describe|Get|List|Head|BatchGet|Lookup|Search|Query|Scan|AssumeRole)`)

// recorder stands between the program, Terraform and the emulator, and keeps
// every request, and those among them that would write.
type recorder struct {
	*httptest.Server
	mu            sync.Mutex
	calls, writes []string
}

func newRecorder(t *testing.T, endpoint string) *recorder {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	proxy := &httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
	}}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := r.Header.Get("X-Amz-Target")
		action = action[strings.LastIndex(action, ".")+1:]
		if action == "" && strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			form, _ := url.ParseQuery(string(body))
			action = form.Get("Action")
		}
		call := r.Method + " " + r.URL.RequestURI()
		read := r.Method == http.MethodGet || r.Method == http.MethodHead
		if action != "" {
			call, read = action, readAction.MatchString(action)
		}
		rec.mu.Lock()
		rec.calls = append(rec.calls, call)
		if !read {
			rec.writes = append(rec.writes, call)
		}
		rec.mu.Unlock()
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(rec.Close)
	return rec
}

// TestAWSNeverWrites checks that import, verify, drift without --accept and an
// import with --managed-state=backend change neither the cloud nor the state:
// every request they and Terraform make is a read, the state objects keep their
// versions and ETags, the lock table keeps its items, the roots' files stay as
// they were and no state is written into them. The .terraform directory drift's
// init of the root leaves is Terraform's backend settings, not a state.
func TestAWSNeverWrites(t *testing.T) {
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	if endpoint == "" {
		skipUnconfigured(t, "AWS_ENDPOINT_URL is not set; start the emulator in e2e/compose.yaml")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("AWS_ENDPOINT_URL=%s: the test creates resources, so it only runs against a local emulator", endpoint)
	}
	isolateAWSConfig(t)
	ctx := t.Context()
	cache := t.TempDir()
	engineName, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugins := pluginCacheDir(cache)
	fixture := seedApplied(ctx, t, "aws-readonly", execPath, plugins)
	bucket := stateValue(t, fixture.resources(ctx, t), "aws_s3_bucket", "state", "bucket")
	const table = "arkwarden-import-e2e-readonly-locks"
	useAWSAccount(t, readOnlyAccount, readOnlyProfile)
	configFile := filepath.Join(t.TempDir(), "arkwarden-import.yaml")
	if err := os.WriteFile(configFile, []byte("version: 1\nbackend:\n  s3:\n    bucket: "+bucket+"\n    region: us-east-1\n    key_prefix: e2e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	importArgs := func(out string, more ...string) []string {
		return append([]string{
			"import", "aws", "--engine=" + engineName, "--terraform-path=" + execPath,
			"--profile=" + readOnlyProfile, "--regions=us-east-1", "--services=sqs",
			"--config=" + configFile, "--out=" + out, "--all",
		}, more...)
	}
	out := t.TempDir()
	runMovesImport(ctx, t, importArgs(out)...)
	dirs := applyGenerated(ctx, t, out, execPath, plugins)
	// A person's backend with a DynamoDB lock table as well.
	for _, dir := range dirs {
		path := filepath.Join(dir, importer.BackendFileName)
		backend := readFile(t, path)
		locked := strings.Replace(backend, `backend "s3" {`, "backend \"s3\" {\n    dynamodb_table = \""+table+"\"", 1)
		if locked == backend {
			t.Fatalf("%s has no s3 backend block:\n%s", path, backend)
		}
		if err := os.WriteFile(path, []byte(locked), 0o644); err != nil {
			t.Fatal(err)
		}
		// What the apply left in the root; nothing must put it back.
		if err := os.RemoveAll(filepath.Join(dir, ".terraform")); err != nil {
			t.Fatal(err)
		}
	}
	// A change in the cloud, for drift to find.
	fixture.apply(ctx, t, tfexec.Var("team=ops"))

	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(readOnlyAccount, "test", "")))
	if err != nil {
		t.Fatal(err)
	}
	store := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	locks := dynamodb.NewFromConfig(cfg)
	versions := func(ctx context.Context) []string {
		t.Helper()
		listed, err := store.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: awssdk.String(bucket)})
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, v := range listed.Versions {
			found = append(found, fmt.Sprintf("%s %s %s latest=%v", awssdk.ToString(v.Key), awssdk.ToString(v.VersionId), awssdk.ToString(v.ETag), awssdk.ToBool(v.IsLatest)))
		}
		for _, m := range listed.DeleteMarkers {
			found = append(found, "deleted "+awssdk.ToString(m.Key)+" "+awssdk.ToString(m.VersionId))
		}
		sort.Strings(found)
		return found
	}
	items := func(ctx context.Context) []string {
		t.Helper()
		scanned, err := locks.Scan(ctx, &dynamodb.ScanInput{TableName: awssdk.String(table)})
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		for _, item := range scanned.Items {
			keys := make([]string, 0, len(item))
			for k, v := range item {
				keys = append(keys, fmt.Sprintf("%s=%+v", k, v))
			}
			sort.Strings(keys)
			found = append(found, strings.Join(keys, " "))
		}
		sort.Strings(found)
		return found
	}
	before, lockedBefore := versions(ctx), items(ctx)
	if len(before) == 0 || !strings.Contains(before[0], "terraform.tfstate") || strings.Contains(before[0], " null ") {
		t.Fatalf("the state bucket holds no versioned state: %q", before)
	}

	rec := newRecorder(t, endpoint)
	t.Setenv("AWS_ENDPOINT_URL", rec.URL)
	// The state files in the roots, but for .terraform/terraform.tfstate,
	// which holds the backend's settings.
	stateFiles := func() []string {
		t.Helper()
		var found []string
		for _, dir := range dirs {
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				switch {
				case err != nil:
					return err
				case d.Name() == ".terraform":
					return filepath.SkipDir
				case strings.Contains(d.Name(), ".tfstate"):
					found = append(found, path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		return found
	}
	code := codeFiles(t, out)
	step := func(name string, want int, args ...string) {
		t.Helper()
		seen := len(rec.calls)
		res := runImporter(t, nil, args...)
		if res.exit != want {
			t.Errorf("%s: exit %d, want %d\n%s", name, res.exit, want, tail(res.combined(), 2000))
		}
		rec.mu.Lock()
		defer rec.mu.Unlock()
		if len(rec.calls) == seen {
			t.Errorf("%s: no request went through the recorder, so it proves nothing", name)
		}
		t.Logf("%s: %d requests", name, len(rec.calls)-seen)
		if len(rec.writes) > 0 {
			t.Errorf("%s: wrote to the cloud: %q", name, slices.Compact(rec.writes))
			rec.writes = nil
		}
	}
	again := t.TempDir()
	step("import", report.ExitOK, importArgs(again)...)
	step("verify", report.ExitOK, "verify", again, "--engine="+engineName, "--terraform-path="+execPath)
	step("drift", report.ExitDrift, "drift", out, "--engine="+engineName, "--terraform-path="+execPath, "--detailed-exitcode")
	checkCodeUnchanged(t, "drift", code, out)
	if left := stateFiles(); len(left) > 0 {
		t.Errorf("drift wrote a state into the roots: %v", left)
	}
	for _, dir := range dirs {
		if content, err := os.ReadFile(filepath.Join(dir, ".terraform", "terraform.tfstate")); err == nil && strings.Contains(string(content), `"resources"`) {
			t.Errorf("%s/.terraform holds a state", dir)
		}
	}
	step("import --managed-state=backend", report.ExitOK, importArgs(t.TempDir(), "--managed-state=backend")...)
	if !slices.ContainsFunc(rec.calls, func(c string) bool { return strings.HasPrefix(c, "GET /"+bucket+"/e2e/") }) {
		t.Errorf("nothing read the state through the recorder:\n%s", strings.Join(rec.calls, "\n"))
	}
	if after := versions(context.Background()); !slices.Equal(before, after) {
		t.Errorf("the state bucket changed:\nbefore %q\nafter  %q", before, after)
	}
	if after := items(context.Background()); !slices.Equal(lockedBefore, after) {
		t.Errorf("the lock table changed:\nbefore %q\nafter  %q", lockedBefore, after)
	}
}
