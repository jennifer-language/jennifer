// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package lint_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lint"
)

// L125 (M32.35): a call through a func that may be null is reported unless a
// guard on its path covers it.
func TestNullCall(t *testing.T) {
	const s = "def struct S { cb as func(int) init null, n as int init 0 };\n"
	const outer = s + "def struct O { s as S, n as int init 0 };\n"
	const named = "func noop(x as int) {}\ndef struct N { cb as func(int) init noop };\n"
	bad := []struct{ src, want string }{
		{s + "func f(x as S) { $x.cb(1); }", "`$x.cb` may be null"},
		{s + "func f(x as S) { if ($x.n > 0) { return; } $x.cb(1); }", "`$x.cb`"},
		{s + "func f(x as S) { if ($x.cb == null) { $x.n = 1; } $x.cb(1); }", "`$x.cb`"},
		{s + "func f(x as S) { if ($x.cb != null) { $x.cb = null; $x.cb(1); } }", "`$x.cb`"},
		{s + "func f(x as S) { if ($x.cb != null or $x.n > 0) { $x.cb(1); } }", "`$x.cb`"},
		{s + "func f(x as S) { def g as func(int) init $x.cb; $g(1); }", "`$g` may be null"},
		{s + "func f(xs as list of S) { $xs[0].cb(1); }", "`$xs[0].cb`"},
		// A literal that leaves the field out, sets it to null, or to what may be null.
		{s + "func f() { def x as S init S{n: 1}; $x.cb(1); }", "`$x.cb`"},
		{s + "func f() { def x as S init S{cb: null}; $x.cb(1); }", "`$x.cb`"},
		{s + "func f(y as S) { def x as S init S{cb: $y.cb}; $x.cb(1); }", "`$x.cb`"},
		{s + "func f() { def x as S init S{cb: noop}; $x = S{}; $x.cb(1); }\nfunc noop(v as int) {}", "`$x.cb`"},
		{outer + "func f() { def x as O init O{s: S{}}; $x.s.cb(1); }", "`$x.s.cb`"},
		{s + "func f(x as S) { for (def i in 0..3) { if ($x.cb != null) { $x.cb(1); } $x.cb(2); } }", "`$x.cb`"},
		{s + "func f(x as S) { while ($x.n < 3) { $x.cb(1); $x.n = $x.n + 1; } }", "`$x.cb`"},
		{s + "func f(x as S) { def h as func init func() { $x.cb(1); }; $h(); }", "`$x.cb`"},
		{"func f() { def g as func(int); $g(1); }", "`$g`"},
		{"func f(c as bool) { def g as func(int) init null; if ($c) { $g = func(x as int) {}; } $g(1); }", "`$g`"},
		{"def g as func(int);\nfunc f() { $g(1); }", "`$g`"},
		{named + "def n as N init N{cb: null};\nfunc f(x as N) { $x.cb(1); }", "`$x.cb`"},
		{"func f(cb as func(int)) { $cb = null; $cb(1); }", "`$cb`"},
		// A global set to null in a func literal, at top level or nested.
		{named + "def g as func(int) init noop;\ndef clear as func init func() { $g = null; };\nfunc f() { $g(1); }", "`$g`"},
		{named + "def g as func(int) init noop;\ndef h as func init func() { def k as func init func() { $g = null; }; $k(); };\nfunc f() { $g(1); }", "`$g`"},
		// A literal reads a global when it runs, not where it is written.
		{"def g as func(int) init null;\nfunc f() { if ($g != null) { def h as func init func() { $g(1); }; $h(); } }", "`$g`"},
		{"def g as func(int) init null;\nif ($g != null) { def h as func init func() { $g(1); }; $h(); }", "`$g`"},
	}
	for _, c := range bad {
		diags := lintSrcResolved(t, c.src, only("L125"), lint.DefaultConfig())
		if len(diags) != 1 || !strings.Contains(diags[0].Message, c.want) {
			t.Errorf("%q: got %v, want one L125 %q", c.src, diags, c.want)
		}
	}
	good := []string{
		s + "func noop(x as int) {}\nfunc f() { def x as S init S{cb: noop}; $x.cb(1); }",
		s + "func f() { def x as S init S{}; $x = S{cb: func(v as int) {}}; $x.cb(1); }",
		s + "func f(y as S) { if ($y.cb != null) { def x as S init S{cb: $y.cb}; $x.cb(1); } }",
		outer + "func noop(x as int) {}\nfunc f() { def x as O init O{s: S{cb: noop}}; $x.s.cb(1); }",
		outer + "func f(y as S) { if ($y.cb != null) { def x as O init O{s: $y}; $x.s.cb(1); } }",
		s + "func f(x as S) { if ($x.cb != null) { $x.cb(1); } }",
		s + "func f(x as S) { if (null != $x.cb) { $x.cb(1); } }",
		s + "func f(x as S) { if (not ($x.cb == null)) { $x.cb(1); } }",
		s + "func f(x as S) { if ($x.n > 0 and $x.cb != null) { $x.cb(1); } }",
		s + "func f(x as S) { if ($x.cb == null) { return; } $x.cb(1); }",
		s + "func f(x as S) { if ($x.cb == null) { throw Error{kind: \"k\", message: \"m\"}; } $x.cb(1); }",
		s + "func fail() { throw Error{kind: \"k\", message: \"m\"}; }\nfunc f(x as S) { if ($x.cb == null) { fail(); } $x.cb(1); }",
		s + "func f(x as S) { if ($x.cb == null) { return; } else { $x.cb(1); } $x.cb(2); }",
		s + "func f(x as S) { if ($x.cb != null) { def g as func(int) init $x.cb; $g(1); } }",
		s + "func f(x as S) as bool { return $x.cb != null and isOk($x.cb); }\nfunc isOk(c as func(int)) as bool { return true; }",
		s + "func f(x as S) { if ($x.cb == null) { $x.cb = func(v as int) {}; } $x.cb(1); }",
		s + "func f(x as S) { if ($x.cb != null) { def y as S init $x; $y.cb(1); } }",
		s + "func f(xs as list of S) { for (def x in $xs) { if ($x.cb == null) { continue; } $x.cb(1); } }",
		s + "func f(x as S) { if ($x.cb != null) { def h as func init func() { $x.cb(1); }; $h(); } }",
		s + "func f(x as S) { try { if ($x.cb == null) { return; } $x.cb(1); } catch (e) { return; } }",
		s + "func f(x as S) { $x.cb(1); # the caller checks it # lint-disable: L125\n}",
		named + "func f(x as N) { $x.cb(1); }",
		"def struct R { cb as func(int) };\nfunc f(x as R) { $x.cb(1); }",
		"func f(cb as func(int)) { $cb(1); }",
		"func f() { def g as func(int) init func(x as int) {}; $g(1); }",
		"func f() { def g as func(int); $g = func(x as int) {}; $g(1); }",
		"def g as func(int) init func(x as int) {};\nfunc f() { $g(1); }",
		// A parameter named like the global hides it.
		named + "def g as func(int) init noop;\nfunc m(g as func(int)) { $g = null; }\nfunc f() { $g(1); }",
	}
	for _, src := range good {
		if diags := lintSrcResolved(t, src, only("L125"), lint.DefaultConfig()); len(diags) != 0 {
			t.Errorf("%q: got %v, want none", src, diags)
		}
	}
}

// L110 / L111 take null for a func-typed field, variable and parameter of a
// same-file function (M32.35), and still flag it for any other type and for a
// collection element.
func TestNullFuncBindingTypes(t *testing.T) {
	good := "def struct S { cb as func(int) init null, f as func init null };\n" +
		"func take(c as func(int)) {}\n" +
		"def s as S init S{cb: null, f: null};\n" +
		"$s.cb = null;\n" +
		"def g as func(int) init null;\n" +
		"$g = null;\n" +
		"take(null);\n"
	if diags := lintSrcResolved(t, good, only("L110", "L111"), lint.DefaultConfig()); len(diags) != 0 {
		t.Errorf("got %v, want none", diags)
	}
	bad := "def struct T { n as int };\n" +
		"func num(n as int) {}\n" +
		"def u as T init T{n: null};\n" +
		"$u.n = null;\n" +
		"def i as int init null;\n" +
		"num(null);\n" +
		"def fs as list of func init [null];\n"
	diags := lintSrcResolved(t, bad, only("L110", "L111"), lint.DefaultConfig())
	if len(diags) != 5 {
		t.Errorf("got %v, want 5 findings", diags)
	}
}
