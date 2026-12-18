// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/types"
)

// The rule table covers every deprecation L301 reports: each deprecated
// builtin of internal/libsig, each `@deprecated` exported function and each
// field documented as deprecated in the bundled modules. A deprecation with
// no rule must be added here (as a rule, or to the table's exceptions with
// the reason).
func TestRulesCoverDeprecations(t *testing.T) {
	for _, name := range libsig.DeprecatedNames() {
		lib, fn, _ := strings.Cut(name, ".")
		d, _ := libsig.Deprecated(lib, fn)
		if CallRule(lib, "", fn, -1) == nil {
			t.Errorf("deprecated builtin %s (removed in %s) has no fix rule", name, d.Removed)
		}
	}
	files, _ := filepath.Glob("../../modules/*.j")
	if len(files) == 0 {
		t.Fatal("no modules found")
	}
	funcRe := regexp.MustCompile(`^export func ([A-Za-z0-9_]+)\(`)
	structRe := regexp.MustCompile(`^export def struct ([A-Za-z0-9_]+)`)
	fieldRe := regexp.MustCompile(`^\s*\* @field ([A-Za-z0-9_]+) \{[^}]*\} deprecated`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.j") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		stem := strings.TrimSuffix(filepath.Base(f), ".j")
		lines := strings.Split(string(b), "\n")
		for i, l := range lines {
			field := fieldRe.FindStringSubmatch(l)
			deprecatedFn := strings.HasPrefix(strings.TrimSpace(l), "* @deprecated")
			if field == nil && !deprecatedFn {
				continue
			}
			for _, next := range lines[i+1:] {
				if m := funcRe.FindStringSubmatch(next); m != nil && deprecatedFn {
					n++
					if CallRule("", stem, m[1], -1) == nil {
						t.Errorf("%s: `@deprecated` %s.%s has no fix rule", f, stem, m[1])
					}
					break
				}
				if m := structRe.FindStringSubmatch(next); m != nil && field != nil {
					n++
					if FieldRule(stem, m[1], field[1]) == nil {
						t.Errorf("%s: deprecated field %s.%s.%s has no fix rule", f, stem, m[1], field[1])
					}
					break
				}
				if strings.HasPrefix(next, "export ") || strings.HasPrefix(next, "func ") {
					break
				}
			}
		}
	}
	for _, r := range Rules {
		if r.plan == nil || r.Since == "" || r.Removed == "" || r.To == "" {
			t.Errorf("rule %s is incomplete", r.ID())
		}
		if r.Shape && (r.Old == "" || r.Use == "") {
			t.Errorf("shape rule %s has no lint message", r.ID())
		}
	}
}

