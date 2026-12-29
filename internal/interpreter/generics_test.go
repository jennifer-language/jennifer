// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

const genericFuncs = `use io; use lists; use task;
func maxOf[T ordered](a as T, b as T) as T {
    if ($a > $b) { return $a; }
    return $b;
}
func quicksort[T ordered](xs as list of T) as list of T {
    if (len($xs) < 2) { return $xs; }
    def pivot as T init $xs[0];
    def lo as list of T;
    def hi as list of T;
    for (def k in 1..len($xs)) {
        if ($xs[$k] < $pivot) { $lo[] = $xs[$k]; } else { $hi[] = $xs[$k]; }
    }
    def out as list of T init quicksort($lo);
    $out[] = $pivot;
    for (def h in quicksort($hi)) { $out[] = $h; }
    return $out;
}
func mapped[T, U](xs as list of T, f as func(T) as U) as list of U {
    def out as list of U;
    for (def x in $xs) { $out[] = $f($x); }
    return $out;
}
func same[T](x as T) as T { return $x; }
func total[T number](xs as list of T, zero as T) as T {
    def s as T init $zero;
    for (def x in $xs) { $s = $s + $x; }
    return $s;
}
func size[K, V](m as map of K to V) as int { return len($m); }
func untyped() { return [1, 2]; }
func label(n as int) as string { return "n{$n}"; }
`

func TestGenericCalls(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"each call binds on its own", `io.printf("%d %s %f", maxOf(1, 2), maxOf("a", "b"), maxOf(1.5, 0.5));`, "2 b 1.5"},
		{"list elements", `io.printf("%a %a", quicksort([3, 1, 2]), quicksort(["b", "a"]));`, "[1, 2, 3] [a, b]"},
		{"named for an empty literal", `io.printf("%a", quicksort[int]([]));`, "[]"},
		{"a typed empty list binds", `def e as list of int; io.printf("%a", quicksort($e));`, "[]"},
		{"result over T", `def gs as list of string init quicksort(["b", "a"]); io.printf("%s", $gs[0]);`, "a"},
		{"two parameters, from a function's result", `def gs as list of string init mapped([1, 2], label); io.printf("%a", $gs);`, "[n1, n2]"},
		{"a generic function as argument", `io.printf("%a", mapped([1, 2], same));`, "[1, 2]"},
		{"a func literal as argument", `io.printf("%a", mapped(["a"], func(s as string) as int { return len($s); }));`, "[1]"},
		{"a list as T", `def gs as list of int init same([1, 2]); $gs[] = 3; io.printf("%a", $gs);`, "[1, 2, 3]"},
		{"nested literals", `io.printf("%a", same([[], [1]]));`, "[[], [1]]"},
		{"map keys and values", `io.printf("%d", size({"a": 1}));`, "1"},
		{"number", `io.printf("%d %f", total([1, 2], 0), total([0.5], 1.0));`, "3 1.5"},
		{"bound to a func", `def gh as func(int) as string init same(label); io.printf("%s", $gh(1));`, "n1"},
		{"bound to null", `if (same(null) == null) { io.printf("null"); }`, "null"},
		{"struct", `def struct P { x as int }; def p as P init same(P{x: 4}); io.printf("%d", $p.x);`, "4"},
		{"enum", `def enum E { A, B { n as int } }; def e as E init same(E.B{n: 1}); match ($e) { when A { } when B(b) { io.printf("%d", $b.n); } }`, "1"},
		{"task named", `def t as task of int init same[task of int](spawn { return 5; }); io.printf("%d", task.wait($t));`, "5"},
		{"plain func value binds per call", `def gh as func init same; io.printf("%d%s", $gh(1), $gh("a"));`, "1a"},
		{"typed func value", `def gh as func(int) as int init same; io.printf("%d", $gh(1));`, "1"},
		{"library callback", `io.printf("%a", lists.map([1, 2], same));`, "[1, 2]"},
		{"defer", `func d() { defer io.printf("%d", maxOf(1, 2)); io.printf("a"); } d();`, "a2"},
		{"spawn", `def t as task of list of int init spawn { return quicksort([2, 1]); }; io.printf("%a", task.wait($t));`, "[1, 2]"},
		{"closure over T", `func adder[T number](n as T) as func(T) as T { return func(x as T) as T { return $x + $n; }; }
			def ga as func(int) as int init adder(1); def gb as func(float) as float init adder(0.5); io.printf("%d %f", $ga(2), $gb(1.0));`, "3 1.5"},
		{"spawn inside a generic", `func later[T](x as T) as T { def t as task of T init spawn { def y as T init $x; return $y; }; return task.wait($t); }
			io.printf("%d%s", later(1), later("b"));`, "1b"},
		{"map keyed by T", `func count[T](xs as list of T) as map of T to int { def m as map of T to int; for (def x in $xs) { $m[$x] = 1; } return $m; }
			io.printf("%d", len(count(["a", "b", "a"])));`, "2"},
		{"equality needs no constraint", `func has[T](xs as list of T, x as T) as bool { for (def y in $xs) { if ($y == $x) { return true; } } return false; }
			if (has([[1], [2]], [2])) { io.printf("yes"); }`, "yes"},
		{"names type arguments inside a generic", `func none[T ordered](x as T) as list of T { return quicksort[T]([]); } io.printf("%d", len(none(1)));`, "0"},
		{"value semantics", `func grow[T](xs as list of T, x as T) as list of T { $xs[] = $x; return $xs; }
			def ga as list of int init [1]; def gb as list of int init grow($ga, 2); io.printf("%d %d", len($ga), len($gb));`, "1 2"},
		{"an ever larger T", `func deep[T](n as int, x as T) as int { if ($n == 0) { return 0; } return deep($n - 1, [$x]); } io.printf("%d", deep(300, 1));`, "0"},
	} {
		out, err := runAllLibs(t, genericFuncs+c.src)
		if err != nil || out != c.want {
			t.Errorf("%s: %q, %v, want %q", c.name, out, err, c.want)
		}
	}
}

