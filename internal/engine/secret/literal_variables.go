// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/secretdetect"
)

// awsAccessKeyIDTag finds a tag key that is an AWS access key ID.
var awsAccessKeyIDTag = regexp.MustCompile(`^(AKIA|ASIA)[0-9A-Z]{16}$`)

// accessKeyTagWarnings returns a warning for each tag of the resources in
// body whose key is an AWS access key ID, as people tag IAM users with the
// keys they hold. An ID alone isn't a secret, but it is worth a look.
func accessKeyTagWarnings(address string, body *hclsyntax.Body) []string {
	var warnings []string
	for _, name := range []string{"tags", "tags_all"} {
		obj, ok := hclfile.AttributeExpr(body, name).(*hclsyntax.ObjectConsExpr)
		if !ok {
			continue
		}
		for _, item := range obj.Items {
			if k := hclfile.ObjectKey(item.KeyExpr); awsAccessKeyIDTag.MatchString(k) {
				warnings = append(warnings, fmt.Sprintf("%s has a tag named after the AWS access key ID %s…%s. An access key ID alone isn't a secret, but check that the tag is meant to be there and that the key's secret isn't kept anywhere near it", address, k[:4], k[len(k)-4:]))
			}
		}
	}
	return warnings
}

// LiteralsToVariables moves each secret value written in the
// resources of the file at path into a new sensitive variable, named after
// the resource and the key the value goes by, other than the variables in
// taken, and rewrites the file. A value inside the JSON document of a
// string is replaced in the string (as ${jsonencode(var.name)}) where
// jsonencode writes it as the string has it; otherwise the whole string
// moves into the variable.
// It returns the variables, with the values, which arkwarden-import's own plans
// need (see Values), and warnings about tags named after AWS access
// key IDs.
func LiteralsToVariables(path string, taken map[string]bool) ([]Variable, []string, error) {
	file, err := hclfile.Load(path)
	if err != nil {
		return nil, nil, err
	}
	src := file.Src
	mv := &literalMover{src: src, used: map[string]bool{}}
	for name := range taken {
		if v, ok := strings.CutPrefix(name, "var."); ok {
			mv.used[v] = true
		}
	}
	var warnings []string
	for _, b := range file.Syntax.Blocks {
		if b.Type != "resource" || len(b.Labels) != 2 {
			continue
		}
		address := b.Labels[0] + "." + b.Labels[1]
		warnings = append(warnings, accessKeyTagWarnings(address, b.Body)...)
		mv.moveResource(address, b.Body)
	}
	if len(mv.edits) == 0 {
		return nil, warnings, nil
	}
	out := applyEdits(src, mv.edits)
	if _, diags := hclfile.ParseDiagnostics(path, out); diags.HasErrors() {
		return nil, nil, fmt.Errorf("move secrets out of %s: %w", path, diags)
	}
	return mv.secrets, warnings, fsutil.WriteFile(path, hclwrite.Format(out), 0o644)
}

// literalMover collects the edits and variables of the secrets moved out of
// one file's resources, and the variable names in use.
type literalMover struct {
	src     []byte
	used    map[string]bool
	edits   []edit
	secrets []Variable
}

// name returns a variable name for the key of the resource at address that
// is not in use yet, and marks it as in use.
func (m *literalMover) name(address, key string) string {
	base := strings.Trim(notInVariableName.ReplaceAllString(address+"_"+strings.ToLower(key), "_"), "_")
	n := base
	for i := 2; m.used[n]; i++ {
		n = fmt.Sprintf("%s_%d", base, i)
	}
	m.used[n] = true
	return n
}

