// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || aws)

package e2e

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	awssdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

var shellBlock = regexp.MustCompile("(?s)```sh\n(.*?)```")

// TestAWSEnvironmentsReadme follows the README of a root environments share as
// written, in a fresh checkout of what an import wrote: its commands, for each
// environment with its own credentials, then what it says to delete after the
// first apply, after which every environment plans no change.
func TestAWSEnvironmentsReadme(t *testing.T) {
	applied := setUpAWSEnvironments(t)
	for _, backend := range []bool{false, true} {
		name := "workspaces"
		if backend {
			name = "backend.hcl"
		}
		t.Run(name, func(t *testing.T) { followEnvironmentsReadme(t, *applied, backend) })
	}
}

func followEnvironmentsReadme(t *testing.T, e awsEnvironments, backend bool) {
	credentials := envCredentials(t)
	defer t.Setenv("AWS_ACCESS_KEY_ID", "test")
	if backend {
		const bucket = "arkwarden-import-e2e-readme-state"
		for _, env := range []string{"dev", "prod"} {
			credentials(env)
			// The emulator keeps a bucket per account.
			cfg, err := config.LoadDefaultConfig(t.Context(), config.WithRegion("us-east-1"))
			if err != nil {
				t.Fatal(err)
			}
			store := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
			if _, err := store.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: awssdk.String(bucket)}); err != nil {
				t.Logf("%s: create bucket: %v", env, err)
			}
		}
		t.Setenv("AWS_ACCESS_KEY_ID", "test")
		e.config = writeConfig(t, environmentsConfig+"backend:\n  s3:\n    bucket: "+bucket+"\n    region: us-east-1\n")
	}
	out := t.TempDir()
	e.importInto(t)(out)

	// The pull request holds what git takes: the output's .gitignore decides.
	checkout := filepath.Join(t.TempDir(), "checkout")
	for _, args := range [][]string{
		{"-C", out, "init", "-q"},
		{"-C", out, "add", "-A"},
		{"-C", out, "-c", "user.name=e2e", "-c", "user.email=e2e@example.invalid", "commit", "-qm", "import"},
		{"clone", "-q", out, checkout},
	} {
		if b, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, b)
		}
	}
	dir := filepath.Join(checkout, "aws", "us-east-1")
	readme := readFile(t, filepath.Join(dir, "README.md"))
	block := shellBlock.FindStringSubmatch(readme)
	if block == nil {
		t.Fatalf("the README has no commands:\n%s", readme)
	}
	commands := strings.Split(strings.TrimSpace(block[1]), "\n")
	t.Logf("README commands: %q", commands)
	if backend != strings.Contains(block[1], "-backend-config=vars/dev/backend.hcl") {
		t.Fatalf("backend %v, commands %q", backend, commands)
	}

	bin := t.TempDir()
	if err := os.Symlink(e.execPath, filepath.Join(bin, "terraform")); err != nil {
		t.Fatal(err)
	}
	run := func(command string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "sh", "-c", command)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "TF_PLUGIN_CACHE_DIR="+e.plugins)
		// What a person types at apply's question.
		cmd.Stdin = strings.NewReader("yes\n")
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("README command %q failed: %v\n%s", command, err, tail(string(b), 2000))
		}
		return string(b)
	}
	// "For dev, and likewise for the others".
	forEnv := func(command, env string) string { return strings.ReplaceAll(command, "dev", env) }
	for _, env := range []string{"dev", "prod"} {
		credentials(env)
		for _, command := range commands {
			got := run(forEnv(command, env))
			if strings.HasPrefix(command, "terraform plan") && !regexp.MustCompile(`Plan: [1-9]\d* to import, 0 to add, 0 to change, 0 to destroy`).MatchString(strings.ReplaceAll(stripANSI(got), "\r", "")) {
				t.Errorf("%s: the first plan isn't imports only:\n%s", env, tail(got, 2000))
			}
		}
	}

	// After the first apply, delete what the README says.
	if err := os.Remove(filepath.Join(dir, "imports.tf")); err != nil {
		t.Fatal(err)
	}
	err := filepath.WalkDir(filepath.Join(dir, "vars"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "imports.tfvars" {
			return os.Remove(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{"dev", "prod"} {
		credentials(env)
		for _, command := range commands {
			if strings.HasPrefix(command, "terraform apply") {
				continue
			}
			command = forEnv(command, env)
			command = strings.ReplaceAll(command, " -var-file=vars/"+env+"/imports.tfvars", "")
			if strings.HasPrefix(command, "terraform plan") {
				command += " -detailed-exitcode"
			}
			run(command)
		}
	}
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }
