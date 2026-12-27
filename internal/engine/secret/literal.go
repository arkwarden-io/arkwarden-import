// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// Terraform writes into the configuration it generates every value the
// provider doesn't mark sensitive, and providers don't mark the values of
// maps and JSON documents: a Lambda function's environment variables, an
// ECS container definition, an App Service's app settings, a Cloud Run
// container's env. The functions below find the secrets among those values,
// by the name they go by and by their shape, so that Generate moves them
// into sensitive variables (see LiteralsToVariables) and the
// verification gate fails on any that remains (see Literals).

// foundSecret is a secret value written in a string literal of the
// configuration.
type foundSecret struct {
	attribute string // where it is, for people: environment.variables.API_SECRET
	key       string // the name it goes by: a map key, the name of a name/value pair, or an attribute
	value     string
	reason    string
	literal   hclsyntax.Expression // the string, or the number, it is in
	whole     bool                 // it is the whole literal; else a value of the JSON document the string holds
	number    bool                 // it is a number
	// outer and outerKey are the path and key of the string, for a value
	// inside its JSON document.
	outer, outerKey string
}

// tagAttribute reports whether an attribute or block holds tags or labels:
// metadata anyone who can list the resource reads, which the credential
// formats of credentialPatterns and a key that names a secret (see IsName)
// make a secret of, as in an export, but not the shape of a value: a hash
// or an ID is what tags often hold.
func tagAttribute(name string) bool {
	switch name {
	case "tags", "tags_all", "labels", "tag", "terraform_labels", "effective_labels", "default_labels", "user_labels", "resource_labels":
		return true
	}
	return strings.HasSuffix(name, "_tags") || strings.HasSuffix(name, "_labels")
}

// secretsInBody returns the secrets in the string literals of body and its
// nested blocks, in source order. prefix is the path of body, such as
// "environment." for an environment block.
func secretsInBody(body *hclsyntax.Body, prefix string) []foundSecret {
	var found []foundSecret
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	// A name/value pair, such as a Cloud Run container's env block or a
	// CodeBuild environment_variable, names its value.
	pairName := hclfile.StringLiteral(hclfile.AttributeExpr(body, "name"))
	if pairName == "" {
		pairName = hclfile.StringLiteral(hclfile.AttributeExpr(body, "key"))
	}
	reference := IsReferenceType(hclfile.StringLiteral(hclfile.AttributeExpr(body, "type")))
	for _, name := range names {
		expr := body.Attributes[name].Expr
		switch {
		case tagAttribute(name):
			found = append(found, secretsInExpr(expr, prefix+name, name, false, true)...)
		case name == "value" && pairName != "" && !reference:
			found = append(found, secretsInExpr(expr, prefix+name, pairName, true, false)...)
		default:
			found = append(found, secretsInExpr(expr, prefix+name, name, false, false)...)
		}
	}
	count := map[string]int{}
	for _, b := range body.Blocks {
		count[b.Type]++
	}
	index := map[string]int{}
	for _, b := range body.Blocks {
		segment := b.Type
		if count[b.Type] > 1 {
			segment += "[" + strconv.Itoa(index[b.Type]) + "]"
		}
		index[b.Type]++
		if tagAttribute(b.Type) {
			// Tags written as blocks, such as an Auto Scaling group's.
			for _, f := range secretsInBody(b.Body, prefix+segment+".") {
				if f.reason != "" && (CredentialFormat(f.value) != "" || IsName(f.key)) {
					found = append(found, f)
				}
			}
			continue
		}
		found = append(found, secretsInBody(b.Body, prefix+segment+".")...)
	}
	return found
}

// IsReferenceType reports whether the type of a name/value pair says its
// value names a secret kept elsewhere, as a CodeBuild environment
// variable of type PARAMETER_STORE or SECRETS_MANAGER does.
func IsReferenceType(t string) bool {
	switch strings.ToUpper(t) {
	case "PARAMETER_STORE", "SECRETS_MANAGER", "SECRET_MANAGER", "SECRETSMANAGER":
		return true
	}
	return false
}

