// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// install.sh installs a release only
// after the checksum file's signature verifies (cosign) and the archive
// matches its checksum. The release is served from a local directory
// (ARKWARDEN_IMPORT_BASE_URL, which the script offers for testing), and
// cosign is a stand-in that says whether the signature verifies.
func TestInstallScriptVerifiesTheReleaseBeforeInstalling(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the script's archive names are checked for linux here")
	}
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skip("unsupported architecture")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}

	release := func(t *testing.T, tamper bool, drop bool) string {
		dir := t.TempDir()
		archive := "arkwarden-import_0.0.1_aws_linux_" + arch + ".tar.gz"
		f, err := os.Create(filepath.Join(dir, archive))
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		body := "#!/bin/sh\necho 'fake arkwarden-import 0.0.1'\n"
		if err := tw.WriteHeader(&tar.Header{Name: "arkwarden-import", Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		content, _ := os.ReadFile(filepath.Join(dir, archive))
		sum := sha256.Sum256(content)
		sums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), archive)
		if drop {
			sums = "0000  some-other-file.tar.gz\n"
		}
		_ = os.WriteFile(filepath.Join(dir, "arkwarden-import_0.0.1_SHA256SUMS"), []byte(sums), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "arkwarden-import_0.0.1_SHA256SUMS.sigstore.json"), []byte("{}"), 0o644)
		if tamper {
			// the archive changes after the (signed) checksum file was made
			_ = os.WriteFile(filepath.Join(dir, archive), append(content, 'x'), 0o644)
		}
		return dir
	}
	// tools is a PATH of the commands the script needs, plus a cosign that
	// exits with code (or none).
	tools := func(t *testing.T, cosign string) string {
		bin := t.TempDir()
		for _, c := range []string{"sh", "curl", "uname", "mktemp", "awk", "sed", "head", "sha256sum", "tar", "mkdir", "mv", "chmod", "rm", "grep", "cat", "dirname", "tr", "gzip"} {
			p, err := exec.LookPath(c)
			if err != nil {
				continue
			}
			_ = os.Symlink(p, filepath.Join(bin, c))
		}
		// The script asks the GitHub API for the commit of the tag; answer it
		// here, so that the test sends nothing to GitHub.
		realCurl, _ := exec.LookPath("curl")
		_ = os.Remove(filepath.Join(bin, "curl"))
		fake := "#!/bin/sh\nout=\"\"; url=\"\"\nwhile [ $# -gt 0 ]; do case \"$1\" in -o) out=$2; shift ;; http*|file*) url=$1 ;; esac; shift; done\n" +
			"case \"$url\" in https://api.github.com/*/commits/*) printf '{\\n  \"sha\": \"%s\",\\n}\\n' 0123456789abcdef0123456789abcdef01234567 > \"$out\"; exit 0 ;; esac\n" +
			"exec " + realCurl + " -fsSL -o \"$out\" \"$url\"\n"
		_ = os.WriteFile(filepath.Join(bin, "curl"), []byte(fake), 0o755)
		if cosign != "" {
			_ = os.WriteFile(filepath.Join(bin, "cosign"), []byte(cosign), 0o755)
		}
		return bin
	}
	run := func(t *testing.T, dir, bin string, env ...string) (string, int, string) {
		install := t.TempDir()
		cmd := exec.CommandContext(t.Context(), filepath.Join(bin, "sh"), script)
		cmd.Env = append([]string{"PATH=" + bin, "HOME=" + install, "ARKWARDEN_IMPORT_CLOUD=aws", "ARKWARDEN_IMPORT_VERSION=v0.0.1",
			"ARKWARDEN_IMPORT_INSTALL_DIR=" + install, "ARKWARDEN_IMPORT_BASE_URL=file://" + dir}, env...)
		out, err := cmd.CombinedOutput()
		code := 0
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return string(out), code, install
	}
	good := "#!/bin/sh\nexit 0\n"
	bad := "#!/bin/sh\necho 'Error: none of the expected identities matched' >&2\nexit 1\n"

	for _, tc := range []struct {
		name      string
		tamper    bool
		drop      bool
		cosign    string
		env       []string
		wantExit0 bool
		wantText  string
	}{
		{"good release, signature verifies", false, false, good, nil, true, "Installed"},
		{"signature does not verify", false, false, bad, nil, false, "signature doesn't verify"},
		{"archive tampered after signing", true, false, good, nil, false, "doesn't match its checksum"},
		{"archive missing from the checksum file", false, true, good, nil, false, "isn't in"},
		{"no cosign installed", false, false, "", nil, false, "cosign isn't installed"},
		{"no cosign but skipping the signature, checksum fine", false, false, "", []string{"ARKWARDEN_IMPORT_SKIP_SIGNATURE=1"}, true, "Installed"},
		{"skipping the signature does not skip the checksum", true, false, "", []string{"ARKWARDEN_IMPORT_SKIP_SIGNATURE=1"}, false, "doesn't match its checksum"},
		{"REQUIRE_SIGNATURE wins over SKIP_SIGNATURE", false, false, "", []string{"ARKWARDEN_IMPORT_SKIP_SIGNATURE=1", "ARKWARDEN_IMPORT_REQUIRE_SIGNATURE=1"}, false, "cosign isn't installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code, install := run(t, release(t, tc.tamper, tc.drop), tools(t, tc.cosign), tc.env...)
			if (code == 0) != tc.wantExit0 {
				t.Fatalf("exit %d, want success=%v:\n%s", code, tc.wantExit0, out)
			}
			if !strings.Contains(out, tc.wantText) {
				t.Errorf("output lacks %q:\n%s", tc.wantText, out)
			}
			_, statErr := os.Stat(filepath.Join(install, "arkwarden-import"))
			if tc.wantExit0 != (statErr == nil) {
				t.Errorf("binary installed: %v, want %v", statErr == nil, tc.wantExit0)
			}
		})
	}
}
