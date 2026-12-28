// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

const variadicFuncs = `use io; use lists; use meta; use task; use testing;
func sum(...xs as list of int) as int { def s as int init 0; for (def x in $xs) { $s = $s + $x; } return $s; }
func tag(name as string, ...vals as list of string) as string { $vals[] = "end"; return "{$name}{len($vals)}"; }
func grow(...rows as list of list of int) as int { $rows[0][] = 9; return len($rows[0]); }
func lens(...rows as list of list of int) as string { def o as string init ""; for (def r in $rows) { $o = $o + "{len($r)}"; } return $o; }
func maxOf[T ordered](first as T, ...rest as list of T) as T {
    def m as T init $first;
    for (def r in $rest) { if ($r > $m) { $m = $r; } }
    return $m;
}
func count[T](...xs as list of T) as int { return len($xs); }
def nums as list of int init [4, 5];
def names as list of string init ["a", "b"];
def grid as list of list of int init [[1], [2]];
`

func TestVariadicCalls(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"zero, one, many", `io.printf("%d %d %d", sum(), sum(1), sum(1, 2, 3));`, "0 1 6"},
		{"after a required parameter", `io.printf("%s %s", tag("n"), tag("n", "x", "y"));`, "n1 n3"},
		{"spread", `io.printf("%d %d %s", sum(...$nums), sum(...[]), tag("n", ...$names));`, "9 0 n3"},
		{"a write to a collected element stays inside", `func set(...rs as list of list of int) { $rs[0][0] = 9; $rs[1][0] = 9; } def g as list of int init [1]; set($g, $g); set(...[$g, $g]); set(...$grid); meta.call("set", $g, $g); def f as func init set; $f($g, $g); io.printf("%d %d", $g[0], $grid[0][0]);`, "1 1"},
		{"elements do not follow a later write", `func poke() as list of int { $nums[0] = 0; return $nums; } func firsts(...rs as list of list of int) as string { return "{$rs[0][0]}{$rs[1][0]}"; } io.printf("%s", firsts($nums, poke()));`, "40"},
		{"a spread list is copied", `tag("n", ...$names); grow(...$grid); io.printf("%d %d", len($names), len($grid[0]));`, "2 1"},
		{"collected elements are copied", `def g as list of int init [1]; io.printf("%d %d %d", grow($g), grow($g, $g), len($g));`, "2 2 1"},
		{"an element is taken when evaluated", `func bump() as list of int { $nums[] = 1; return $nums; } io.printf("%s", lens($nums, bump(), $nums));`, "233"},
		{"generic", `io.printf("%d %s %f %d", maxOf(3, 9, 4), maxOf("a", "b"), maxOf(1.5), maxOf(1, ...$nums));`, "9 b 1.5 5"},
		{"generic, bound by the elements", `io.printf("%d %d %d", count("a", "b"), count(...$nums), count[int]());`, "2 2 0"},
		{"a typed empty list binds in a spread", `def e as list of int; io.printf("%d", count(...$e));`, "0"},
		{"func value", `def f as func init sum; io.printf("%d %d", $f(1, 2), $f(...$nums));`, "3 9"},
		{"fixed signatures", `def f as func(int, int) as int init sum; def g as func() as int init sum; io.printf("%d %d", $f(1, 2), $g());`, "3 0"},
		{"variadic signature", `def f as func(...list of int) as int init sum; io.printf("%d %d %d", $f(), $f(1, 2), $f(...$nums));`, "0 3 9"},
		{"generic in a variadic signature", `def f as func(int, ...list of int) as int init maxOf; io.printf("%d", $f(1, 7));`, "7"},
		{"a library function in a variadic signature", `def f as func(string, ...list of string) as string init io.sprintf; io.printf("%s", $f("%s-%s", "a", "b"));`, "a-b"},
		{"library callbacks", `io.printf("%a %d", lists.map($nums, sum), lists.reduce($nums, sum, 1));`, "[4, 5] 10"},
		{"reduce keeps the source elements", `func first(...xs as list of list of int) as list of int { $xs[1][0] = 0; return $xs[0]; }
			lists.reduce($grid, first, [7]); io.printf("%d", $grid[0][0]);`, "1"},
		{"meta.call", `io.printf("%d %d", meta.call("sum", 1, 2, 3), meta.call("sum"));`, "6 0"},
		{"assertThrowsArgs", `func bad(...xs as list of int) { throw Error{kind: "x", message: "m"}; } testing.assertThrowsArgs("bad", [1, 2], "x"); testing.assertThrowsArgs("bad", [], "x");
			func gbad[T](...xs as list of T) { throw Error{kind: "x", message: "m"}; } testing.assertThrowsArgs("gbad", [1], "x"); io.printf("ok");`, "ok"},
		{"func literal", `def f as func init func(sep as string, ...p as list of string) as string { return "{len($p)}{$sep}"; }; io.printf("%s", $f("-", "a", "b"));`, "2-"},
		{"defer", `func show(...v as list of int) { io.printf("%a", $v); } func d() { defer show(1, 2); defer show(...$nums); } d();`, "[4, 5][1, 2]"},
		{"spawn", `def t as task of int init spawn { return sum(...$nums) + sum(1, 1); }; io.printf("%d", task.wait($t));`, "11"},
		{"a null callback", `func calls(...fs as list of func) as int { return len($fs); } io.printf("%d", calls(null, sum));`, "2"},
		{"range as a spread", `io.printf("%d", sum(...1..4));`, "6"},
	} {
		out, err := runAllLibs(t, variadicFuncs+c.src)
		if err != nil || out != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, out, err, c.want)
		}
	}
}

