// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secretdetect

import (
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect/parity"
)

func TestKeyWords(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{
		"DB_PASSWORD":   "DB PASSWORD",
		"dbPassword":    "DB PASSWORD",
		"APIKey":        "API KEY",
		"client-secret": "CLIENT SECRET",
		"Oauth2Token":   "OAUTH2 TOKEN",
	} {
		if got := strings.Join(keyWords(key), " "); got != want {
			t.Errorf("keyWords(%q): got %q, want %q", key, got, want)
		}
	}
}

// The detectors give what they gave before they moved here, from
// internal/engine/secret, byte for byte.
func TestParity(t *testing.T) {
	t.Parallel()
	parity.Check(t, parity.Detectors{IsName: IsName, CredentialFormat: CredentialFormat, Reason: Reason})
}

// FileCredentials names the formats a file holds, in the order of the
// formats, and none for a file that holds none.
func TestFileCredentials(t *testing.T) {
	t.Parallel()
	if got := FileCredentials("nothing to see here\n"); len(got) != 0 {
		t.Errorf("a clean file: %v", got)
	}
	content := "-----BEGIN " + "PRIVATE KEY-----\ngl" + "pat-" + strings.Repeat("a", 20) + "\n"
	if got := strings.Join(FileCredentials(content), ","); got != "GitLab token,private key" {
		t.Errorf("got %q", got)
	}
}

