// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package yamllib

import (
	"math/rand"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
)

// roundTrip encodes n in both styles and checks that decode gives it back.
func roundTrip(t *testing.T, n node) (flow, block string) {
	t.Helper()
	var out [2]string
	for i := range out {
		text, err := encodeNode(n, i == 0)
		if err != nil {
			t.Fatal(err)
		}
		back, err := decodeYaml(text)
		if err != nil || !back.Equal(n) {
			t.Errorf("%q does not decode to the value encoded (%v)", text, err)
		}
		out[i] = text
	}
	return out[0], out[1]
}

// A string spelled like a YAML 1.2 number yaml.v3 does not know as one is
// quoted, so decode and other YAML 1.2 parsers read a string.
func TestEncodeQuotesNumberLikeStrings(t *testing.T) {
	for _, s := range []string{
		"0x52908400098527886E0F7030069857D2E4169EE7", "0o7777777777777777777777777",
		"1e999", "-9e9999", ".5e999", strings.Repeat("9", 400), "1_000", "1e5", "012", "-0x1ffffffffffffffffffff",
	} {
		flow, block := roundTrip(t, doctree.Map([]string{"k"}, []node{doctree.String(s)}))
		if flow != `{k: "`+s+"\"}\n" || block != `k: "`+s+"\"\n" {
			t.Errorf("%s: written as %q and %q", s, flow, block)
		}
	}
	// No number in any YAML version: stays plain.
	for _, s := range []string{"0b3f2a1", "0b12", "0o9", "0xfg", ".1.", "1.2.3"} {
		if flow, _ := roundTrip(t, doctree.String(s)); flow != s+"\n" {
			t.Errorf("%s: written as %q", s, flow)
		}
	}
}

// U+2028 and U+2029 are line breaks to yaml.v3 and plain characters in YAML
// 1.2, so they are written escaped.
func TestEncodeEscapesUnicodeBreaks(t *testing.T) {
	for _, s := range []string{"\u2028\nline", "\u2029\nx\n", "\u2028", "a\u2028b", "a\nb\u2029c", "a \u2028 b"} {
		flow, block := roundTrip(t, doctree.Map([]string{"k" + s}, []node{doctree.List([]node{doctree.String(s), doctree.String("x")})}))
		if strings.ContainsAny(flow+block, "\u2028\u2029") {
			t.Errorf("%q: written unescaped: %q, %q", s, flow, block)
		}
	}
}

// Random strings of the pieces that matter to YAML's syntax and typing.
func TestEncodeRandomStringsRoundTrip(t *testing.T) {
	pieces := []string{"a", "0", "1", "9", "0x", "0o", "0b", "e", "+", "-", ".", "_", ":", " ", "  ", "\n", "\n\n", "\t", "\r",
		"#", " #", ": ", "- ", "? ", "---", "...", "%", "\u0085", "\u2028", "\u2029", "\ufeff", "\u00e9", "\x00", "'", "\"", "\\",
		"[", "]", "{", "}", ",", "&", "*", "!", "|", ">", "@", "~", "null", "true", ".inf", "<<", "2001-01-01", "ffffffffffffffffffff", "e999"}
	r := rand.New(rand.NewSource(1))
	text := func() string {
		var b strings.Builder
		for k := r.Intn(6); k > 0; k-- {
			b.WriteString(pieces[r.Intn(len(pieces))])
		}
		return b.String()
	}
	for i := 0; i < 5000 && !t.Failed(); i++ {
		s := doctree.String(text())
		roundTrip(t, s)
		roundTrip(t, doctree.Map([]string{"k", "l" + text()}, []node{doctree.List([]node{s, doctree.String(text())}), s}))
	}
}

// Text that is a string in YAML 1.1 and 1.2 alike decodes as one.
func TestDecodeNumberLikeStrings(t *testing.T) {
	for _, s := range []string{"0b3f2a1", "0B12", "-0b12", "0o9", "0xfg", ".1.", ".1.2", "1.2.3"} {
		n, err := decodeYaml("v: " + s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if v := n.Elems()[0]; v.Kind() != doctree.KindString || v.Str() != s {
			t.Errorf("%s decoded as a %s", s, v.TypeName())
		}
	}
	for _, s := range []string{"0b101", "0b1_0", "1e999", ".5e999"} {
		if _, err := decodeYaml("v: " + s); dataerr.KindOf(err) != "yaml" {
			t.Errorf("%s: %v, want a yaml error", s, err)
		}
	}
}

func TestDecodeVersionDirective(t *testing.T) {
	for _, src := range []string{
		"%YAML 1.2\n---\na: x\n", "%YAML 1.1\n---\na: x\n", "\ufeff%YAML \t1.2 # c\n---\na: x\n",
		"# c\n%YAML 1.2\n%TAG !e! tag:e,2000:\n---\na: x\n...\n",
	} {
		n, err := decodeYaml(src)
		if err != nil || n.Kind() != doctree.KindMap || n.Elems()[0].Str() != "x" {
			t.Errorf("%q: %v", src, err)
		}
	}
	docs, err := decodeAllYaml("%YAML 1.2\n---\na\n...\n%YAML 1.2\n---\nb\n")
	if err != nil || len(docs) != 2 || docs[1].Str() != "b" {
		t.Errorf("two documents: %v, %v", docs, err)
	}
	for _, src := range []string{
		"%YAML 1.3\n---\na\n", "%YAML 2.0\n---\na\n", "%YAML 1.20\n---\na\n", "%YAML 1.2x\n---\na\n",
		"%YAML 1.2\n%YAML 1.2\n---\na\n", "%YAML 1.2\n%YAML 1.1\n---\na\n",
	} {
		if _, err := decodeYaml(src); dataerr.KindOf(err) != "yaml" {
			t.Errorf("%q: %v, want a yaml error", src, err)
		}
	}
	// The same text as content is left as it is.
	for _, src := range []string{"a: |\n  %YAML 1.2\n", "a: \"x\n  %YAML 1.2\"\n", "a: x\n  %YAML 1.2\n"} {
		n, err := decodeYaml(src)
		if err != nil || !strings.Contains(n.Elems()[0].Str(), "%YAML 1.2") {
			t.Errorf("%q: %v, %v", src, n, err)
		}
	}
}