// A rule marked Gone names a form this interpreter no longer has: the module
// function is not exported, the struct has no such field, the builtin is not
// in internal/libsig, the call shape fits none of its signatures. A rule not
// Gone names a form that still exists. M31.27 removed what 0.29.0
// deprecated, so every rule of rules030 is Gone; the 0.31.0 renames (M32.13)
// are not.
func TestGoneRulesAreRemoved(t *testing.T) {
	read := func(stem string) string {
		b, err := os.ReadFile("../../modules/" + stem + ".j")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	exists := func(r *Rule) bool {
		switch {
		case r.Field != "":
			src := read(r.Module)
			i := strings.Index(src, "export def struct "+r.Name+" {")
			if i < 0 {
				t.Fatalf("%s: no struct %s in %s.j", r.ID(), r.Name, r.Module)
			}
			body := src[i : i+strings.Index(src[i:], "};")]
			return regexp.MustCompile(`(?m)^\s*` + r.Field + ` as `).MatchString(body)
		case r.Module != "":
			return regexp.MustCompile(`(?m)^export func ` + r.Name + `\(`).MatchString(read(r.Module))
		case r.Shape:
			for _, sig := range libsig.Lookup(r.Lib, r.Name) {
				if sig.Accepts(r.Arity) && !(r.Opts != "" && optionsSlot(sig, r.Arity, r.Lib, r.Opts)) {
					return true
				}
			}
			return false
		}
		return len(libsig.Lookup(r.Lib, r.Name)) > 0
	}
	for _, r := range Rules {
		if r.Since == v029 && !r.Gone() {
			t.Errorf("rule %s is not marked removed (M31.27 removed what 0.29.0 deprecated)", r.ID())
		}
		if got := exists(r); got == r.Gone() {
			t.Errorf("rule %s: Gone %v, but the old form exists: %v", r.ID(), r.Gone(), got)
		}
	}
	r := CallRule("decimal", "", "div", 4)
	if want := "`dec.div(a, b, scale, mode)` was removed in 0.30.0; use `dec.divRound(a, b, scale, dec.RoundOptions{mode: ...})`"; r.Message("dec") != want {
		t.Errorf("message %q, want %q", r.Message("dec"), want)
	}
	if want := "`ws.Options.caCert` was removed in 0.30.0; use `tlsOptions.caCert`"; FieldRule("websocket", "Options", "caCert").Message("ws") != want {
		t.Errorf("field message %q", FieldRule("websocket", "Options", "caCert").Message("ws"))
	}
}

// optionsSlot reports whether argument n of sig is the optional options
// struct lib.opts (M32.13), which a shape rule of that count leaves alone.
func optionsSlot(sig libsig.Sig, n int, lib, opts string) bool {
	p, ok := sig.ParamFor(n - 1)
	if !ok || !p.Optional {
		return false
	}
	for _, a := range p.Alts {
		if a.Kind == types.TypeStruct && a.StructNS == lib && a.StructName == opts {
			return true
		}
	}
	return false
}

// Each 0.31.0 rename (M32.13) names a builtin xWith that is still there and
// an x that takes the same arguments with xWith's options struct as its
// optional last one.
func TestLibWithRules(t *testing.T) {
	if len(libWithRules) == 0 {
		t.Fatal("no libWith rules")
	}
	for _, r := range libWithRules {
		if r.Gone() || r.Shape || r.Since != v031 || r.Removed != v032 {
			t.Errorf("%s: want a 0.31.0 rename removed in 0.32.0", r.ID())
		}
		old := libsig.Lookup(r.Lib, r.Name)
		to := strings.TrimPrefix(r.To, "{p}.")
		// The current form: x may also list a deprecated shape of its own
		// (M32.26) while it is accepted, which has no optional last parameter.
		var cur []libsig.Sig
		for _, s := range libsig.Lookup(r.Lib, to) {
			if n := len(s.Params); n > 0 && s.Params[n-1].Optional {
				cur = append(cur, s)
			}
		}
		if len(old) != 1 || len(cur) != 1 {
			t.Errorf("%s: %d signature(s), %s: %d, want one each", r.ID(), len(old), to, len(cur))
			continue
		}
		o, c := old[0], cur[0]
		if len(o.Params) != len(c.Params) || !c.Params[len(c.Params)-1].Optional {
			t.Errorf("%s(%d params) -> %s: want the same parameters, the last optional: %s", r.ID(), len(o.Params), to, c.Text)
			continue
		}
		if o.Owned != c.Owned {
			t.Errorf("%s and %s differ in `owned`", r.ID(), to)
		}
		for i := range o.Params {
			if typesText(o.Params[i].Alts) != typesText(c.Params[i].Alts) {
				t.Errorf("%s: parameter %d is %s, %s's is %s", r.ID(), i+1, typesText(o.Params[i].Alts), to, typesText(c.Params[i].Alts))
			}
		}
	}
}

func typesText(ts []types.Type) string {
	var parts []string
	for _, t := range ts {
		parts = append(parts, t.String())
	}
	return strings.Join(parts, "|")
}

func TestApply(t *testing.T) {
	got, err := Apply("abcdef", []Edit{{4, 4, "X"}, {0, 1, "A"}, {2, 3, ""}, {4, 4, "X"}})
	if err != nil || got != "AbdXef" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := Apply("abcdef", []Edit{{0, 3, "x"}, {2, 4, "y"}}); err == nil {
		t.Error("overlapping edits applied")
	}
	if _, err := Apply("abcdef", []Edit{{2, 2, "x"}, {2, 2, "y"}}); err == nil {
		t.Error("two insertions at one point applied")
	}
}

func TestSourceOffsetRunes(t *testing.T) {
	s := NewSource("aé\nxyz")
	if off, err := s.Offset(1, 3); err != nil || off != 3 {
		t.Errorf("1:3 = %d, %v", off, err)
	}
	if off, err := s.Offset(2, 4); err != nil || off != 7 {
		t.Errorf("2:4 = %d, %v", off, err)
	}
	if _, err := s.Offset(1, 5); err == nil {
		t.Error("a column past the line end was accepted")
	}
}

func TestUnifiedDiff(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	b := "1\n2\nthree\n4\n5\n6\n7\n8\n9\nten\n"
	want := "--- a\n+++ b\n@@ -1,10 +1,10 @@\n 1\n 2\n-3\n+three\n 4\n 5\n 6\n 7\n 8\n 9\n-10\n+ten\n"
	if got := UnifiedDiff("a", "b", a, b, 0); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	a2 := "p\nq\nr\ns\nt\n"
	b2 := "P\nq\nr\ns\nt\n"
	got := UnifiedDiff("a", "b", a2, b2, 100)
	if !strings.Contains(got, "@@ -101,4 +101,4 @@\n-p\n+P\n q\n r\n s\n") {
		t.Errorf("hunk with line base:\n%s", got)
	}
	if UnifiedDiff("a", "b", "same", "same", 0) != "" {
		t.Error("equal texts gave a diff")
	}
}

func TestMarkdownBlocks(t *testing.T) {
	md := "x\n```jennifer\na();\n```\n\n~~~~jennifer excerpt\n```\nb();\n~~~~\n```sh\nc\n```\n  ```jennifer\n  d();\n  ```\n"
	got := MarkdownBlocks(md)
	if len(got) != 3 {
		t.Fatalf("got %d blocks: %+v", len(got), got)
	}
	if got[0].Line != 3 || got[0].Text != "a();\n" {
		t.Errorf("block 0: %+v", got[0])
	}
	if got[1].Line != 7 || got[1].Text != "```\nb();\n" {
		t.Errorf("block 1 (a longer fence holds a shorter one): %+v", got[1])
	}
	if got[2].Line != 14 || got[2].Text != "d();\n" {
		t.Errorf("block 2 (indented fence): %+v", got[2])
	}
}

func TestDocExamples(t *testing.T) {
	c := "/**\n * Text.\n * @example\n * def x as int init f(1);\n *     g($x);\n * @return {int} x\n * @example\n * h();\n */"
	got := DocExamples(c, 10)
	if len(got) != 2 || got[0].Line != 13 || got[0].Text != "def x as int init f(1);\n    g($x);\n" || got[1].Line != 17 || got[1].Text != "h();\n" {
		t.Fatalf("got %+v", got)
	}
	if DocExamples("/* @example\n * f();\n */", 1) != nil {
		t.Error("a plain block comment is no docblock")
	}
}

func TestPragmaFloor(t *testing.T) {
	src := "#!/usr/bin/env jennifer\n# pragma-jennifer-version: >=0.26.0 <0.31.0\nuse io;\n"
	f, err := ReadPragma(src)
	if err != nil || f.Pragma != "0.26.0" || f.PragmaMax != "0.31.0" || f.PragmaLine != 2 {
		t.Fatalf("got %+v, %v", f, err)
	}
	out, err := RaisePragma(src, 2, "0.29.0", f.PragmaMax)
	if err != nil || out != "#!/usr/bin/env jennifer\n# pragma-jennifer-version: >=0.29.0 <0.31.0\nuse io;\n" {
		t.Fatalf("got %q, %v", out, err)
	}
	for _, bad := range []string{"# pragma-jennifer-version: ^0.26.0\n", "# pragma-jennifer-version: >=0.26.0\n# pragma-jennifer-version: >=0.27.0\n"} {
		if _, err := ReadPragma(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	r := CallRule("decimal", "", "div", 3)
	for _, c := range []struct {
		f    Floor
		want bool
	}{
		{Floor{}, true},
		{Floor{Pragma: "0.29.0"}, true},
		{Floor{Pragma: "0.30.0"}, false},
		{Floor{Pragma: "0.26.0", Deck: "0.30.0"}, false},
		{Floor{Pragma: "0.26.0", PragmaMax: "0.29.0"}, false},
		{Floor{Pragma: "0.26.0", PragmaMax: "0.29.1"}, true},
	} {
		if got := c.f.Applies(r); got != c.want {
			t.Errorf("%+v: Applies %v, want %v", c.f, got, c.want)
		}
	}
}

func TestDeckFloor(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("t/deck.toml", "[package]\njennifer = \"no\"\n\n[engines]\njennifer = \">=0.28.0\" # floor\n")
	write("t/src/topics/x.j", "")
	write("y/deck.yaml", "engines:\n  jennifer: \">=0.27.0\"\n")
	write("j/deck.json", "{\"engines\": {\"jennifer\": \">=0.29.0\", \"jennifer-tiny\": \">=0.29.0\"}}")
	write("e/deck.toml", "[package]\nname = \"e\"\n\n[engines]\n")
	write("bad/deck.toml", "[engines]\njennifer = \"~0.28\"\n")
	for dirName, want := range map[string]string{"t/src/topics": "0.28.0", "y": "0.27.0", "j": "0.29.0", "e": ""} {
		got, m, err := DeckFloor(filepath.Join(dir, dirName))
		if err != nil || got != want || m == "" {
			t.Errorf("%s: %q %q %v, want %q", dirName, got, m, err, want)
		}
	}
	if _, _, err := DeckFloor(filepath.Join(dir, "bad")); err == nil {
		t.Error("a malformed engines.jennifer was accepted")
	}
}