// moveResource moves the secrets found in the body of the resource at
// address into variables.
func (m *literalMover) moveResource(address string, body *hclsyntax.Body) {
	found := secretsInBody(body, "")
	// Group what is inside JSON strings by string: each string is
	// either edited in place or moved whole.
	var order []hclsyntax.Expression
	inJSON := map[hclsyntax.Expression][]foundSecret{}
	for _, f := range found {
		if f.whole {
			v := m.name(address, f.key)
			rng := f.literal.Range()
			m.edits = append(m.edits, edit{rng.Start.Byte, rng.End.Byte, keepNewline(m.src, rng, "var."+v)})
			// A number stays one, so that the plan stays the same.
			ty := cty.String
			if f.number {
				ty = cty.Number
			}
			m.secrets = append(m.secrets, Variable{Variable: v, Address: address, Attribute: f.attribute, key: f.key, value: f.value, Type: ty})
			continue
		}
		if _, ok := inJSON[f.literal]; !ok {
			order = append(order, f.literal)
		}
		inJSON[f.literal] = append(inJSON[f.literal], f)
	}
	for _, literal := range order {
		m.moveJSONString(address, literal, inJSON[literal])
	}
}

// moveJSONString moves the secrets found in the JSON document of the string
// literal: edited in the string where every value can be, otherwise the
// whole string moves into one variable.
func (m *literalMover) moveJSONString(address string, literal hclsyntax.Expression, found []foundSecret) {
	rng := literal.Range()
	start, end := rng.Start.Byte, rng.End.Byte
	text := string(m.src[start:end])
	if !editableInPlace(text, found) {
		whole := found[0]
		v := m.name(address, whole.outerKey)
		m.edits = append(m.edits, edit{start, end, keepNewline(m.src, rng, "var."+v)})
		m.secrets = append(m.secrets, Variable{Variable: v, Address: address, Attribute: whole.outer, key: whole.outerKey, value: hclfile.StringLiteral(literal), Type: cty.String})
		return
	}
	// jsonencode writes the quotes and escapes what the variable
	// is set to, which may need it where the value found doesn't.
	// A value the string repeats is one variable: replacing it
	// replaces every occurrence.
	byValue := map[string]bool{}
	for _, f := range found {
		if byValue[f.value] {
			continue
		}
		byValue[f.value] = true
		v := m.name(address, f.key)
		text = strings.ReplaceAll(text, `\"`+f.value+`\"`, `${jsonencode(var.`+v+`)}`)
		m.secrets = append(m.secrets, Variable{Variable: v, Address: address, Attribute: f.attribute, key: f.key, value: f.value, Type: cty.String})
	}
	m.edits = append(m.edits, edit{start, end, text})
}

// editableInPlace reports whether every value of found can be replaced in
// the text of its quoted string.
func editableInPlace(text string, found []foundSecret) bool {
	inPlace := strings.HasPrefix(text, `"`)
	for _, f := range found {
		if !inPlace {
			break
		}
		// The value must be in the text as it is, and jsonencode
		// must write it as the text has it, so that the plan
		// stays the same: jsonencode escapes <, >, & and the
		// Unicode line separators.
		inPlace = !strings.ContainsAny(f.value, "\"\\$%<>&\u2028\u2029") && !strings.ContainsFunc(f.value, unicode.IsControl) &&
			strings.Contains(text, `\"`+f.value+`\"`)
		// Every occurrence is replaced: a short or common value only
		// where each is one of the secrets, by its place.
		if inPlace && !secretdetect.Searchable(f.value) {
			places := 0
			for _, other := range found {
				if other.value == f.value {
					places++
				}
			}
			inPlace = strings.Count(text, `\"`+f.value+`\"`) == places
		}
	}
	return inPlace
}

// edit replaces the bytes of a file from start to end with text.
type edit struct {
	start, end int
	text       string
}

// applyEdits returns src with each of edits, which don't overlap, made:
// one pass over src, not a copy of the rest of it per edit.
func applyEdits(src []byte, edits []edit) []byte {
	sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	size := len(src)
	for _, e := range edits {
		size += len(e.text) - (e.end - e.start)
	}
	out := make([]byte, 0, size)
	last := 0
	for _, e := range edits {
		out = append(out, src[last:e.start]...)
		out = append(out, e.text...)
		last = e.end
	}
	return append(out, src[last:]...)
}

// keepNewline returns text, followed by a newline if the source range ends
// with one, as a heredoc's does.
func keepNewline(src []byte, rng hcl.Range, text string) string {
	if rng.End.Byte > 0 && rng.End.Byte <= len(src) && src[rng.End.Byte-1] == '\n' {
		return text + "\n"
	}
	return text
}
