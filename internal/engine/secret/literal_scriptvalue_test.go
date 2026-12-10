// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import "testing"

// Only a value that has the shape of a reference is one: a leading @, %, <
// or $ that begins a password is a value.
func TestScriptValueReferenceShapes(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]bool{
		// A value of its own.
		"Xk9mPq2LzR8vNw4Tgh":   true,
		"'Xk9mPq2LzR8vNw4Tgh'": true,
		`"Xk9mPq2LzR8vNw4Tgh"`: true,
		"@Xk9mPq2LzR8vNw4Tgh":  true,
		"'@Xk9mPq2LzR8vNw4Tg'": true,
		"%Xk9mPq2LzR8vNw4Tgh":  true,
		"%(Xk9mPq2LzR8vNw4":    true,
		"<Xk9mPq2LzR8vNw4Tgh":  true,
		"$%Xk9mPq2LzR8vNw4Tg":  true,
		"$-Xk9mPq2LzR8vNw4Tg":  true,
		"'$Xk9mPq2LzR8vNw4Tg'": true,
		"'${Xk9mPq2LzR8vNw4}'": true,
		"'$(Xk9mPq2LzR8vNw4)'": true,
		"Xk9m$-Pq2LzR8vNw4Tgh": true,
		"$":                    true,
		// A reference to a variable, a command, a file or a secret store.
		"":                                   false,
		"''":                                 false,
		"$DB_PASSWORD":                       false,
		"$_password":                         false,
		"$1":                                 false,
		`"$DB_PASSWORD"`:                     false,
		"${DB_PASSWORD}":                     false,
		"${DB_PASSWORD:-x}":                  false,
		"$(aws ssm get-parameter --name db)": false,
		`"$(cat /run/secrets/db)"`:           false,
		"abc$(cat /run/secrets/db)":          false,
		"abc${DB_PASSWORD}":                  false,
		"`cat /run/secrets/db`":              false,
		"<<EOF":                              false,
		"<<-EOF":                             false,
		"@Microsoft.KeyVault(SecretUri=https://v.vault.azure.net/secrets/db/)": false,
		"%(db_password)s": false,
		"%DB_PASSWORD%":   false,
	} {
		if got := scriptValue(value); got != want {
			t.Errorf("scriptValue(%q) = %v, want %v", value, got, want)
		}
	}
}

// A password that begins with @, % or $ is found in a script, and a
// reference that begins with $ is not.
func TestScriptSecretValuesBeginningWithSpecialCharacters(t *testing.T) {
	t.Parallel()
	for script, want := range map[string]bool{
		"export DB_PASSWORD='@Xk9mPq2LzR8vNw4Tgh'":   true,
		"export DB_PASSWORD=@Xk9mPq2LzR8vNw4Tgh":     true,
		"export DB_PASSWORD=%Xk9mPq2LzR8vNw4Tgh":     true,
		"export DB_PASSWORD='$Xk9mPq2LzR8vNw4Tgh'":   true,
		"DB_PASSWORD: '@Xk9mPq2LzR8vNw4Tgh'":         true,
		"mysql -u root -p'@Xk9mPq2LzR8vNw4Tgh' app":  true,
		"run --api-token %Xk9mPq2LzR8vNw4Tgh":        true,
		"export DB_PASSWORD=$DB_PASSWORD_FROM_SSM":   false,
		`export DB_PASSWORD="$DB_PASSWORD_FROM_SSM"`: false,
		"export DB_PASSWORD=${DB_PASSWORD_FROM_SSM}": false,
		"export DB_PASSWORD=@Microsoft.KeyVault(x)":  false,
		"DB_PASSWORD=%(db_password)s":                false,
		"mysql -u root -p$DB_PASSWORD app":           false,
		"mysql -u root -p'$(cat /run/db)' app":       true,
	} {
		if got := scriptSecret(script) != ""; got != want {
			t.Errorf("scriptSecret(%q): got secret %v, want %v", script, got, want)
		}
	}
}
