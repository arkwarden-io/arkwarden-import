// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && scale && (!minimal || aws)

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// The scale harness times arkwarden-import on an estate of ARKWARDEN_IMPORT_SCALE_SIZE
// resources in the AWS emulator, for docs/performance.md. It is behind the
// scale tag and never runs in CI; scripts/scale-aws.sh runs it (see
// docs/performance.md):
//
//	scripts/scale-aws.sh 1000 2500 5000
//
// The test seeds the estate into an empty emulator, runs the binary
// ARKWARDEN_IMPORT_SCALE_BIN (built with the aws tag) through a counting proxy,
// and appends one JSON line a run to ARKWARDEN_IMPORT_SCALE_RESULTS. Restart the
// emulator between sizes: it can't hold two estates and keeps everything in
// memory.

// scaleServices are the services the estate covers.
const scaleServices = "vpc,subnet,sg,s3,iam,sqs,sns"

// scaleMix is how many of each object the estate of a size has. The share
// is of the resources arkwarden-import discovers: a security group has an egress
// rule, and a bucket has an ownership controls, a public access block and an
// encryption configuration, so they count twice and four times.
type scaleMix struct {
	VPCs, Subnets, Groups, Buckets, Roles, Queues, Topics int
}

func newScaleMix(size int) scaleMix {
	return scaleMix{
		VPCs:    max(1, size*2/100),
		Subnets: size * 20 / 100,
		Groups:  size * 5 / 100,
		Buckets: size * 5 / 100,
		Roles:   size * 18 / 100,
		Queues:  size * 15 / 100,
		Topics:  size * 15 / 100,
	}
}

// objects is the number of objects the estate holds.
func (m scaleMix) objects() int {
	return m.VPCs + m.Subnets + m.Groups + m.Buckets + m.Roles + m.Queues + m.Topics
}

// scaleRun is one timed run of the binary, one line of the results file.
type scaleRun struct {
	Label       string           `json:"label"`
	Run         string           `json:"run"`
	Size        int              `json:"size"`
	Objects     int              `json:"objects"`
	Args        string           `json:"args"`
	ExitCode    int              `json:"exit_code"`
	Discovered  int              `json:"discovered"`
	Imported    int              `json:"imported"`
	Wall        float64          `json:"wall_s"`
	Listing     float64          `json:"listing_s"`
	Generate    float64          `json:"generate_config_s"`
	CleanUp     float64          `json:"clean_up_s"`
	Verify      float64          `json:"verify_s"`
	Roots       int              `json:"roots"`
	Plans       map[string]int   `json:"terraform_plans_by_step,omitempty"`
	PeakTreeMiB int              `json:"peak_tree_rss_mib"`
	PeakSelfMiB int              `json:"peak_arkwarden_import_rss_mib"`
	PeakProcMiB int              `json:"largest_process_rss_mib"`
	APICalls    int64            `json:"api_calls"`
	APIByHost   map[string]int64 `json:"api_calls_by_service"`
	CPUUser     float64          `json:"cpu_user_s"`
	CPUSys      float64          `json:"cpu_sys_s"`
	Terraform   *scaleTerraform  `json:"plain_terraform,omitempty"`
	Machine     string           `json:"machine"`
}

// scaleTerraform is Terraform's own plan -generate-config-out on the
// largest generated root's import blocks, without arkwarden-import.
type scaleTerraform struct {
	Resources int     `json:"resources"`
	Wall      float64 `json:"wall_s"`
	PeakMiB   int     `json:"peak_tree_rss_mib"`
	ExitCode  int     `json:"exit_code"`
}

