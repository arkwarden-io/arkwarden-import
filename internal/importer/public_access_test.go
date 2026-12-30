// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/exposure"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// publicProvider is servicesProvider that can check public access: what
// its lister lists is open on SSH.
type publicProvider struct {
	servicesProvider
	checkedOn, asked, listed *int
}

func newPublicProvider() *publicProvider {
	return &publicProvider{checkedOn: new(int), asked: new(int), listed: new(int)}
}

func (p *publicProvider) Lister(name string) (harvest.Lister, error) {
	*p.listed++
	return p.servicesProvider.Lister(name)
}

func (p *publicProvider) CheckPublicAccess() { *p.checkedOn++ }

func (p *publicProvider) PublicAccess(_ context.Context, resources []harvest.Resource) []exposure.Finding {
	*p.asked++
	var findings []exposure.Finding
	for _, r := range resources {
		findings = append(findings, exposure.Finding{Type: r.Address.Type, ID: r.Observed.ID, Answer: exposure.Open(exposure.PortRange(exposure.TCP, 22, 22))})
	}
	return findings
}

// publicRun runs discover over one call of provider into out, and returns
// the log.
func publicRun(t *testing.T, provider harvest.Provider, out string, edit func(*Options)) string {
	t.Helper()
	logged := captureLog(t)
	options := Options{Out: out, Mode: ModeDiscover, Services: []string{"vpc"}, Selection: filepath.Join(out, "selection.yaml")}
	edit(&options)
	run := NewRun()
	t.Cleanup(run.unlockOut)
	err := run.Import(t.Context(), Command{
		Options:  options,
		Provider: provider,
		Plan: func(context.Context, Options) (Plan, error) {
			return oneScope([]Call{{Provider: provider, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	run.unlockOut()
	return logged.String()
}

func on(o *Options) { o.CheckPublicAccess = true }
func off(*Options)  {}

func TestPublicAccessSwitch(t *testing.T) {
	out := t.TempDir()
	path := exposurePath(out, inventoryPath(out, "fake", testSettings{"eu-west-2"}))
	p := newPublicProvider()

	logged := publicRun(t, p, out, on)
	if *p.checkedOn != 1 || *p.asked != 1 {
		t.Errorf("on: switched on %d times, asked %d times", *p.checkedOn, *p.asked)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 { // Windows has no such modes
		t.Errorf("mode %v", info.Mode())
	}
	f, err := exposure.ReadFile(path)
	if err != nil || len(f.Records) != 1 || f.Records[0].Public != "yes" || !slices.Equal(f.Records[0].Ports, []string{"tcp/22"}) {
		t.Errorf("file %+v, %v", f, err)
	}
	if want := "Public access: 1 public, 0 not public, 0 unknown (details: .arkwarden-import/exposure/)."; !strings.Contains(logged, want) {
		t.Errorf("log lacks %q:\n%s", want, logged)
	}
	if strings.Contains(logged, "tcp/22") {
		t.Errorf("the log says more than counts:\n%s", logged)
	}

	// import --reuse-inventory takes discover's answers.
	reused := callOf(Options{ReuseInventory: true, CheckPublicAccess: true, Out: out, Services: []string{"vpc"}}, f.Scope)
	listed := *p.listed
	if _, _, err := listResources(t.Context(), p, reused, testSettings{"eu-west-2"}); err != nil {
		t.Fatal(err)
	}
	if *p.listed != listed || *p.asked != 1 {
		t.Errorf("reuse listed again: %d listers, asked %d times", *p.listed-listed, *p.asked)
	}
	// Without them it lists again.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listResources(t.Context(), p, reused, testSettings{"eu-west-2"}); err != nil {
		t.Fatal(err)
	}
	if *p.listed == listed || *p.asked != 2 {
		t.Errorf("reuse without answers: asked %d times", *p.asked)
	}

	// Switched off, the earlier answers go, and nothing is asked.
	logged = publicRun(t, p, out, off)
	if *p.checkedOn != 1 || *p.asked != 2 {
		t.Errorf("off: switched on %d times, asked %d times", *p.checkedOn, *p.asked)
	}
	if _, err := os.Stat(filepath.Join(out, exposure.Dir)); !os.IsNotExist(err) {
		t.Errorf("answers kept: %v", err)
	}
	if !strings.Contains(logged, "Public access: not checked (--check-public-access).") {
		t.Errorf("log:\n%s", logged)
	}
	err = filepath.WalkDir(out, func(path string, _ fs.DirEntry, err error) error {
		if strings.Contains(path, "exposure") {
			t.Errorf("off left %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPublicAccessNotAvailable(t *testing.T) {
	out := t.TempDir()
	logged := publicRun(t, &servicesProvider{}, out, on)
	if !strings.Contains(logged, "Public access: the check is not available for fake yet.") {
		t.Errorf("log:\n%s", logged)
	}
	if _, err := os.Stat(filepath.Join(out, exposure.Dir)); !os.IsNotExist(err) {
		t.Errorf("answers written: %v", err)
	}
}
