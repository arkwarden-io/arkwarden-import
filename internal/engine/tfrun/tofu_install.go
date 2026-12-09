// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/hashicorp/go-version"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// Where OpenTofu's releases are. They are variables for the tests.
var (
	// tofuAPIURL lists the releases, each with the names of its files.
	tofuAPIURL = "https://get.opentofu.org/tofu/api.json"
	// tofuDownloadURL holds a release's files, in a directory named v and
	// its version.
	tofuDownloadURL = "https://github.com/opentofu/opentofu/releases/download"
	// tofuKeyring holds the keys whose signature on a release's checksums
	// is trusted.
	tofuKeyring = readTofuKeyring
)

const (
	// maxTofuAPI, maxTofuChecksums and maxTofuArchive bound what a
	// download is read for, so that a server can't fill the disk or memory.
	maxTofuAPI       = 8 << 20
	maxTofuChecksums = 1 << 20
	maxTofuArchive   = 256 << 20
	maxTofuBinary    = 512 << 20
	// tofuRequestTimeout is how long one request may take, the archive's
	// included.
	tofuRequestTimeout = 5 * time.Minute
)

// readTofuKeyring reads OpenTofu's release signing key, and refuses it if
// it isn't the one tofuSigningKeyFingerprint names.
func readTofuKeyring() (openpgp.EntityList, error) {
	keys, err := openpgp.ReadArmoredKeyRing(strings.NewReader(tofuSigningKey))
	if err != nil {
		return nil, fmt.Errorf("read OpenTofu's signing key: %w", err)
	}
	for _, k := range keys {
		if strings.EqualFold(hex.EncodeToString(k.PrimaryKey.Fingerprint), tofuSigningKeyFingerprint) {
			return keys, nil
		}
	}
	return nil, fmt.Errorf("OpenTofu's signing key is not %s", tofuSigningKeyFingerprint)
}

// installLatestTofu downloads the newest OpenTofu release b allows into
// dir, and returns the binary's path. It trusts a release only if the
// OpenTofu project's key signed its checksums, and the archive matches
// them, as installLatestTerraform does for HashiCorp's.
func installLatestTofu(ctx context.Context, b Binary, dir string) (string, error) {
	keyring, err := tofuKeyring()
	if err != nil {
		return "", fmt.Errorf("install tofu: %w", err)
	}
	client := &http.Client{Timeout: tofuRequestTimeout}
	v, archive, err := latestTofu(ctx, client, b.downloadsUnder(holdlist.From(ctx)), runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", fmt.Errorf("install tofu: %w", err)
	}
	base := fmt.Sprintf("%s/v%s/", strings.TrimSuffix(tofuDownloadURL, "/"), v)
	sums, err := fetchTofu(ctx, client, base+fmt.Sprintf("tofu_%s_SHA256SUMS", v), maxTofuChecksums)
	if err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	sig, err := fetchTofu(ctx, client, base+fmt.Sprintf("tofu_%s_SHA256SUMS.gpgsig", v), maxTofuChecksums)
	if err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	if err := verifyTofuChecksums(keyring, sums, sig); err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	want, err := checksumOf(sums, archive)
	if err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	content, err := fetchTofu(ctx, client, base+archive, maxTofuArchive)
	if err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	if got := sha256.Sum256(content); hex.EncodeToString(got[:]) != want {
		return "", fmt.Errorf("install tofu %s: %s doesn't match its checksum in the signed list", v, archive)
	}
	target, err := writeTofu(content, b.fileName(), dir)
	if err != nil {
		return "", fmt.Errorf("install tofu %s: %w", v, err)
	}
	return target, nil
}

// latestTofu returns the newest release among the allowed ones that has
// an archive for the platform, and that archive's name. The releases are
// those of OpenTofu's API, which lists each with its files.
func latestTofu(ctx context.Context, client *http.Client, allowed version.Constraints, goos, goarch string) (*version.Version, string, error) {
	body, err := fetchTofu(ctx, client, tofuAPIURL, maxTofuAPI)
	if err != nil {
		return nil, "", err
	}
	var api struct {
		Versions []struct {
			ID    string   `json:"id"`
			Files []string `json:"files"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(body, &api); err != nil {
		return nil, "", fmt.Errorf("read the list of releases: %w", err)
	}
	var best *version.Version
	var archive string
	for _, r := range api.Versions {
		v, err := version.NewVersion(r.ID)
		// A release candidate isn't one arkwarden-import is tested with.
		if err != nil || v.Prerelease() != "" || !allowed.Check(v) || (best != nil && !v.GreaterThan(best)) {
			continue
		}
		name := fmt.Sprintf("tofu_%s_%s_%s.zip", v, goos, goarch)
		if slices.Contains(r.Files, name) {
			best, archive = v, name
		}
	}
	if best == nil {
		return nil, "", fmt.Errorf("no release of OpenTofu %s has an archive for %s/%s", allowed, goos, goarch)
	}
	return best, archive, nil
}

// fetchTofu returns what url holds, which may not be more than limit
// bytes.
func fetchTofu(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", url, err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("download %s: more than %d bytes", url, limit)
	}
	return body, nil
}

// verifyTofuChecksums checks that sig is a signature of sums by a key of
// keyring. The project publishes it as a binary OpenPGP signature; an
// armored one is read too.
func verifyTofuChecksums(keyring openpgp.EntityList, sums, sig []byte) error {
	var err error
	if bytes.HasPrefix(bytes.TrimSpace(sig), []byte("-----BEGIN PGP")) {
		_, err = openpgp.CheckArmoredDetachedSignature(keyring, bytes.NewReader(sums), bytes.NewReader(sig), nil)
	} else {
		_, err = openpgp.CheckDetachedSignature(keyring, bytes.NewReader(sums), bytes.NewReader(sig), nil)
	}
	if err != nil {
		return fmt.Errorf("the checksums aren't signed by OpenTofu's key: %w", err)
	}
	return nil
}

// checksumOf returns the SHA-256 of file in sums, a `sha256sum` listing.
func checksumOf(sums []byte, file string) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(sums))
	for scanner.Scan() {
		sum, name, ok := strings.Cut(strings.TrimSpace(scanner.Text()), " ")
		if ok && strings.TrimLeft(name, " *") == file && len(sum) == sha256.Size*2 {
			return strings.ToLower(sum), nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("the signed checksums don't list %s", file)
}

// writeTofu writes the executable called name that the zip archive holds
// into dir, atomically, so that another process never finds a
// half-written binary, and returns its path.
func writeTofu(archive []byte, name, dir string) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return "", fmt.Errorf("read the archive: %w", err)
	}
	for _, f := range zr.File {
		// The archive's other files are a licence and a changelog.
		if f.FileInfo().IsDir() || f.Name != name {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return "", err
		}
		// A bound on what the entry unpacks to, for a zip bomb.
		content, err := io.ReadAll(io.LimitReader(in, maxTofuBinary+1))
		in.Close()
		if err != nil {
			return "", err
		}
		if len(content) > maxTofuBinary {
			return "", fmt.Errorf("%s in the archive is more than %d bytes", name, maxTofuBinary)
		}
		target := filepath.Join(dir, name)
		if err := fsutil.WriteFile(target, content, 0o755); err != nil {
			return "", err
		}
		return target, nil
	}
	return "", fmt.Errorf("the archive has no %s", name)
}