func TestGenericCallErrors(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"mismatch names the binding", `def gx as float init 2.0; maxOf(1, $gx);`, `argument 2 to "maxOf" must be int (T is int from argument 1), got float`},
		{"no promotion", `maxOf(1.5, 2);`, `must be float (T is float from argument 1), got int`},
		{"mixed list", `quicksort([1, "a"]);`, `argument 1 to "quicksort" must be list of int, got list`},
		{"nothing binds", `quicksort([]);`, `name it, as in quicksort[int](...)`},
		{"an untyped callback leaves U open", `mapped([1], func(n as int) { return $n; });`, `type parameter "U" of "mapped" a type: name it, as in mapped[int, int](...)`},
		{"constraint at run time", `def gb as func init same; total([$gb], $gb);`, "type parameter \"T\" of \"total\" is `number` (int or float), got func"},
		{"through a func value", `def gh as func init quicksort; $gh([]);`, `the arguments do not give type parameter "T" of "quicksort" a type`},
		{"func signature it cannot fit", `def gh as func(string, string) as string init same;`, `cannot initialize`},
		{"func signature its constraint refuses", `def gh as func(bool, bool) as bool init maxOf;`, `cannot initialize`},
		{"func signature that leaves T open", `func make[T]() as list of T { return []; } def gh as func() as list of int init make;`, `cannot initialize`},
		{"arity", `maxOf(1);`, `function "maxOf" takes 2 argument(s), got 1`},
		{"named type against an untyped argument", `quicksort[string](untyped());`, `argument 1 to "quicksort" must be list of string`},
		{"result", `func bad[T](x as T) as T { return 1; } bad("a");`, `function "bad" must return string, got int`},
	} {
		_, err := runAllLibs(t, genericFuncs+c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// What the body does with a T must follow from its constraint, and a call names
// type arguments only where they are needed. Both fail before the first
// statement runs, in code that never runs too.
func TestGenericLoadErrors(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"compare", `func f[T](a as T, b as T) as bool { return $a < $b; }`, "`<` on a value of type parameter \"T\" needs the constraint `ordered`"},
		{"add", `func f[T ordered](a as T) as T { return $a + $a; }`, "needs the constraint `number`"},
		{"negate", `func f[T](a as T) as T { return -$a; }`, "needs the constraint `number`"},
		{"element", `func f[T](xs as list of T) as bool { return $xs[0] < $xs[1]; }`, "needs the constraint `ordered`"},
		{"loop variable", `func f[T](xs as list of T) { for (def x in $xs) { def y as T init $x + $x; } }`, "needs the constraint `number`"},
		{"in a literal", `func f[T](a as T) { def g as func(T) as T init func(x as T) as T { return $x * $x; }; }`, "needs the constraint `number`"},
		{"in a spawn", `func f[T](a as T) { spawn { return $a - $a; }; }`, "needs the constraint `number`"},
		{"bits", `func f[T number](a as T) as int { return $a & 1; }`, "`&` does not apply"},
		{"len", `func f[T](a as T) as int { return len($a); }`, "take a `list of T`"},
		{"index", `func f[T](a as T) { def b as int init $a[0]; }`, "cannot index"},
		{"slice", `func f[T](a as T) { def b as T init $a[0..1]; }`, "cannot slice"},
		{"iterate", `func f[T](a as T) { for (def x in $a) { } }`, "cannot iterate"},
		{"append", `func f[T](a as T) { $a[] = 1; }`, "cannot append"},
		{"field", `func f[T](a as T) { def b as int init $a.x; }`, `has no field "x"`},
		{"condition", `func f[T](a as T) { while ($a) { } }`, "a condition must be bool"},
		{"call", `func f[T](a as T) { $a(1); }`, "cannot call"},
		{"weaker caller", `func f[T](a as T) as T { return maxOf($a, $a); }`, "which lacks that constraint"},
		{"constraint of a known type", `maxOf(true, false);`, "got bool"},
		{"redundant type argument", `quicksort[int]([1]);`, "the arguments already give the type(s) of \"quicksort\""},
		{"redundant, typed variable", `def e as list of int; quicksort[int]($e);`, "the arguments already give"},
		{"count", `quicksort[int, int]([]);`, "has 1 type parameter(s), but the call names 2"},
		{"not generic", `label[int](1);`, `function "label" has no type parameters`},
		{"library", `lists.sort[int]([1]);`, `library function "lists.sort" has no type parameters`},
		{"named like a struct", `def struct T { x as int }; func f[T](a as T) { }`, "has the name of a type"},
		{"named like Error", `func f[Error](a as Error) { }`, "has the name of a type"},
		{"unknown type argument", `func none[T]() as list of T { return []; } none[Nope]();`, `"Nope"`},
		{"optional T", `func f[T](a as T, o? as T) { }`, "optional"},
	} {
		out, err := runAllLibs(t, genericFuncs+`io.printf("ran"); `+c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) || out != "" {
			t.Errorf("%s: %q, %v, want %q", c.name, out, err, c.want)
		}
	}
	// Allowed: number has the ordering operators, and a stronger caller.
	if out, err := runAllLibs(t, genericFuncs+`func f[N number](a as N) as N { return maxOf($a, -$a); } io.printf("%d", f(-3));`); err != nil || out != "3" {
		t.Errorf("number implies ordered: %q, %v", out, err)
	}
}

