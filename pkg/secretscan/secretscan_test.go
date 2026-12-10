// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretscan_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect/parity"
	"github.com/arkwarden-io/arkwarden-import/pkg/secretscan"
)

// tagger is a TagFilter and the hash of its key, as the parity corpus
// takes a tag filter.
type tagger struct {
	*secretscan.TagFilter
	key []byte
}

func (t tagger) Dropped() []string    { return t.DroppedKeys() }
func (t tagger) Hash(s string) string { return secretscan.Hash(t.key, s) }

// The public detectors, the tag filter and the hash give what the
// internal ones of arkwarden-import export and arkwarden-import's secrets check
// gave before they were shared, byte for byte (see parity).
func TestParityWithTheInternalDetectors(t *testing.T) {
	t.Parallel()
	parity.Check(t, parity.Detectors{
		CredentialFormat: secretscan.CredentialFormat,
		LooksSecret:      secretscan.LooksSecret,
		NewTagger: func(drop []string, all bool, key []byte) parity.Tagger {
			return tagger{secretscan.NewTagFilter(drop, all, key), key}
		},
	})
}

// --hash-ids hashes with HMAC-SHA256 of the key, in hexadecimal, as
// arkwarden-import export always did.
func TestHashIsHMACSHA256(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef-key")
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("vpc-0abc1234"))
	if got, want := secretscan.Hash(key, "vpc-0abc1234"), hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := secretscan.Hash(nil, "vpc-0abc1234"); got != "vpc-0abc1234" {
		t.Errorf("without a key the value stays: %s", got)
	}
	if got := secretscan.Hash(key, ""); got != "" {
		t.Errorf("an empty value stays empty: %s", got)
	}
}

func TestReadKey(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	fromEnv := func(k string) string {
		if k == secretscan.KeyEnv {
			return " an-environment-key-0123\n"
		}
		return ""
	}
	if _, err := secretscan.ReadKey("", none); err == nil || !strings.Contains(err.Error(), secretscan.KeyEnv) {
		t.Errorf("without a key: %v", err)
	}
	if key, err := secretscan.ReadKey("", fromEnv); err != nil || string(key) != "an-environment-key-0123" {
		t.Errorf("from the environment: %q, %v", key, err)
	}
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte("a-key-with-enough-bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := secretscan.ReadKey(file, fromEnv); err != nil || string(key) != "a-key-with-enough-bytes" {
		t.Errorf("the file wins over the environment: %q, %v", key, err)
	}
	if _, err := secretscan.ReadKey(filepath.Join(t.TempDir(), "missing"), none); err == nil {
		t.Error("want an error for a missing file")
	}
	if _, err := secretscan.ReadKey("", func(string) string { return "short" }); err == nil || !strings.Contains(err.Error(), "at least 16 bytes") {
		t.Errorf("a short key: %v", err)
	}
}

func TestDetectors(t *testing.T) {
	t.Parallel()
	if got := secretscan.CredentialFormat("-----BEGIN " + "PRIVATE KEY-----"); got != "private key" {
		t.Errorf("CredentialFormat: %q", got)
	}
	if secretscan.LooksSecret("Environment", "prod") || !secretscan.LooksSecret("db_password", "hunter2x") {
		t.Error("LooksSecret does not tell a setting from a password")
	}
}

// An Azure ID is hashed lower-cased, so the same resource hashes the same
// whichever way a source spells it; other IDs keep their case.
func TestHashIDFoldsAzureIDs(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef-key")
	const id = "/subscriptions/0000/resourceGroups/RG/providers/Microsoft.Network/virtualNetworks/VNet"
	for _, s := range []string{id, strings.ToLower(id), strings.ToUpper(id)} {
		if got, want := secretscan.HashID(key, s), secretscan.Hash(key, strings.ToLower(id)); got != want {
			t.Errorf("HashID(%q) = %s, want the hash of the lower-cased ID %s", s, got, want)
		}
	}
	for _, s := range []string{"arn:aws:iam::000000000000:role/Admin", "projects/p/global/networks/Net", "/tenants/T", "/Providers/X/Y"} {
		lower := strings.ToLower(s)
		folds := secretscan.IsAzureID(s)
		if same := secretscan.HashID(key, s) == secretscan.HashID(key, lower); same != folds {
			t.Errorf("HashID(%q) and HashID(%q) equal: %v, want %v", s, lower, same, folds)
		}
	}
	if got := secretscan.HashID(nil, id); got != id {
		t.Errorf("without a key the ID keeps its case: %s", got)
	}
}