// secretsInExpr returns the secrets in expr, found at path under key.
// freeForm says the key is a name someone chose, such as a map key, rather
// than an argument of the provider's schema: only then do the name and the
// shape of a value make it a secret, while credential formats count
// everywhere. Tags have the credential formats looked for, and the key's
// name, but not the shape of a value.
func secretsInExpr(expr hclsyntax.Expression, path, key string, freeForm, tags bool) []foundSecret {
	return secretsInPolicy(expr, path, key, freeForm, tags, false)
}

// secretsInPolicy is secretsInExpr below an IAM policy's Condition when
// condition is set (see secretsInJSONString).
func secretsInPolicy(expr hclsyntax.Expression, path, key string, freeForm, tags, condition bool) []foundSecret {
	switch e := expr.(type) {
	case *hclsyntax.TemplateExpr:
		return secretsInTemplate(e, path, key, freeForm, tags, condition)
	case *hclsyntax.ObjectConsExpr:
		return secretsInObject(e, path, tags, condition)
	case *hclsyntax.TupleConsExpr:
		return secretsInTuple(e, path, key, freeForm, tags, condition)
	case *hclsyntax.FunctionCallExpr:
		if e.Name == "jsonencode" && len(e.Args) == 1 {
			return secretsInPolicy(e.Args[0], path, key, true, tags, condition)
		}
	case *hclsyntax.LiteralValueExpr:
		// A number, as a document written with jsonencode holds it.
		if freeForm && e.Val.Type() == cty.Number && !e.Val.IsNull() && IsName(key) && !condition {
			value := e.Val.AsBigFloat().Text('f', -1)
			if reason := Reason(key, value, true); reason != "" {
				return []foundSecret{{attribute: path, key: key, value: value, reason: reason, literal: e, whole: true, number: true}}
			}
		}
	case *hclsyntax.ParenthesesExpr:
		return secretsInPolicy(e.Expression, path, key, freeForm, tags, condition)
	}
	return nil
}

// secretsInTemplate is secretsInPolicy for a string literal.
func secretsInTemplate(e *hclsyntax.TemplateExpr, path, key string, freeForm, tags, condition bool) []foundSecret {
	value := hclfile.StringLiteral(e)
	if value == "" {
		return nil
	}
	// A script, such as an instance's user data, is looked into
	// line by line: a secret it sets moves the whole script. So is
	// any other text that holds commands (see commandText).
	if !tags && (scriptKey(key) || commandText(key, value, false)) {
		if reason := scriptSecret(value); reason != "" {
			return []foundSecret{{attribute: path, key: key, value: value, reason: reason, literal: e, whole: true}}
		}
	}
	// A JSON document is looked into first, so that a secret in it
	// becomes a variable of its own and the rest keeps its text; the
	// whole value is judged only when nothing in it is a secret.
	if !tags {
		if found := secretsInJSONString(e, value, path, key); len(found) > 0 {
			return found
		}
	}
	keyName := key
	if condition {
		keyName = ""
	}
	// A tag has the name of its key looked at too, not the shape of
	// its value (see Reason: a value whose key names a secret is one
	// unless it holds none at all).
	if reason := Reason(keyName, value, freeForm && !tags || tags && IsName(keyName)); reason != "" {
		return []foundSecret{{attribute: path, key: key, value: value, reason: reason, literal: e, whole: true}}
	}
	return nil
}

// secretsInObject is secretsInPolicy for an object.
func secretsInObject(e *hclsyntax.ObjectConsExpr, path string, tags, condition bool) []foundSecret {
	values := map[string]string{}
	for _, item := range e.Items {
		if k := hclfile.ObjectKey(item.KeyExpr); k != "" {
			values[k] = hclfile.StringLiteral(item.ValueExpr)
		}
	}
	pairName := firstOf(values, "name", "Name", "key", "Key")
	reference := IsReferenceType(firstOf(values, "type", "Type"))
	var found []foundSecret
	for _, item := range e.Items {
		k := hclfile.ObjectKey(item.KeyExpr)
		if k == "" {
			continue
		}
		itemKey := k
		if (k == "value" || k == "Value") && pairName != "" {
			if reference {
				continue
			}
			itemKey = pairName
		}
		found = append(found, secretsInPolicy(item.ValueExpr, path+pathSegment(k), itemKey, true, tags, condition || k == "Condition")...)
	}
	return found
}