func TestVariadicErrors(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"wrong element", `def n as string init "x"; sum(1, 2, $n);`, `argument 3 to "sum" must be int, got string`},
		{"wrong element of a generic", `maxOf(1, 2, 3.5);`, `argument 3 to "maxOf" must be int (T is int from argument 1), got float`},
		{"wrong spread list", `sum(...$names);`, `argument 1 to "sum" must be list of int`},
		{"spread of a non-list", `sum(...1);`, `argument 1 to "sum" must be list of int, got int`},
		{"too few", `tag();`, `function "tag" takes at least 1 argument(s), got 0`},
		{"spread after a collected argument", `sum(1, ...$nums);`, `function "sum" takes the spread list as argument 1, got it as argument 2`},
		{"spread in place of a required one", `tag(...$names);`, `takes the spread list as argument 2, got it as argument 1`},
		{"spread into a fixed function", `func one(a as int) { } one(...$nums);`, `function "one" has no variadic parameter to spread a list into`},
		{"spread into a library function", `io.printf(...$names);`, `library function "io.printf" takes no spread argument`},
		{"spread into a library func value", `def f as func init io.sprintf; $f(...$names);`, `takes no spread argument`},
		{"spread through a fixed signature", `def f as func(int, int) as int init sum; $f(...$nums);`, `has no variadic parameter`},
		{"wrong element through a signature", `def f as func(...list of int) as int init sum; $f("a");`, `argument 1 to a func(...list of int) as int value must be int, got string`},
		{"fixed function, variadic signature", `func one(a as int) as int { return 1; } def f as func(...list of int) as int init one;`, `cannot initialize`},
		{"variadic function, other signature", `def f as func(string) as int init sum;`, `with value of type func sum(...list of int) as int`},
		{"signature with too few parameters", `def f as func() as string init tag;`, `cannot initialize`},
		{"variadic function with a required one, variadic signature", `def f as func(...list of string) as string init tag;`, `cannot initialize`},
		{"nothing binds", `count();`, `name it, as in count[int](...)`},
		{"meta.call element", `meta.call("sum", 1, "a");`, `argument 2 to "sum" must be int, got string`},
		{"assertThrowsArgs element", `testing.assertThrowsArgs("sum", ["a"], "x");`, `argument 1 to "sum" must be int`},
		{"no spread in a pattern", `def enum E { A { n as int }, B }; def e as E init E.B; match ($e) { when A(...a) { } when B { } }`, `exactly one payload name`},
	} {
		_, err := runAllLibs(t, variadicFuncs+c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

func TestVariadicAcrossModules(t *testing.T) {
	files := map[string]string{
		"m.j": `export def struct P { x as int };
			export func total(base as int, ...ps as list of P) as int { def s as int init $base; for (def p in $ps) { $s = $s + $p.x; } return $s; }
			export func clear(...ps as list of P) { $ps[0].x = 0; }
			export func maxOf[T ordered](first as T, ...rest as list of T) as T { def m as T init $first; for (def r in $rest) { if ($r > $m) { $m = $r; } } return $m; }
			export func count[T](...xs as list of T) as int { return len($xs); }
			export func apply(f as func(...list of int) as int) as int { return $f(1, 2, 3) + $f(...[4, 5]) + $f(); }`,
		"main.j": `use io;
			import "./m.j" as m;
			def struct P { x as int };
			func sum(...xs as list of int) as int { def s as int init 0; for (def x in $xs) { $s = $s + $x; } return $s; }
			def ps as list of m.P init [m.P{x: 7}];
			io.printf("%d %d %d;", m.total(1), m.total(1, m.P{x: 2}, m.P{x: 3}), m.total(1, ...$ps));
			m.clear(...$ps); m.clear($ps[0]);
			io.printf("%d;", $ps[0].x);
			io.printf("%d %s;", m.maxOf(3, 9), m.maxOf("a", ...["b"]));
			io.printf("%d;", m.apply(sum));
			def none as list of int;
			def f as func init m.count;
			io.printf("%d %d;", $f(1, 2), $f(...$none));
			try { m.total(1, P{x: 1}); } catch (e) { io.printf("%s;", $e.message); }
			try { m.total(1, m.P{x: 1}, 2); } catch (e) { io.printf("%s;", $e.message); }
			try { m.total(...$ps); } catch (e) { io.printf("%s", $e.message); }`,
	}
	want := `1 6 8;7;9 b;15;2 0;argument 2 to m.total: struct "P" is not m.P (a consumer-defined struct cannot impersonate a module struct);` +
		`argument 3 to "total" must be m.P, got int;function "total" takes the spread list as argument 2, got it as argument 1`
	if out := runModuleMainAll(t, files); out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
}

// The list a call collects nests one level more than its arguments and counts
// toward the memory a recursion may hold, like any argument.
func TestVariadicLimits(t *testing.T) {
	for _, src := range []string{
		`func deep[T](n as int, ...xs as list of T) as int { return deep($n + 1, ...$xs); } deep(0, 1);`,
		`func deep(n as int, ...xs as list of string) as int { return deep($n + 1, $xs[0]); } deep(0, "a");`,
	} {
		_, err := runAllLibs(t, src)
		if err == nil || !strings.Contains(err.Error(), "call stack too deep") {
			t.Errorf("%s: %v", src, err)
		}
	}
}
