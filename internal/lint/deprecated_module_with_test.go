// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"os"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestRemovedModuleWith: L302 reports the bundled modules' xWith names 0.32.0
// removed for x with an optional options argument (M33.21), with the
// replacement, through any import prefix; x with and without the options
// passes.
func TestRemovedModuleWith(t *testing.T) {
	cases := []struct {
		stem, prefix, src string
		want              []string
	}{
		{"csv", "tab", `def d as tab.Dialect init tab.dialect(";");
def a as list of list of string init tab.parseDialect("a;b", $d);
def b as string init tab.formatDialect($a, $d);
def c as list of list of string init tab.parse("a;b", $d);
def e as string init tab.format(tab.parse("a,b"));`, []string{
			"`tab.parseDialect` was removed in 0.32.0; use `tab.parse` (`jennifer fix` rewrites it)",
			"`tab.formatDialect` was removed in 0.32.0; use `tab.format` (`jennifer fix` rewrites it)",
		}},
		{"jwt", "jwt", `use json;
def p as jwt.Policy;
def k as bytes;
def a as json.Value init jwt.verifyWith("HS256", "t", $k, $p);
def b as json.Value init jwt.verifyWithKeysWith("HS256", "t", {}, $p);
def c as json.Value init jwt.verify("HS256", "t", $k, $p);
def d as json.Value init jwt.verifyWithKeys("HS256", "t", {});`, []string{
			"`jwt.verifyWith` was removed in 0.32.0; use `jwt.verify` (`jennifer fix` rewrites it)",
			"`jwt.verifyWithKeysWith` was removed in 0.32.0; use `jwt.verifyWithKeys` (`jennifer fix` rewrites it)",
		}},
		{"screen", "scr", `def a as scr.Buffer init scr.newScreen(2, 5);
def b as scr.Buffer init scr.buffer(5, 2);`, []string{
			"`scr.newScreen` was removed in 0.32.0; use `scr.buffer(cols, rows)` (`jennifer fix` rewrites it)",
		}},
		{"ratelimit", "rl", `def r as rl.Result;
def a as int init $r.retryAfter + $r.retryAfterSec;`, []string{
			"`rl.Result.retryAfter` was removed in 0.32.0; use `retryAfterSec` (`jennifer fix` rewrites it)",
		}},
	}
	for _, c := range cases {
		t.Run(c.stem, func(t *testing.T) {
			b, err := os.ReadFile("../../modules/" + c.stem + ".j")
			if err != nil {
				t.Fatal(err)
			}
			mod, err := parser.Parse(string(b))
			if err != nil {
				t.Fatal(err)
			}
			cfg := lint.DefaultConfig()
			cfg.Modules = map[string]*parser.Program{c.prefix: mod}
			cfg.Bundled = map[string]bool{c.prefix: true}
			cfg.DeprecatedExports = lint.ModuleDeprecations(cfg.Modules, func(string) ([]byte, error) {
				return b, nil
			})
			src := "import \"" + c.stem + ".j\" as " + c.prefix + ";\n" + c.src
			diags := lintSrcResolved(t, src, only("L301", "L302", "L109"), cfg)
			if len(diags) != len(c.want) {
				t.Fatalf("got %v, want %d L302", diags, len(c.want))
			}
			for i, d := range diags {
				if d.ID != "L302" || d.Message != c.want[i] {
					t.Errorf("got %s %q, want L302 %q", d.ID, d.Message, c.want[i])
				}
			}
		})
	}
}