func TestAWSScale(t *testing.T) {
	sizeEnv := os.Getenv("ARKWARDEN_IMPORT_SCALE_SIZE")
	endpoint := os.Getenv("AWS_ENDPOINT_URL")
	bin := os.Getenv("ARKWARDEN_IMPORT_SCALE_BIN")
	if sizeEnv == "" || endpoint == "" || bin == "" {
		skipUnconfigured(t, "set ARKWARDEN_IMPORT_SCALE_SIZE, ARKWARDEN_IMPORT_SCALE_BIN and AWS_ENDPOINT_URL (scripts/scale-aws.sh does)")
	}
	if !isLoopback(endpoint) {
		t.Fatalf("AWS_ENDPOINT_URL=%s: the test creates resources, so it only runs against a local emulator", endpoint)
	}
	size, err := strconv.Atoi(sizeEnv)
	if err != nil || size < 10 {
		t.Fatalf("ARKWARDEN_IMPORT_SCALE_SIZE=%s: use a number of resources, 10 or more", sizeEnv)
	}
	isolateAWSConfig(t)
	label := os.Getenv("ARKWARDEN_IMPORT_SCALE_LABEL")
	results := os.Getenv("ARKWARDEN_IMPORT_SCALE_RESULTS")
	runs := strings.Split(scaleEnvOr("ARKWARDEN_IMPORT_SCALE_RUNS", "discover,import"), ",")
	extra := strings.Fields(os.Getenv("ARKWARDEN_IMPORT_SCALE_ARGS"))

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	t.Cleanup(cancel)

	mix := newScaleMix(size)
	started := time.Now()
	seedScale(ctx, t, endpoint, mix)
	t.Logf("seeded %d objects in %s", mix.objects(), time.Since(started).Round(time.Millisecond))

	proxy := newScaleProxy(t, endpoint)
	t.Setenv("AWS_ENDPOINT_URL", scaleChildEndpoint(t, proxy.URL()))
	execPath, err := exec.LookPath(scaleEnvOr("ARKWARDEN_IMPORT_SCALE_TERRAFORM", "terraform"))
	if err != nil {
		t.Fatal(err)
	}

	work := t.TempDir()
	selection := filepath.Join(work, "selection.yaml")
	imported := ""
	for _, name := range runs {
		out := filepath.Join(work, "out-"+name)
		var args []string
		switch name {
		case "discover":
			args = []string{"discover", "aws", "--regions=us-east-1", "--services=" + scaleServices, "--selection=" + selection, "--out=" + out}
		case "discover-rate":
			// The same listing with the request limit raised from its default of 20 a second.
			args = []string{"discover", "aws", "--regions=us-east-1", "--services=" + scaleServices, "--selection=" + selection, "--out=" + out, "--rate-limit=200"}
		case "import":
			args = []string{"import", "aws", "--all", "--allow-partial", "--regions=us-east-1", "--services=" + scaleServices, "--out=" + out, "--terraform-path=" + execPath}
			imported = out
		case "scoped":
			// Two cheap services of seven: what --services buys.
			args = []string{"import", "aws", "--all", "--allow-partial", "--regions=us-east-1", "--services=sqs,sns", "--out=" + out, "--terraform-path=" + execPath}
		case "resume":
			// The same import again, into the output of "import", where
			// nothing changed.
			args = []string{"import", "aws", "--all", "--allow-partial", "--resume", "--regions=us-east-1", "--services=" + scaleServices, "--out=" + imported, "--terraform-path=" + execPath}
		default:
			t.Fatalf("ARKWARDEN_IMPORT_SCALE_RUNS: unknown run %q (discover, discover-rate, import, scoped, resume)", name)
		}
		if !strings.HasPrefix(name, "discover") {
			args = append(args, extra...)
		}
		proxy.reset()
		r, lines := runScale(ctx, t, bin, args)
		r.Label, r.Run, r.Size, r.Objects = label, name, size, mix.objects()
		r.Args = strings.Join(args[2:], " ")
		r.APICalls, r.APIByHost = proxy.counts()
		if !strings.HasPrefix(name, "discover") {
			r.Plans = scalePlans(t, out)
		}
		saveScaleLog(t, results, size, name, lines)
		if name == "import" {
			r.Terraform = scalePlainTerraform(ctx, t, execPath, out)
		}
		t.Logf("%s: %+v", name, r)
		appendScaleResult(t, results, r)
		if r.ExitCode != 0 && r.ExitCode != 3 {
			t.Errorf("%s exited with %d", name, r.ExitCode)
		}
	}
}

func scaleEnvOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func appendScaleResult(t *testing.T, path string, r scaleRun) {
	t.Helper()
	line, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
}

// seedScale creates the estate in the emulator, 16 calls at a time.
func seedScale(ctx context.Context, t *testing.T, endpoint string, mix scaleMix) {
	t.Helper()
	cfg := aws.Config{
		Region:       "us-east-1",
		Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
		BaseEndpoint: aws.String(endpoint),
	}
	e, i, q, n := ec2.NewFromConfig(cfg), iam.NewFromConfig(cfg), sqs.NewFromConfig(cfg), sns.NewFromConfig(cfg)
	b := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })

	var (
		vpcIDs = make([]string, mix.VPCs)
		tagKey = aws.String("Project")
		tagVal = aws.String("scale")
		trust  = aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`)
	)
	// The VPCs first: the subnets and groups need their IDs.
	var vpcJobs []func() error
	for k := range mix.VPCs {
		vpcJobs = append(vpcJobs, func() error {
			out, err := e.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String(fmt.Sprintf("10.%d.0.0/16", k%250+1))})
			if err != nil {
				return err
			}
			vpcIDs[k] = aws.ToString(out.Vpc.VpcId)
			return nil
		})
	}
	if err := scaleParallel(vpcJobs); err != nil {
		t.Fatalf("seed VPCs: %v", err)
	}

	var rest []func() error
	for k := range mix.Subnets {
		rest = append(rest, func() error {
			v := k % mix.VPCs
			// 256 subnets of a /24 to a /16; more VPCs hold the rest.
			_, err := e.CreateSubnet(ctx, &ec2.CreateSubnetInput{
				VpcId:     aws.String(vpcIDs[v]),
				CidrBlock: aws.String(fmt.Sprintf("10.%d.%d.0/24", v%250+1, k/mix.VPCs%256)),
				TagSpecifications: []ec2types.TagSpecification{{ResourceType: ec2types.ResourceTypeSubnet,
					Tags: []ec2types.Tag{{Key: tagKey, Value: tagVal}, {Key: aws.String("Name"), Value: aws.String(fmt.Sprintf("scale-subnet-%d", k))}}}},
			})
			return err
		})
	}
	for k := range mix.Groups {
		rest = append(rest, func() error {
			_, err := e.CreateSecurityGroup(ctx, &ec2.CreateSecurityGroupInput{
				GroupName: aws.String(fmt.Sprintf("scale-sg-%d", k)), Description: aws.String("scale"),
				VpcId: aws.String(vpcIDs[k%mix.VPCs]),
				TagSpecifications: []ec2types.TagSpecification{{ResourceType: ec2types.ResourceTypeSecurityGroup,
					Tags: []ec2types.Tag{{Key: tagKey, Value: tagVal}}}},
			})
			return err
		})
	}
	for k := range mix.Buckets {
		rest = append(rest, func() error {
			_, err := b.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(fmt.Sprintf("scale-bucket-%d", k))})
			return err
		})
	}
	for k := range mix.Roles {
		rest = append(rest, func() error {
			_, err := i.CreateRole(ctx, &iam.CreateRoleInput{RoleName: aws.String(fmt.Sprintf("scale-role-%d", k)), AssumeRolePolicyDocument: trust})
			return err
		})
	}
	for k := range mix.Queues {
		rest = append(rest, func() error {
			_, err := q.CreateQueue(ctx, &sqs.CreateQueueInput{QueueName: aws.String(fmt.Sprintf("scale-queue-%d", k))})
			return err
		})
	}
	for k := range mix.Topics {
		rest = append(rest, func() error {
			_, err := n.CreateTopic(ctx, &sns.CreateTopicInput{Name: aws.String(fmt.Sprintf("scale-topic-%d", k))})
			return err
		})
	}
	if err := scaleParallel(rest); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// scaleParallel runs the jobs 16 at a time and returns the first error.
func scaleParallel(jobs []func() error) error {
	var (
		mu    sync.Mutex
		first error
		wg    sync.WaitGroup
		queue = make(chan func() error)
	)
	for range 16 {
		wg.Go(func() {
			for job := range queue {
				if err := job(); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		})
	}
	for _, job := range jobs {
		queue <- job
	}
	close(queue)
	wg.Wait()
	return first
}

// scaleProxy forwards the requests to the emulator and counts them by the
// AWS service their signature names, as the lister's and Terraform's calls
// both go through it.
type scaleProxy struct {
	server *httptest.Server
	total  atomic.Int64
	mu     sync.Mutex
	byName map[string]int64
}

var scaleSignedService = regexp.MustCompile(`Credential=[^/]+/[^/]+/[^/]+/([^/]+)/aws4_request`)

func newScaleProxy(t *testing.T, endpoint string) *scaleProxy {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	p := &scaleProxy{byName: map[string]int64{}}
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.Transport = &http.Transport{MaxIdleConnsPerHost: 64}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "unsigned"
		if m := scaleSignedService.FindStringSubmatch(r.Header.Get("Authorization")); m != nil {
			name = m[1]
		}
		p.total.Add(1)
		p.mu.Lock()
		p.byName[name]++
		p.mu.Unlock()
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *scaleProxy) URL() string { return p.server.URL }

// scaleChildEndpoint is the proxy's URL as arkwarden-import and Terraform should
// reach it. The AWS provider reads a bucket's tags from S3 Control, at
// <account ID>.<endpoint host>, which an IP address makes unresolvable: the
// provider's read of every bucket fails, Terraform generates nothing for it
// and the buckets are left out. nip.io resolves every subdomain of
// 127-0-0-1.nip.io to 127.0.0.1, so the traffic stays on this machine; not
// localhost, whose subdomains only some resolvers resolve. Without DNS for
// it the IP address stays, and the buckets are left out.
func scaleChildEndpoint(t *testing.T, proxyURL string) string {
	t.Helper()
	u, err := url.Parse(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"127-0-0-1.nip.io"} {
		addrs, err := net.LookupHost("000000000000." + host)
		if err != nil || len(addrs) == 0 {
			continue
		}
		loopback := true
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip == nil || !ip.IsLoopback() {
				loopback = false
			}
		}
		if loopback {
			u.Host = host + ":" + u.Port()
			return u.String()
		}
	}
	t.Logf("no host name resolves its subdomains to this machine: the AWS provider can't read the S3 buckets, so they are left out (see docs/performance.md)")
	return proxyURL
}

func (p *scaleProxy) reset() {
	p.total.Store(0)
	p.mu.Lock()
	p.byName = map[string]int64{}
	p.mu.Unlock()
}

func (p *scaleProxy) counts() (int64, map[string]int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	by := map[string]int64{}
	for k, v := range p.byName {
		by[k] = v
	}
	return p.total.Load(), by
}

var (
	scaleGeneratingLine = regexp.MustCompile(`generating configuration for (\d+) resources in (\S+)`)
	scaleImportedLine   = regexp.MustCompile(`imported (\d+) of (\d+) resources`)
	scaleListedLine     = regexp.MustCompile(`listed (\d+) resources into`)
	scaleCallStartLine  = regexp.MustCompile(`: generating the roots in (.+)$`)
	scaleCallEndLine    = regexp.MustCompile(`: generated the roots in (.+)$`)
)

// runScale runs the binary with args, stamping each line it logs, and
// samples the memory of its process tree while it runs.
func runScale(ctx context.Context, t *testing.T, bin string, args []string) (scaleRun, []scaleLine) {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = io.Discard
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	peaks := make(chan scaleMemory, 1)
	stop := make(chan struct{})
	go func() { peaks <- scaleSamplePeaks(cmd.Process.Pid, stop) }()

	var lines []scaleLine
	sc := bufio.NewScanner(stderr)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		lines = append(lines, scaleLine{time.Since(start), sc.Text()})
	}
	waitErr := cmd.Wait()
	wall := time.Since(start)
	close(stop)
	peak := <-peaks

	r := scaleRun{Wall: wall.Seconds(), Machine: scaleMachine(), PeakTreeMiB: peak.tree, PeakSelfMiB: peak.self}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		r.ExitCode = exitErr.ExitCode()
	} else if waitErr != nil {
		t.Fatal(waitErr)
	}
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		r.PeakProcMiB = int(ru.Maxrss / 1024) // kilobytes on Linux
	}
	r.CPUUser, r.CPUSys = cmd.ProcessState.UserTime().Seconds(), cmd.ProcessState.SystemTime().Seconds()

	// Phases, from the log. They depend on the wording of these lines
	// (internal/importer/import_engine.go, internal/engine/snapshot.go,
	// internal/engine/...); a missing line leaves its phase at zero.
	var listStart, listEnd time.Duration
	roots := map[string]*scaleRootTimes{}
	// A call (a region) generates its roots one after another, so a root
	// ends where the next root of its call starts, or the call ends. The
	// calls that log their steps are open between their two lines; one
	// call alone logs none, and its roots end with the import.
	open := map[string]*scaleCall{}
	var alone scaleCall
	var importedAt time.Duration
	for _, l := range lines {
		switch {
		case strings.Contains(l.text, ": listing ") && listStart == 0:
			listStart = l.at
		case strings.Contains(l.text, ": listed resources in"):
			listEnd = l.at
		case scaleCallStartLine.MatchString(l.text):
			open[scaleCallStartLine.FindStringSubmatch(l.text)[1]] = &scaleCall{}
		case scaleCallEndLine.MatchString(l.text):
			where := scaleCallEndLine.FindStringSubmatch(l.text)[1]
			if c := open[where]; c != nil {
				c.end(l.at)
			}
			delete(open, where)
		case scaleGeneratingLine.MatchString(l.text):
			m := scaleGeneratingLine.FindStringSubmatch(l.text)
			rt := &scaleRootTimes{generating: l.at}
			roots[m[2]] = rt
			c := scaleCallOf(open, m[2])
			if c == nil {
				c = &alone
			}
			c.end(l.at)
			c.last = rt
		case strings.Contains(l.text, "planning generated.tf again"):
			if rt := scaleRootOf(roots, l.text); rt != nil && rt.planning == 0 {
				rt.planning = l.at
			}
		case strings.Contains(l.text, "import-once: imported") && strings.Contains(l.text, "private snapshot"):
			if rt := scaleRootOf(roots, l.text); rt != nil && rt.snapshot == 0 {
				rt.snapshot = l.at
			}
		}
		if m := scaleImportedLine.FindStringSubmatch(l.text); m != nil {
			importedAt = l.at
			r.Imported, _ = strconv.Atoi(m[1])
			r.Discovered, _ = strconv.Atoi(m[2])
		}
		if m := scaleListedLine.FindStringSubmatch(l.text); m != nil {
			r.Discovered, _ = strconv.Atoi(m[1])
		}
	}
	alone.end(importedAt)
	if listEnd > listStart {
		r.Listing = (listEnd - listStart).Seconds()
	}
	for _, rt := range roots {
		r.Roots++
		if rt.planning > rt.generating {
			r.Generate += (rt.planning - rt.generating).Seconds()
		}
		if rt.snapshot > rt.planning && rt.planning > 0 {
			r.CleanUp += (rt.snapshot - rt.planning).Seconds()
		}
		if rt.done > rt.snapshot && rt.snapshot > 0 {
			r.Verify += (rt.done - rt.snapshot).Seconds()
		}
	}
	return r, lines
}

// scaleLine is a line the binary logged, and when, from its start.
type scaleLine struct {
	at   time.Duration
	text string
}

// saveScaleLog writes the binary's log, with the time of each line, next to
// the results file.
func saveScaleLog(t *testing.T, results string, size int, run string, lines []scaleLine) {
	t.Helper()
	if results == "" || results == os.DevNull {
		return
	}
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "%8.1fs  %s\n", l.at.Seconds(), l.text)
	}
	name := filepath.Join(filepath.Dir(results), fmt.Sprintf("log-%d-%s.txt", size, run))
	if err := os.WriteFile(name, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scalePlans sums the Terraform plans each step of the import ran, over the
// roots of the report in out.
func scalePlans(t *testing.T, out string) map[string]int {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(out, report.Dir, "report.json"))
	if err != nil {
		return nil
	}
	var rep report.Report
	if err := json.Unmarshal(content, &rep); err != nil {
		t.Fatal(err)
	}
	plans := map[string]int{}
	for _, d := range rep.Directories {
		for _, p := range d.Plans {
			plans[p.Step] += p.Plans
		}
	}
	return plans
}

// scaleRootOf returns the root a log line about a directory names.
func scaleRootOf(roots map[string]*scaleRootTimes, text string) *scaleRootTimes {
	for dir, rt := range roots {
		if strings.Contains(text, dir) {
			return rt
		}
	}
	return nil
}

// scaleRootTimes are when a root's generation reached each step, from the
// start; done is when the root's tidy-up and verification gate ended.
type scaleRootTimes struct{ generating, planning, snapshot, done time.Duration }

// scaleCall is a call of the import, which generates its roots in order.
type scaleCall struct{ last *scaleRootTimes }

// end ends the call's root in progress at at.
func (c *scaleCall) end(at time.Duration) {
	if c.last != nil && c.last.done == 0 && at > c.last.generating {
		c.last.done = at
	}
	c.last = nil
}

// scaleCallOf returns the open call a root in dir belongs to. When several
// calls are open at once, it is the region whose name is a segment of dir,
// or else the one call that isn't a region (the default region's global
// root).
func scaleCallOf(open map[string]*scaleCall, dir string) *scaleCall {
	if len(open) == 1 {
		for _, c := range open {
			return c
		}
	}
	segments := strings.Split(filepath.ToSlash(dir), "/")
	var other *scaleCall
	for where, c := range open {
		region, isRegion := strings.CutPrefix(where, "region ")
		switch {
		case !isRegion && other == nil:
			other = c
		case isRegion && slices.Contains(segments, region):
			return c
		}
	}
	return other
}

// scaleMemory are the highest resident set sizes seen, in MiB.
type scaleMemory struct {
	tree int // the process and its descendants together
	self int // the process alone
}

// scaleSamplePeaks polls /proc every 250 ms until stop closes.
func scaleSamplePeaks(pid int, stop <-chan struct{}) scaleMemory {
	var peak scaleMemory
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		tree, self := scaleTreeRSS(pid)
		peak.tree, peak.self = max(peak.tree, tree), max(peak.self, self)
		select {
		case <-stop:
			return peak
		case <-tick.C:
		}
	}
}

// scaleTreeRSS returns the resident memory of pid and its descendants, and of
// pid alone, in MiB.
func scaleTreeRSS(pid int) (tree, self int) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, 0
	}
	parent := map[int]int{}
	rss := map[int]int{}
	pageKiB := os.Getpagesize() / 1024
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// The command name is in parentheses and may hold spaces.
		s := string(stat)
		rest := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(rest) < 22 {
			continue
		}
		pp, _ := strconv.Atoi(rest[1])
		pages, _ := strconv.Atoi(rest[21])
		parent[p], rss[p] = pp, pages*pageKiB
	}
	inTree := map[int]bool{pid: true}
	for changed := true; changed; {
		changed = false
		for p, pp := range parent {
			if !inTree[p] && inTree[pp] {
				inTree[p], changed = true, true
			}
		}
	}
	total := 0
	for p := range inTree {
		total += rss[p]
	}
	return total / 1024, rss[pid] / 1024
}

func scaleMachine() string {
	cpus := runtime.NumCPU()
	mem := ""
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if rest, ok := strings.CutPrefix(l, "MemTotal:"); ok {
				kib, _ := strconv.Atoi(strings.Fields(rest)[0])
				mem = fmt.Sprintf(", %.0f GiB RAM", float64(kib)/1024/1024)
			}
		}
	}
	return fmt.Sprintf("%s/%s, %d CPUs%s", runtime.GOOS, runtime.GOARCH, cpus, mem)
}

// scalePlainTerraform runs Terraform's own plan -generate-config-out on the
// import blocks of the largest root arkwarden-import generated in out, without
// arkwarden-import, so that the table can say how much of an import is
// Terraform's and how much arkwarden-import's. Only the blocks that import into
// the root itself count: those into a module's resources can't be
// generated, and arkwarden-import moves them in afterwards.
func scalePlainTerraform(ctx context.Context, t *testing.T, execPath, out string) *scaleTerraform {
	t.Helper()
	var best string
	var bestBlocks []string
	for _, dir := range generatedDirs(t, out) {
		if blocks := rootImportBlocks(t, filepath.Join(dir, "imports.tf")); len(blocks) > len(bestBlocks) {
			best, bestBlocks = dir, blocks
		}
	}
	if best == "" {
		return nil
	}
	bestCount := len(bestBlocks)
	dir := t.TempDir()
	files := map[string]string{
		"imports.tf":   strings.Join(bestBlocks, "\n\n") + "\n",
		"providers.tf": "provider \"aws\" {\n  region = \"us-east-1\"\n}\n",
		"versions.tf":  readFile(t, filepath.Join(best, "versions.tf")),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if lock, err := os.ReadFile(filepath.Join(best, ".terraform.lock.hcl")); err == nil {
		if err := os.WriteFile(filepath.Join(dir, ".terraform.lock.hcl"), lock, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "TF_PLUGIN_CACHE_DIR="+filepath.Join(cache, "arkwarden-import", "plugins"), "TF_IN_AUTOMATION=1")
	initCmd := exec.CommandContext(ctx, execPath, "init", "-input=false", "-no-color")
	initCmd.Dir, initCmd.Env = dir, env
	if output, err := initCmd.CombinedOutput(); err != nil {
		t.Logf("plain terraform init: %v\n%s", err, scaleTail(output))
		return nil
	}
	plan := exec.CommandContext(ctx, execPath, "plan", "-input=false", "-no-color", "-generate-config-out=generated.tf")
	plan.Dir, plan.Env = dir, env
	var planOutput bytes.Buffer
	plan.Stdout, plan.Stderr = &planOutput, &planOutput
	start := time.Now()
	if err := plan.Start(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	peaks := make(chan scaleMemory, 1)
	go func() { peaks <- scaleSamplePeaks(plan.Process.Pid, stop) }()
	err = plan.Wait()
	wall := time.Since(start)
	close(stop)
	res := &scaleTerraform{Resources: bestCount, Wall: wall.Seconds(), PeakMiB: (<-peaks).tree}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		t.Logf("plain terraform plan exited with %d:\n%s", res.ExitCode, scaleTail(planOutput.Bytes()))
	}
	return res
}

func scaleTail(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.Join(lines[max(0, len(lines)-10):], "\n")
}

// rootImportBlocks returns the import blocks of the file at path whose
// target is a resource of the root, not of a module.
func rootImportBlocks(t *testing.T, path string) []string {
	t.Helper()
	src := []byte(readFile(t, path))
	file, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags)
	}
	var blocks []string
	for _, b := range file.Body.(*hclsyntax.Body).Blocks {
		to, ok := b.Body.Attributes["to"]
		if b.Type != "import" || !ok || strings.HasPrefix(string(to.Expr.Range().SliceBytes(src)), "module.") {
			continue
		}
		blocks = append(blocks, string(b.Range().SliceBytes(src)))
	}
	return blocks
}