// secretsInTuple is secretsInPolicy for a list.
func secretsInTuple(e *hclsyntax.TupleConsExpr, path, key string, freeForm, tags, condition bool) []foundSecret {
	var found []foundSecret
	// The value of a flag that names a secret is the entry after
	// it, in a list of arguments (see splitSecret).
	var entries []string
	if !tags && !condition && commandKey(key) {
		entries = make([]string, len(e.Exprs))
		for i, item := range e.Exprs {
			entries[i] = hclfile.StringLiteral(item)
		}
	}
	for i, item := range e.Exprs {
		at := fmt.Sprintf("%s[%d]", path, i)
		if literal, ok := item.(*hclsyntax.TemplateExpr); ok && entries != nil {
			if k, reason := splitSecret(entries, i); reason != "" {
				found = append(found, foundSecret{attribute: at, key: k, value: entries[i], reason: reason, literal: literal, whole: true})
				continue
			}
		}
		found = append(found, secretsInPolicy(item, at, key, freeForm, tags, condition)...)
	}
	return found
}

func firstOf(values map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := values[k]; v != "" {
			return v
		}
	}
	return ""
}

// pathSegment renders a key as the next step of a path: .name, or
// ["key"] when it isn't an identifier.
func pathSegment(k string) string {
	if hclsyntax.ValidIdentifier(k) {
		return "." + k
	}
	return "[" + strconv.Quote(k) + "]"
}

// secretsInJSONString returns the secrets in the JSON document a string
// holds, such as a container definition Terraform didn't recognise as one.
func secretsInJSONString(e *hclsyntax.TemplateExpr, value, path, key string) []foundSecret {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var doc any
	if decoder.Decode(&doc) != nil {
		return nil
	}
	w := &jsonSecretWalk{e: e, path: path, key: key}
	w.walk(doc, "jsondecode("+path+")", key, false)
	return w.found
}

// jsonSecretWalk collects the secrets in a JSON document held by the string
// literal e, which is at path under key.
type jsonSecretWalk struct {
	e     *hclsyntax.TemplateExpr
	path  string
	key   string
	found []foundSecret
}

// add records a secret at at, by name, of value v, for reason.
func (w *jsonSecretWalk) add(at, name, v, reason string) {
	w.found = append(w.found, foundSecret{attribute: at, key: name, value: v, reason: reason, literal: w.e, outer: w.path, outerKey: w.key})
}