// With a hash key, a tag that holds the resource's ID in another case is
// hashed, as the ID would be, and not left in the clear.
func TestTagHoldingTheIDInAnotherCaseIsHashed(t *testing.T) {
	t.Parallel()
	key := []byte("0123456789abcdef-key")
	const id = "/subscriptions/0000/resourceGroups/RG/providers/Microsoft.Network/virtualNetworks/VNet"
	f := secretscan.NewTagFilter(nil, false, key)
	tags := f.Tags(map[string]string{
		"source": strings.ToLower(id),
		"parent": "see " + strings.ToUpper(id),
		"team":   "platform",
	}, id, "VNet")
	if got, want := tags["source"], secretscan.HashID(key, id); got != want {
		t.Errorf("source = %q, want the ID's hash %s", got, want)
	}
	for k, v := range tags {
		if strings.Contains(strings.ToLower(v), "/subscriptions/") {
			t.Errorf("tag %s keeps the ID in the clear: %s", k, v)
		}
	}
	if tags["team"] != "platform" {
		t.Errorf("an unrelated tag changed: %v", tags)
	}
}

// A key shorter than MinKeyLength would let whoever holds the export try
// every key, so it is an error where a function can return one, and a panic
// where it can't, never a weak hash.
func TestShortKeys(t *testing.T) {
	t.Parallel()
	if secretscan.MinKeyLength != 16 {
		t.Errorf("MinKeyLength = %d, want the documented 16", secretscan.MinKeyLength)
	}
	for name, key := range map[string][]byte{"empty": {}, "short": []byte("0123456789abcde"), "one byte": []byte("k")} {
		if err := secretscan.CheckKey(key); err == nil || !strings.Contains(err.Error(), "at least 16 bytes") {
			t.Errorf("CheckKey(%s): %v", name, err)
		}
		for what, call := range map[string]func(){
			"Hash":         func() { secretscan.Hash(key, "vpc-0abc1234") },
			"HashID":       func() { secretscan.HashID(key, "vpc-0abc1234") },
			"NewTagFilter": func() { secretscan.NewTagFilter(nil, false, key) },
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("%s with a %s key didn't panic", what, name)
					}
				}()
				call()
			}()
		}
	}
	ok := []byte("0123456789abcdef")
	if err := secretscan.CheckKey(ok); err != nil {
		t.Errorf("CheckKey(16 bytes): %v", err)
	}
	if err := secretscan.CheckKey(nil); err != nil {
		t.Errorf("CheckKey(nil), which hashes nothing: %v", err)
	}
}

// The shapes of credentials that a URL, a connection string or an Azure AD
// client secret holds are found by the public detector as by the internal
// one, and an ordinary URL or string is not.
func TestCredentialFormatShapes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ value, want string }{
		"redis, empty user":  {"redis://:" + "Xk9mPq2Lz" + "R8vNw4@cache.example.com:6379", "password in a URL"},
		"rediss, empty user": {"rediss://:" + "Xk9mPq2Lz" + "R8vNw4@cache.example.com:6380/0", "password in a URL"},
		"comma password":     {"x.redis.cache.windows.net:6380,password=" + "Xk9mPq2Lz" + "R8vNw4,ssl=True", "password in a connection string"},
		"libpq password":     {"host=h port=5432 user=u password=" + "Xk9mPq2Lz" + " sslmode=require", "password in a connection string"},
		"libpq pwd":          {"host=h user=u pwd=" + "Xk9mPq2Lz", "password in a connection string"},
		"libpq pass":         {"host=h user=u pass=" + "Xk9mPq2Lz" + " sslmode=require", "password in a connection string"},
		"Azure AD secret":    {"ab" + "c8Q~" + "Xy0Z1.aBcDeFgHiJkLmNoPqRsTuVwXyZ", "Azure AD client secret"},
		"token as the user":  {"https://" + "a7k2m5q9x3c8v1b6n4z0p2l7w5e3r1t8y6u4i2o0s9d7f5g3h1j" + "@dev.azure.com/org/proj/_git/repo", "token in a URL"},
		"git user":           {"ssh://git@github.com/org/repo.git", ""},
		"oauth2 user":        {"https://oauth2@gitlab.com/group/project.git", ""},
		"e-mail user":        {"https://jane.doe%40example.com@example.com/repo", ""},
		"no password":        {"host=h port=5432 dbname=d user=u sslmode=require", ""},
		"empty password":     {"redis://:@cache.example.com:6379", ""},
	} {
		if got := secretscan.CredentialFormat(c.value); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
		if got := secretscan.LooksSecret("setting", c.value); got != (c.want != "") {
			t.Errorf("%s: LooksSecret: %v", name, got)
		}
	}
}