// Across a module boundary T is the caller's type, which the module cannot
// name; the value keeps its identity on the way through.
func TestGenericAcrossModules(t *testing.T) {
	out := runModuleMainAll(t, map[string]string{
		"m.j": `export def struct Pair { n as int };
			export func firstOf[T](xs as list of T) as T { def x as T init $xs[0]; return $x; }
			export func maxOf[T ordered](a as T, b as T) as T { if ($a > $b) { return $a; } return $b; }
			export func pairOf[T](x as T, n as int) as Pair { return Pair{n: $n}; }
			export func each[T](xs as list of T, f as func(T) as bool) as int {
				def n as int init 0;
				for (def x in $xs) { if ($f($x)) { $n = $n + 1; } }
				return $n;
			}`,
		"main.j": `use io;
			import "./m.j" as m;
			def struct Item { name as string };
			def struct Pair { n as int };
			def item as Item init m.firstOf([Item{name: "a"}]);
			def own as Pair init m.firstOf([Pair{n: 1}]);
			def theirs as m.Pair init m.firstOf([m.Pair{n: 2}]);
			def made as m.Pair init m.pairOf($item, 3);
			io.printf("%s %d %d %d;", $item.name, $own.n, $theirs.n, $made.n);
			io.printf("%d;", len(m.firstOf[list of Item]([[]])));
			io.printf("%d;", m.each([Item{name: "a"}, Item{name: "b"}], func(i as Item) as bool { return $i.name == "b"; }));
			def f as func init m.maxOf;
			io.printf("%d %s;", $f(1, 2), $f("a", "b"));
			try { m.maxOf(m.firstOf([1]), m.firstOf(["a"])); } catch (e) { io.printf("%s", $e.message); }`,
	})
	want := `a 1 2 3;0;1;2 b;argument 2 to "m.maxOf" must be int (T is int from argument 1), got string`
	if out != want {
		t.Errorf("got  %q\nwant %q", out, want)
	}
}