// walkTags looks at the tags of a document: an object of keys and
// values, or a list of objects that pair a key with a value, as an ECS
// container definition has them ({"key": .., "value": ..}, "Key" and
// "Value", or "name" and "value").
func (w *jsonSecretWalk) walkTags(v any, at, name string) {
	switch v := v.(type) {
	case json.Number:
		w.walkNumber(v, at, name)
	case string:
		if reason := Reason(name, v, IsName(name)); reason != "" {
			w.add(at, name, v, reason)
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		pairName := tagPairName(v)
		for _, k := range keys {
			itemKey := k
			if pairName != "" {
				// The value goes by the pair's key, which is no secret
				// on its own.
				switch k {
				case "key", "Key", "name", "Name":
					continue
				case "value", "Value":
					itemKey = pairName
				}
			}
			w.walkTags(v[k], at+pathSegment(k), itemKey)
		}
	case []any:
		for i, item := range v {
			w.walkTags(item, fmt.Sprintf("%s[%d]", at, i), name)
		}
	}
}

// walk looks at v, at at, by name. condition is set below an IAM policy's
// Condition, whose keys are AWS's condition keys, such as
// token.actions.githubusercontent.com:sub, not names someone chose: they
// don't make a value a secret, though a credential or a random-looking
// value there still is one.
func (w *jsonSecretWalk) walk(v any, at, name string, condition bool) {
	switch v := v.(type) {
	case string:
		keyName := name
		if condition {
			keyName = ""
		}
		reason := Reason(keyName, v, true)
		if reason == "" && !condition && commandText(name, v, true) {
			reason = scriptSecret(v)
		}
		if reason != "" {
			w.add(at, name, v, reason)
		}
	case json.Number:
		if !condition {
			w.walkNumber(v, at, name)
		}
	case map[string]any:
		w.walkObject(v, at, condition)
	case []any:
		w.walkList(v, at, name, condition)
	}
}

// walkNumber records a number under a name that says it is a secret, such
// as {"db_password": 84629137}.
func (w *jsonSecretWalk) walkNumber(v json.Number, at, name string) {
	if !IsName(name) {
		return
	}
	if reason := Reason(name, v.String(), true); reason != "" {
		w.add(at, name, v.String(), reason)
	}
}

// walkObject is walk for an object.
func (w *jsonSecretWalk) walkObject(v map[string]any, at string, condition bool) {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairName, _ := v["name"].(string)
	if pairName == "" {
		pairName, _ = v["Name"].(string)
	}
	for _, k := range keys {
		if tagAttribute(strings.ToLower(k)) {
			// Tags have the credential formats and the key's name looked
			// at, as an HCL tag does, but not the shape of a value.
			// Below a Condition the keys are AWS's, and no tags.
			if !condition {
				w.walkTags(v[k], at+pathSegment(k), k)
			}
			continue
		}
		itemKey := k
		if (k == "value" || k == "Value") && pairName != "" {
			itemKey = pairName
		}
		w.walk(v[k], at+pathSegment(k), itemKey, condition || k == "Condition")
	}
}

// walkList is walk for a list.
func (w *jsonSecretWalk) walkList(v []any, at, name string, condition bool) {
	var entries []string
	if !condition && commandKey(name) {
		entries = make([]string, len(v))
		for i, item := range v {
			entries[i], _ = item.(string)
		}
	}
	for i, item := range v {
		itemAt := fmt.Sprintf("%s[%d]", at, i)
		if entries != nil {
			if k, reason := splitSecret(entries, i); reason != "" {
				w.add(itemAt, k, entries[i], reason)
				continue
			}
		}
		w.walk(item, itemAt, name, condition)
	}
}

// tagPairName returns the key of a tag written as a pair, an object with a
// "key" or "name" and a "value", in any case of the first letter, or "".
func tagPairName(m map[string]any) string {
	if _, ok := m["value"]; !ok {
		if _, ok := m["Value"]; !ok {
			return ""
		}
	}
	for _, k := range []string{"key", "Key", "name", "Name"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// scriptKey reports whether key is an argument or metadata key that holds
// a script an instance runs, such as an EC2 launch template's user_data,
// kept in base64, or a Compute Engine instance's startup script.
func scriptKey(key string) bool {
	switch strings.ToLower(key) {
	case "user_data", "user_data_base64", "custom_data", "metadata_startup_script", "startup_script",
		"user-data", "startup-script", "shutdown-script", "windows-startup-script-ps1", "windows-startup-script-cmd",
		"sysprep-specialize-script-ps1", "sysprep-specialize-script-cmd", "cloud-init", "cloud_init":
		return true
	}
	return false
}

// commandKey reports whether key is an argument or a key of a JSON document
// that holds commands, or a list of them, that something runs: a CodeBuild
// buildspec, an SSM document's runCommand, a VM extension's
// commandToExecute, a Cloud Build step's script, args and env (a list of
// NAME=value).
func commandKey(key string) bool {
	switch strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key)) {
	case "buildspec", "commandtoexecute", "runcommand", "command", "commands", "script", "scripts",
		"args", "arguments", "entrypoint", "cmd", "env", "inline", "precommands", "postcommands":
		return true
	}
	return false
}

// commandText reports whether the string value under key is to be looked
// into as a script (see scriptSecret): it is under a key that holds
// commands, or it has several lines. A string that is itself a JSON
// document is not, unless inJSON says it is a string within one: its
// values are looked into one by one.
func commandText(key, value string, inJSON bool) bool {
	if commandKey(key) {
		return true
	}
	if !strings.Contains(strings.TrimSpace(value), "\n") {
		return false
	}
	if t := strings.TrimSpace(value); !inJSON && (t[0] == '{' || t[0] == '[') {
		return false
	}
	return true
}

var (
	// scriptAssignment finds what a line of a script sets: an environment
	// variable (NAME=value, export NAME=value, $env:NAME = value), a YAML
	// key (name: value), or a command-line option (--name value,
	// --name=value).
	scriptAssignment = []*regexp.Regexp{
		regexp.MustCompile(`(?:^|[\s;&|(])(?:export\s+|set\s+|\$env:)?([A-Za-z_][A-Za-z0-9_]*)\s*=\s*("[^"]*"|'[^']*'|[^\s;&|]+)`),
		regexp.MustCompile(`^\s*-?\s*([A-Za-z_][A-Za-z0-9_-]*)\s*:\s+("[^"]*"|'[^']*'|\S+)\s*$`),
		regexp.MustCompile(`(?:^|\s)--([A-Za-z][A-Za-z0-9-]*)(?:=|\s+)("[^"]*"|'[^']*'|[^\s;&|-][^\s;&|]*)`),
	}
	// mysqlPassword finds the password a mysql command line gives as
	// -p<password>.
	mysqlPassword = regexp.MustCompile(`\bmysql(?:dump|admin)?\b.*\s-p("[^"]+"|'[^']+'|[^\s'"]+)`)
	// base64Text is what a base64 script, such as a launch template's user
	// data, looks like.
	base64Text = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

// scriptSecret says why the script value holds a secret, or returns "": a
// credential format anywhere in it, or a line that sets a key whose name
// says it is a secret (see Reason) to a value of its own, not one it
// reads from elsewhere, as "$DB_PASSWORD" or "$(aws secretsmanager ...)"
// does. A script in base64 is decoded first.
func scriptSecret(value string) string {
	text := value
	if v := strings.TrimSpace(value); len(v)%4 == 0 && base64Text.MatchString(v) {
		if decoded, err := base64.StdEncoding.DecodeString(v); err == nil && utf8.Valid(decoded) {
			text = string(decoded)
		}
	}
	if name := CredentialFormat(text); name != "" {
		return "the script holds what looks like a " + name
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if m := mysqlPassword.FindStringSubmatch(line); m != nil && scriptValue(m[1]) {
			return "the script gives mysql a password"
		}
		for _, re := range scriptAssignment {
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				key, v := m[1], strings.Trim(m[2], `"'`)
				if IsName(key) && !prose(line, m[0], m[2]) && scriptValue(m[2]) && Reason(key, v, true) != "" {
					return "the script sets " + key + ", whose name says it is a secret"
				}
			}
		}
	}
	return ""
}

// prose reports whether a short value that match, an assignment in line,
// gives is a word of a sentence, as in "token = see the vault": written
// with spaces around "=", which no shell takes, and followed by more words.
// A quoted value isn't one, nor is what export, set or $env: assign, or
// what a comment or a separator follows.
func prose(line, match, written string) bool {
	if secretdetect.Searchable(strings.Trim(written, `"'`)) || !strings.Contains(match, " =") && !strings.Contains(match, "= ") {
		return false
	}
	if strings.HasPrefix(written, `"`) || strings.HasPrefix(written, "'") || assignsVariable.MatchString(line) {
		return false
	}
	_, rest, _ := strings.Cut(line, match)
	if !strings.HasPrefix(rest, " ") {
		return false
	}
	rest = strings.TrimSpace(rest)
	return rest != "" && !strings.ContainsRune("#;&|", rune(rest[0]))
}

// assignsVariable finds a line that sets a variable of a shell.
var assignsVariable = regexp.MustCompile(`(?i)^\s*(export\s|set\s|\$env:)`)

// flagPattern finds an entry of a command array that is a flag with its
// value in the entry after it: --password, -client-secret.
var flagPattern = regexp.MustCompile(`^--?([A-Za-z][A-Za-z0-9-]*)$`)

// optionPattern finds an entry that is an option of its own, as options are
// written: --words, with its value or without, or a one-letter -x. A value
// such as --Abc123 or -Xy9 isn't one.
var optionPattern = regexp.MustCompile(`^(--[a-z]+(-[a-z]+)*(=.*)?|-[A-Za-z])$`)

// takesNoValue reports whether flag is one that stands alone, such as
// password-stdin or no-password.
func takesNoValue(flag string) bool {
	return strings.HasSuffix(flag, "-stdin") || strings.HasPrefix(flag, "no-")
}

// splitSecret says whether entry i of a command array (args, command,
// entrypoint) is the value of a flag whose name says it is a secret, which
// the entry before it gives, as ["--password", "x"] does: it returns the
// key the value goes by and why it is a secret. The value is judged as one a
// script sets is (see scriptValue), so that "$DB_PASSWORD" and a file stay.
// Only the value is one: the flag is only a name. mysql's -p is not one of
// these flags: followed by an entry of its own, it asks for the password, and
// that entry is the database.
func splitSecret(entries []string, i int) (key, reason string) {
	if i == 0 {
		return "", ""
	}
	m := flagPattern.FindStringSubmatch(entries[i-1])
	if m == nil {
		return "", ""
	}
	key = m[1]
	// A flag without a value, such as --password-stdin, has something else
	// after it, and one whose value is left out has the next option there.
	if !IsName(key) || takesNoValue(key) || optionPattern.MatchString(entries[i]) || !scriptValue(entries[i]) || Reason(key, strings.Trim(entries[i], `"'`), true) == "" {
		return "", ""
	}
	return key, "the command gives " + entries[i-1] + ", whose name says it is a secret, a value of its own"
}

// scriptValue reports whether a value a script sets, as it is written
// there with its quotes, is a value of its own, not a reference to a
// variable, a command, a file or a secret store. Only the shapes that are
// references count as one: $ followed by { ( or an identifier character, a
// command in backticks, << (a here-document), @Microsoft.KeyVault(, %(name)s
// and %NAME%. $, @, % and < otherwise begin a password like any other
// character, and a $ inside single quotes is not one at all.
func scriptValue(v string) bool {
	literal := len(v) > 1 && v[0] == '\'' && v[len(v)-1] == '\''
	v = strings.Trim(v, `"'`)
	switch v {
	case "", "|", "|-", ">", ">-", "{", "[":
		// Nothing, or where a YAML or JSON value starts.
		return false
	}
	switch {
	case strings.HasPrefix(v, "<<"), strings.HasPrefix(v, "@Microsoft.KeyVault("):
		return false
	case valueReference.MatchString(v):
		return false
	case literal:
		return true
	case v[0] == '`', strings.Contains(v, "$(") || strings.Contains(v, "${"):
		return false
	case v[0] == '$' && len(v) > 1 && (v[1] == '{' || v[1] == '(' || v[1] == '_' || isASCIIAlnum(v[1])):
		return false
	}
	return true
}

// valueReference matches a value that begins with a reference: a Python-style
// %(name)s format key or a Windows %NAME% variable.
var valueReference = regexp.MustCompile(`^(?:%\([A-Za-z_][A-Za-z0-9_]*\)s|%[A-Za-z_][A-Za-z0-9_]*%)`)

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Reason says why value, going by key, is a secret, or returns "" (see
// secretdetect.Reason, whose answers are the check's and the export's).
func Reason(key, value string, freeForm bool) string {
	return secretdetect.Reason(key, value, freeForm)
}

// CredentialFormat returns the name of the credential format value has,
// such as a private key, or "" (see secretdetect.CredentialFormat).
func CredentialFormat(value string) string {
	return secretdetect.CredentialFormat(value)
}

// IsName reports whether key names a secret, such as API_SECRET,
// DB_PASSWORD or clientSecret, but not SECRET_ARN or ACCESS_KEY_ID (see
// secretdetect.IsName).
func IsName(key string) bool {
	return secretdetect.IsName(key)
}
