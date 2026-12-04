// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ProtonMail/go-crypto/openpgp"
)

// tofuRelease is what a test server publishes of one OpenTofu release.
type tofuRelease struct {
	version string
	// binary is what the archive's executable holds; nothing leaves the
	// release without an archive for this platform.
	binary   string
	noArch   bool
	sumsOf   string // the checksums' file, if not the real ones
	signedBy *openpgp.Entity
}

// tofuServer serves OpenTofu's release API and the files of releases, the
// checksums signed by key, and points the installer at it. It returns the
// server's key, which the installer trusts.
func tofuServer(t *testing.T, key *openpgp.Entity, releases ...tofuRelease) {
	t.Helper()
	platform := runtime.GOOS + "_" + runtime.GOARCH
	files := map[string][]byte{}
	var api struct {
		Versions []map[string]any `json:"versions"`
	}
	name := "tofu"
	if runtime.GOOS == "windows" {
		name = "tofu.exe"
	}
	for _, r := range releases {
		archiveName := fmt.Sprintf("tofu_%s_%s.zip", r.version, platform)
		var zipped bytes.Buffer
		zw := zip.NewWriter(&zipped)
		for file, content := range map[string]string{"LICENSE": "MPL", name: r.binary} {
			w, err := zw.Create(file)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte(content))
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(zipped.Bytes())
		sums := fmt.Sprintf("%s  %s\n%s  tofu_%s_other.zip\n", hex.EncodeToString(sum[:]), archiveName, strings.Repeat("0", 64), r.version)
		if r.sumsOf != "" {
			sums = r.sumsOf
		}
		signer := key
		if r.signedBy != nil {
			signer = r.signedBy
		}
		var sig bytes.Buffer
		if err := openpgp.DetachSign(&sig, signer, strings.NewReader(fmt.Sprintf("%s  %s\n%s  tofu_%s_other.zip\n", hex.EncodeToString(sum[:]), archiveName, strings.Repeat("0", 64), r.version)), nil); err != nil {
			t.Fatal(err)
		}
		dir := "/v" + r.version + "/"
		files[dir+archiveName] = zipped.Bytes()
		files[dir+fmt.Sprintf("tofu_%s_SHA256SUMS", r.version)] = []byte(sums)
		files[dir+fmt.Sprintf("tofu_%s_SHA256SUMS.gpgsig", r.version)] = sig.Bytes()
		listed := []string{archiveName, "tofu_" + r.version + "_other.zip"}
		if r.noArch {
			listed = listed[1:]
		}
		api.Versions = append(api.Versions, map[string]any{"id": r.version, "files": listed})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api.json", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(api) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		content, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(content)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	oldAPI, oldDownload, oldKeyring := tofuAPIURL, tofuDownloadURL, tofuKeyring
	tofuAPIURL, tofuDownloadURL = server.URL+"/api.json", server.URL
	tofuKeyring = func() (openpgp.EntityList, error) { return openpgp.EntityList{key}, nil }
	t.Cleanup(func() { tofuAPIURL, tofuDownloadURL, tofuKeyring = oldAPI, oldDownload, oldKeyring })
}

func newKey(t *testing.T) *openpgp.Entity {
	t.Helper()
	key, err := openpgp.NewEntity("OpenTofu test", "", "test@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// The OpenTofu arkwarden-import downloads is the newest release it is tested
// with, from an archive whose checksums the project's key signed.
func TestInstallLatestTofu(t *testing.T) {
	key := newKey(t)
	tofuServer(t, key,
		tofuRelease{version: "1.13.2", binary: "old"},
		tofuRelease{version: "1.13.11", binary: "newest tested"},
		// Newer than the minor release arkwarden-import is tested with.
		tofuRelease{version: "1.14.1", binary: "too new"},
		// Not a release, and one without an archive for this platform.
		tofuRelease{version: "1.13.12-rc1", binary: "candidate"},
		tofuRelease{version: "1.13.13", binary: "no archive", noArch: true},
	)
	dir := t.TempDir()

	path, err := installLatestTofu(context.Background(), TofuBinary, dir)

	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, TofuBinary.fileName()); path != want {
		t.Errorf("path %q, want %q", path, want)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "newest tested" {
		t.Errorf("the binary holds %q (%v), want the newest release arkwarden-import is tested with", got, err)
	}
	if info, err := os.Stat(path); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0) {
		t.Errorf("the binary isn't executable: %v, %v", info, err)
	}
}

// A release whose checksums another key signed, or whose archive isn't
// the one they list, installs nothing.
func TestInstallLatestTofuRefusesWhatIsNotSigned(t *testing.T) {
	key := newKey(t)
	for name, tc := range map[string]struct {
		release tofuRelease
		want    string
	}{
		"another key signed it": {tofuRelease{version: "1.13.5", binary: "x", signedBy: newKey(t)}, "aren't signed by OpenTofu's key"},
		"the checksums changed": {tofuRelease{version: "1.13.5", binary: "x", sumsOf: strings.Repeat("a", 64) + "  tofu_1.13.5_" + runtime.GOOS + "_" + runtime.GOARCH + ".zip\n"}, "aren't signed by OpenTofu's key"},
	} {
		t.Run(name, func(t *testing.T) {
			tofuServer(t, key, tc.release)
			dir := t.TempDir()

			_, err := installLatestTofu(context.Background(), TofuBinary, dir)

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want an error with %q", err, tc.want)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("left %v behind", entries)
			}
		})
	}
}

// An archive that doesn't match the checksum a signed list gives for it is
// refused.
func TestInstallLatestTofuRefusesAWrongArchive(t *testing.T) {
	key := newKey(t)
	tofuServer(t, key, tofuRelease{version: "1.13.5", binary: "x"})
	// The server's archive is replaced by another after the list was
	// signed.
	good := tofuDownloadURL
	swap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".zip") {
			_, _ = w.Write([]byte("not the archive"))
			return
		}
		http.Redirect(w, r, good+r.URL.Path, http.StatusFound)
	}))
	defer swap.Close()
	tofuDownloadURL = swap.URL

	_, err := installLatestTofu(context.Background(), TofuBinary, t.TempDir())

	if err == nil || !strings.Contains(err.Error(), "doesn't match its checksum") {
		t.Errorf("got %v, want a checksum mismatch", err)
	}
}