// Tasks that call one generic function at once build and share its instances
// (run with -race in CI).
func TestGenericConcurrentInstances(t *testing.T) {
	out, err := runAllLibs(t, genericFuncs+`
def ts as list of task of int;
for (def k in 0..16) {
    $ts[] = spawn {
        def n as int init 0;
        for (def r in 0..20) {
            $n = $n + quicksort([3, 1, 2])[0] + len(quicksort(["b", "a"])) + len(quicksort([0.5]));
        }
        return $n;
    };
}
def sum as int init 0;
for (def t in $ts) { $sum = $sum + task.wait($t); }
io.printf("%d", $sum);`)
	if err != nil || out != "1280" {
		t.Errorf("%q, %v", out, err)
	}
}

// A breakpoint in a generic function stops in each of its instances, and the
// stop shows the values of that call.
func TestDebugGenericBreakpoint(t *testing.T) {
	src := `use io;
func twice[T number](x as T) as T {
    def y as T init $x + $x;
    return $y;
}
io.printf("%d %f\n", twice(2), twice(1.5));
io.printf("%d\n", twice(3));
`
	var got []string
	out, err := debugRun(t, src, func(d *interpreter.Debugger) {
		mustBreak(t, d, 4, "")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		v, perr := st.Eval(0, "$y")
		if perr != nil {
			v = perr.Error()
		}
		got = append(got, where(st)+"="+v)
		return interpreter.ResumeContinue
	})
	if err != nil || out != "4 3.0\n6\n" {
		t.Errorf("%q, %v", out, err)
	}
	if want := "twice:4=4 twice:4=3.0 twice:4=6"; strings.Join(got, " ") != want {
		t.Errorf("stops %q, want %q", got, want)
	}
}

// An instance remembered for some argument types is taken for those only:
// other types, another arity and a mismatch are looked at again.
func TestGenericInstanceMemo(t *testing.T) {
	const decls = `
		use io; use convert;
		def struct P { x as int };
		def enum E { A, B { n as int } };
		func same[T](a as T, b as T) as string { return convert.typeOf([$a, $b]) + "{$a}{$b}"; }
		func rest[T](...xs as list of T) as int { return len($xs); }
		func top[T ordered](a as T) as T { return $a; }
		func keep[T](xs as list of T) as list of T { $xs[] = $xs[0]; return $xs; }
		def ints as list of int init [1]; def strs as list of string init ["a"];
		def m as map of string to int init {"k": 1};
	`
	out, err := runAllLibs(t, decls+`
		for (def round in 0..3) {
			io.printf("%s;%s;%s;", same(1, 2), same("a", "b"), same(1.5, 2.5));
			io.printf("%s;%s;%s;", same($ints, [2]), same($strs, []), same($m, {"z": 2}));
			io.printf("%s;%s;", same(P{x: 1}, P{x: 2}), same(E.A, E.B{n: 1}));
			io.printf("%v;%v;%v;", rest(1), rest(1, 2), rest("a", "b", "c"));
			io.printf("%v;%v;%v\n", keep($ints), keep($strs), $ints);
		}`)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || lines[0] != lines[1] || lines[1] != lines[2] ||
		!strings.Contains(lines[0], `;1;2;3;[1, 1];["a", "a"];[1]`) {
		t.Errorf("got\n%s", out)
	}
	for _, c := range [][2]string{
		{`same(1, 2); same(1, "x");`, `argument 2 to "same" must be int (T is int from argument 1), got string`},
		{`same($ints, $ints); same($ints, $strs);`, `argument 2 to "same" must be list of int`},
		{`top(1); top(true);`, "ordered"},
	} {
		if _, err := runAllLibs(t, decls+c[0]); err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: %v, want %q", c[0], err, c[1])
		}
	}
}