// credentialShapeCases are values and what CredentialFormat and Reason say
// of them. The secrets are made of pieces so that no file holds one whole.
var credentialShapeCases = []struct {
	name, value, want string
}{
	{"redis URL with an empty user", "redis://:" + "Xk9mPq2Lz" + "R8vNw4@cache.example.com:6379", "password in a URL"},
	{"rediss URL with an empty user", "rediss://:" + "Xk9mPq2Lz" + "R8vNw4@cache.example.com:6380/0", "password in a URL"},
	{"URL with a user and a password", "postgres://app:" + "Xk9mPq2Lz" + "@db.example.com/app", "password in a URL"},
	{"URL with an at sign in the user", "postgresql://admin@myserver:" + "Dummy-Pa55word" + "-000@myserver.postgres.example/db", "password in a URL"},
	{"URL with an e-mail address as the user and a password", "smtp://mailer@example.com:" + "Dummy-Pa55word" + "-000@smtp.example.com", "password in a URL"},
	{"URL with a port and an at sign in the path", "https://host.example:8443/a@b", ""},
	{"URL with a user, a port and an at sign in the path", "https://user@host.example:8443/a@b", ""},
	{"git URL with a port and a version", "ssh://git@host.example:22/repo@v1", ""},
	{"URL with an empty user and no password", "redis://:@cache.example.com:6379", ""},
	{"URL with a port and no user", "https://cache.example.com:6379/path@x", ""},
	{"IPv6 URL", "http://[::1]:8080/health", ""},
	{"StackExchange.Redis string", "x.redis.cache.windows.net:6380,password=" + "Xk9mPq2Lz" + "R8vNw4,ssl=True", "password in a connection string"},
	{"libpq string", "host=h port=5432 dbname=d user=u password=" + "Xk9mPq2Lz" + "R8vNw4 sslmode=require", "password in a connection string"},
	{"libpq string with pass", "host=h user=u pass=" + "Xk9mPq2Lz" + " sslmode=require", "password in a connection string"},
	{"libpq string with pwd", "host=h user=u pwd=" + "Xk9mPq2Lz" + " sslmode=require", "password in a connection string"},
	{"libpq string, password last", "host=h user=u password=" + "Xk9mPq2Lz", "password in a connection string"},
	{"semicolon string", "Server=h;Database=d;Password=" + "Xk9mPq2Lz" + ";", "password in a connection string"},
	{"string starting with the password", "Password=" + "Xk9mPq2Lz" + ";Server=h", "password in a connection string"},
	{"libpq string without a password", "host=h port=5432 dbname=d user=u sslmode=require", ""},
	{"bypass is not pass", "bypass=" + "Xk9mPq2Lz" + " mode=fast", ""},
	{"shell variable set from a command", "pass=$(cat /run/secrets/db)", ""},
	{"password set from a variable", "host=h user=u password=${var.db_password}", ""},
	{"a word before the equals", "the password is set in the console", ""},
	{"Azure AD client secret", "ab" + "c8Q~" + "Xy0Z1.aBcDeFgHiJkLmNoPqRsTuVwXyZ", "Azure AD client secret"},
	{"Azure AD client secret with dashes", "a-." + "8Q~" + "Xy0Z1-aBcDeFgHiJkLmNoPqRsTuVwXy~Z0", "Azure AD client secret"},
	{"short text with the marker", "ab" + "c8Q~" + "short", ""},
	{"token as the user of an Azure DevOps URL", "https://" + "a7k2m5q9x3c8v1b6n4z0p2l7w5e3r1t8y6u4i2o0s9d7f5g3h1j" + "@dev.azure.com/org/proj/_git/repo", "token in a URL"},
	{"token as the user of a GitLab URL", "https://" + "x4Zq9KpL2mNv8RtY6uIo3AsDf5GhJ1wE" + "@gitlab.com/group/project.git", "token in a URL"},
	{"git user", "ssh://git@github.com/org/repo.git", ""},
	{"git user over https", "https://git@github.com/org/repo.git", ""},
	{"oauth2 user", "https://oauth2@gitlab.com/group/project.git", ""},
	{"e-mail address as the user", "https://jane.doe%40example.com@example.com/repo", ""},
	{"short user name", "https://deploy-bot@example.com/repo.git", ""},
	{"long hyphenated user name", "https://svc-account-prod-2024-ci@example.com/repo.git", ""},
	{"long user name of words", "https://administrator@example.com/repo.git", ""},
	{"no user", "https://dev.azure.com/org/proj/_git/repo", ""},
	{"AWS access key with its secret", "AKIA" + "ABCDEFGHIJKLMNOP" + " wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "AWS access key pair"},
	{"AWS temporary key with its secret", "ASIA" + "ABCDEFGHIJKLMNOP" + ":wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "AWS access key pair"},
	{"AWS access key ID on its own", "AKIA" + "ABCDEFGHIJKLMNOP", ""},
	{"AWS access key ID with a commit SHA", "AKIA" + "ABCDEFGHIJKLMNOP" + " 0123456789abcdef0123456789abcdef01234567", ""},
}

func TestCredentialFormatShapes(t *testing.T) {
	t.Parallel()
	for _, c := range credentialShapeCases {
		if got := CredentialFormat(c.value); got != c.want {
			t.Errorf("%s: CredentialFormat: got %q, want %q", c.name, got, c.want)
		}
		wantReason := ""
		if c.want != "" {
			wantReason = "looks like a " + c.want
		}
		if got := Reason("setting", c.value, true); got != wantReason {
			t.Errorf("%s: Reason: got %q, want %q", c.name, got, wantReason)
		}
	}
}

// A URL whose user name is a token is not plain, so a key that names a
// secret counts it too; an ordinary user name is.
func TestTokenUserinfoIsNotPlain(t *testing.T) {
	t.Parallel()
	token := "https://" + "x4Zq9KpL2mNv8RtY6uIo3AsDf5GhJ1wE" + "@gitlab.com/group/project.git"
	if PlainValue(token) || noSecret(token) {
		t.Error("a URL with a token as its user is plain")
	}
	if got := Reason("REPO_TOKEN", token, true); got == "" {
		t.Error("a token URL under a name that says secret is not found")
	}
	for _, v := range []string{"https://git@github.com/org/repo.git", "https://oauth2@gitlab.com/g/p.git"} {
		if !PlainValue(v) {
			t.Errorf("%s is not plain", v)
		}
	}
}

// The file scan finds an empty-user password URL and an Azure AD client
// secret, and not a connection string, which only a value tells.
func TestFileCredentialsShapes(t *testing.T) {
	t.Parallel()
	got := strings.Join(FileCredentials("cache = \"redis://:"+"Xk9mPq2Lz"+"R8vNw4@h:6379\"\nsecret = \"ab"+"c8Q~"+"Xy0Z1.aBcDeFgHiJkLmNoPqRsTuVwXyZ\"\nx = \"a,password="+"Xk9m"+"\"\n"), ",")
	if got != "Azure AD client secret,password in a URL" {
		t.Errorf("got %q", got)
	}
}