func TestInstallLatestTofuWithoutAnAllowedRelease(t *testing.T) {
	tofuServer(t, newKey(t), tofuRelease{version: "1.14.0", binary: "x"})

	_, err := installLatestTofu(context.Background(), TofuBinary, t.TempDir())

	if err == nil || !strings.Contains(err.Error(), "no release of OpenTofu") {
		t.Errorf("got %v, want no release", err)
	}
}

func TestChecksumOf(t *testing.T) {
	sums := []byte(strings.Repeat("a", 64) + "  tofu_1_linux_amd64.zip\n" + strings.Repeat("B", 64) + " *tofu_1_darwin_arm64.zip\nshort  tofu_1_x.zip\n")
	for file, want := range map[string]string{"tofu_1_linux_amd64.zip": strings.Repeat("a", 64), "tofu_1_darwin_arm64.zip": strings.Repeat("b", 64)} {
		if got, err := checksumOf(sums, file); err != nil || got != want {
			t.Errorf("%s: got %q, %v, want %q", file, got, err, want)
		}
	}
	for _, file := range []string{"tofu_1_x.zip", "absent.zip"} {
		if _, err := checksumOf(sums, file); err == nil {
			t.Errorf("%s: want an error", file)
		}
	}
}

// The key arkwarden-import trusts is the one the OpenTofu project publishes,
// and verifies its releases' checksums.
func TestTofuSigningKey(t *testing.T) {
	keys, err := readTofuKeyring()
	if err != nil || len(keys) == 0 {
		t.Fatalf("the embedded key: %v, %v", keys, err)
	}
	if got := strings.ToUpper(hex.EncodeToString(keys[0].PrimaryKey.Fingerprint)); got != tofuSigningKeyFingerprint {
		t.Errorf("fingerprint %s, want %s", got, tofuSigningKeyFingerprint)
	}
}

// OpenTofu's own signature on a real release's checksums verifies against
// the embedded key, and a changed list doesn't: testdata holds the
// checksums and signature of 1.13.11 as the project published them.
func TestTofuSigningKeyVerifiesARealRelease(t *testing.T) {
	keys, err := readTofuKeyring()
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile(filepath.Join("testdata", "tofu_1.13.11_SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(filepath.Join("testdata", "tofu_1.13.11_SHA256SUMS.gpgsig"))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyTofuChecksums(keys, sums, sig); err != nil {
		t.Fatal(err)
	}
	if _, err := checksumOf(sums, "tofu_1.13.11_linux_amd64.zip"); err != nil {
		t.Error(err)
	}
	if err := verifyTofuChecksums(keys, append([]byte("0"), sums...), sig); err == nil {
		t.Error("a changed list verified")
	}
}
