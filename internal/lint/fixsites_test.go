// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"os"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// bundledConfig is a Config with the repository's modules of these stems
// imported under their own names.
func bundledConfig(t *testing.T, stems ...string) lint.Config {
	t.Helper()
	cfg := lint.DefaultConfig()
	cfg.Modules = map[string]*parser.Program{}
	cfg.Bundled = map[string]bool{}
	cfg.DeprecatedExports = map[string]map[string]string{}
	for _, stem := range stems {
		b, err := os.ReadFile("../../modules/" + stem + ".j")
		if err != nil {
			t.Fatal(err)
		}
		mod, err := parser.Parse(string(b))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Modules[stem] = mod
		cfg.Bundled[stem] = true
		one := lint.ModuleDeprecations(map[string]*parser.Program{stem: mod}, func(string) ([]byte, error) { return b, nil })
		cfg.DeprecatedExports[stem] = one[stem]
	}
	return cfg
}

func rewrite(t *testing.T, src string, cfg lint.Config) fix.Outcome {
	t.Helper()
	res, err := fix.Rewrite(src, func(text string) ([]fix.Site, *fix.Env, error) {
		toks, err := lexer.TokenizeWithFile(text, "test.j")
		if err != nil {
			return nil, nil, err
		}
		prog, err := parser.ParseTokens(toks)
		if err != nil {
			return nil, nil, err
		}
		return lint.FixSites(prog, cfg), &fix.Env{Prog: prog}, nil
	}, func(*fix.Rule) (bool, string) { return true, "" })
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// A deprecated or removed function named as a value is reported like a call of
// it; fix renames it where only the name changes, and lists it otherwise.
func TestFunctionValues(t *testing.T) {
	cfg := bundledConfig(t, "csv", "plot")
	const src = `use json;
use channel;
import "csv.j";
import "plot.j";
def a as func init json.decodeWith;
def b as list of func init [csv.parseDialect, plot.defaults];
def c as func init channel.len;
def d as func init csv.parseWith;
def e as func init json.decode;
def f as func init csv.parse;
`
	var got []string
	for _, d := range lintSrcResolved(t, src, only("L301", "L302", "L114"), cfg) {
		got = append(got, d.ID+" "+strings.SplitN(d.Message, " ", 2)[0])
	}
	want := "L301 `json.decodeWith`, L301 `csv.parseDialect`, L301 `plot.defaults`, L302 `channel.len`, L302 `csv.parseWith`"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("got  %s\nwant %s", s, want)
	}

	res := rewrite(t, src, cfg)
	fixed := strings.NewReplacer("json.decodeWith", "json.decode", "csv.parseDialect", "csv.parse", "channel.len", "channel.size").Replace(src)
	if res.Text != fixed {
		t.Errorf("rewritten to\n%s", res.Text)
	}
	var notes []string
	for _, n := range res.Notes {
		notes = append(notes, n.Rule)
		if !strings.Contains(n.Reason, "used as a function value") {
			t.Errorf("%s: %s", n.Rule, n.Reason)
		}
	}
	if s := strings.Join(notes, " "); s != "plot.defaults csv.parseWith" {
		t.Errorf("listed %q", s)
	}
}

// A removed builtin with no fix rule, named as a value: L302 names what
// replaces it, and L114 leaves it alone.
func TestRemovedBuiltinValue(t *testing.T) {
	src := "use strings;\ndef f as func init strings.substring;\n"
	diags := lintSrcResolved(t, src, only("L302", "L114"), lint.DefaultConfig())
	if len(diags) != 1 || diags[0].ID != "L302" {
		t.Errorf("got %v, want one L302", diags)
	}
}

// A `when` value is read like any other expression unless it may be an enum
// variant pattern, and a struct literal put there stands in parentheses.
func TestWhenValues(t *testing.T) {
	cfg := bundledConfig(t, "plot")
	src := `import "plot.j";
def x as plot.Options;
match ($x) {
    when plot.defaults() { }
}
`
	if diags := lintSrcResolved(t, src, only("L301"), cfg); len(diags) != 1 {
		t.Errorf("got %v, want one L301", diags)
	}
	want := strings.Replace(src, "plot.defaults()", "(plot.Options{})", 1)
	if res := rewrite(t, src, cfg); res.Text != want || len(res.Notes) != 0 {
		t.Errorf("rewritten to\n%s\n%v", res.Text, res.Notes)
	}

	calls := "def enum E { A{ n as int }, B };\nfunc mk() as E { return E.B{}; }\n" +
		"match (mk()) { when A(a) { } when B { } }\n"
	if diags := lintSrc(t, calls, only("L107", "L108", "L109", "L110"), lint.DefaultConfig()); len(diags) != 0 {
		t.Errorf("enum patterns: got %v, want none", diags)
	}
	src = "func one(n as int) as int { return $n; }\nmatch (1) { when one(\"a\") { } when one() { } when two(1) { } }\n"
	var ids []string
	for _, d := range lintSrc(t, src, only("L107", "L109", "L110"), lint.DefaultConfig()) {
		ids = append(ids, d.ID)
	}
	if s := strings.Join(ids, " "); s != "L110 L109 L107" {
		t.Errorf("got %q, want L110 L109 L107", s)
	}
}

// L106 counts a type written with the module's file stem as a use of an import
// under another alias; the runtime accepts it there and nowhere else.
func TestUnusedImportStemType(t *testing.T) {
	const imp = "import \"./m/multi.j\" as formdata;\n"
	for src, want := range map[string]int{
		imp + "def x as multi.Part;":               0,
		imp + "func f(x as list of multi.Part) {}": 0,
		imp + "def x as other.Part;":               1,
		imp + "def x as int init multi.count();":   1,
	} {
		if diags := lintSrc(t, src, only("L106"), lint.DefaultConfig()); len(diags) != want {
			t.Errorf("%s: got %v, want %d", src, diags, want)
		}
	}
}

// L205 looks at every local copied from a parameter, in declaration order: one
// that takes the value by move does not hide one that copies it.
func TestAccumulatorTwoCopies(t *testing.T) {
	src := `func f(p as list of int) as list of int {
    def aa as list of int init $p;
    def bb as list of int init $p;
    $aa[] = 1;
    $bb[] = 2;
    if (len($aa) > 3) { return $aa; }
    return $bb;
}
func g() as null {
    def v as list of int;
    for (def i in 0..100) { $v = f($v); }
}
g();
`
	for range 50 {
		diags := lintSrcResolved(t, src, only("L205"), lint.DefaultConfig())
		if len(diags) != 1 || !strings.Contains(diags[0].Message, "into local `aa`") {
			t.Fatalf("got %v, want one L205 for `aa`", diags)
		}
	}
}
