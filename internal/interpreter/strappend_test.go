// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf8"
)

const strAppendDecls = `
use io;
use task;
def struct Rec { a as string, b as string };
def x as string; def y as string; def z as string;
def xs as list of string init ["", ""];
def m as map of string to string init {"k": "", "l": ""};
def r as Rec init Rec{a: "", b: ""};
def snaps as list of string init [];
func grow(p as string, q as string) as string { $p = $p + $q; $p = "{$p}{$q}"; return $p; }
func bump(q as string) as string { $x = $x + $q; return $q; }
func fail(q as string) as string { throw Error{kind: "t", message: $q}; }
func lazy(p as string) as func { return func(q as string) as string { def c as string init $p; $c = $c + $q; return $c; }; }
`

// TestStringAppendMatchesModel runs random programs that append to strings
// held by variables, elements, fields, map values, parameters, closures and
// tasks, share them between those places and cut prefixes, and compares every
// string with one computed by plain Go concatenation.
func TestStringAppendMatchesModel(t *testing.T) {
	for seed := int64(1); seed <= 60; seed++ {
		rng := rand.New(rand.NewSource(seed))
		places := []string{"$x", "$y", "$z", "$xs[0]", "$xs[1]", `$m["k"]`, `$m["l"]`, "$r.a", "$r.b"}
		model := map[string]string{}
		var snaps []string
		var src strings.Builder
		src.WriteString(strAppendDecls)
		lit := func() string {
			return []string{"a", "é", "<td>", "😀 ", strings.Repeat("0123456789", 7), strings.Repeat("ü", 150)}[rng.Intn(6)]
		}
		emit := func(format string, args ...any) { fmt.Fprintf(&src, format+"\n", args...) }
		for _, p := range places {
			model[p] = strings.Repeat("start ", 60)
			emit("%s = %q;", p, model[p])
		}
		for step := 0; step < 250; step++ {
			p, q, l := places[rng.Intn(len(places))], places[rng.Intn(len(places))], lit()
			old, other := model[p], model[q]
			if len(old)+len(other) > 6000 {
				n := min(rng.Intn(300), utf8.RuneCountInString(old))
				emit("%s = %s[0..%d];", p, p, n)
				model[p] = string([]rune(old)[:n])
				continue
			}
			switch rng.Intn(16) {
			case 0, 1:
				emit("%s = %s + %q;", p, p, l)
				model[p] = old + l
			case 2, 3:
				emit(`%s = "{%s}%s{%s}|{7}";`, p, p, l, q)
				model[p] = old + l + other + "|7"
			case 4:
				emit("%s = %s + %s + %q + %s;", p, p, q, l, p)
				model[p] = old + other + l + old
			case 5:
				emit("%s = %s;", p, q)
				model[p] = other
			case 6:
				emit("%s = %s + %q;", p, q, l)
				model[p] = other + l
			case 7:
				emit("%s = grow(%s, %q);", p, q, l)
				model[p] = other + l + l
			case 8:
				// bump changes $x after the left side was read.
				emit("%s = %s + bump(%q) + %s;", p, p, l, "$x")
				model["$x"] += l
				model[p] = old + l + model["$x"]
			case 9:
				emit("try { %s = %s + %q + fail(%q); } catch (e) { %s = %s + $e.message; }", p, p, l, l, p, p)
				model[p] = old + l
			case 10:
				emit("$snaps[] = %s;", p)
				snaps = append(snaps, old)
			case 11:
				n := utf8.RuneCountInString(old)
				lo := rng.Intn(n + 1)
				hi := lo + rng.Intn(n-lo+1)
				emit("$snaps[] = %s[%d..%d];", p, lo, hi)
				snaps = append(snaps, string([]rune(old)[lo:hi]))
			case 12:
				emit("if (true) { def f as func init lazy(%s); %s = $f(%q) + $f(%q); }", q, p, l, "!")
				model[p] = other + l + other + "!"
			case 13:
				emit("if (true) { def c as string init %s; def t as task of string init spawn { def d as string init $c; $d = $d + %q; return $d; }; $c = $c + \"!\"; %s = task.wait($t) + $c; }", q, l, p)
				model[p] = other + l + other + "!"
			case 14:
				emit("for (def k in 0..5) { %s = %s + \"{$k}\"; }", p, p)
				model[p] = old + "01234"
			case 15:
				emit("$snaps[] = \"{%s == %s + \"\"} {len(%s)}\";", p, p, p)
				snaps = append(snaps, fmt.Sprintf("true %d", utf8.RuneCountInString(old)))
			}
		}
		// Print every string with its rune count, one per line.
		var want strings.Builder
		show := func(expr, text string) {
			emit(`io.printf("%%d %%s\n", len(%s), %s);`, expr, expr)
			fmt.Fprintf(&want, "%d %s\n", utf8.RuneCountInString(text), text)
		}
		for _, p := range places {
			show(p, model[p])
		}
		for k, text := range snaps {
			show(fmt.Sprintf("$snaps[%d]", k), text)
		}
		out, err := runAllLibs(t, src.String())
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		got, lines := strings.Split(out, "\n"), strings.Split(want.String(), "\n")
		if len(got) != len(lines) {
			t.Fatalf("seed %d: %d lines, want %d", seed, len(got), len(lines))
		}
		for k := range lines {
			if got[k] != lines[k] {
				t.Fatalf("seed %d: string %d is %.60q... (%d bytes), want %.60q... (%d bytes)", seed, k, got[k], len(got[k]), lines[k], len(lines[k]))
			}
		}
	}
}

// An accumulation loop allocates a small multiple of its result, whatever holds
// the string: the allocation budget would stop one that copies at each step.
func TestStringAppendIsLinear(t *testing.T) {
	for _, body := range []string{
		`$s = $s + "x";`,
		`$s = "{$s}x";`,
		`$s = $s + "{$k % 10}";`,
		`$s = "{$s}{$k % 10}";`,
		`$r.a = $r.a + "x";`,
		`$r.a = "{$r.a}x";`,
		`$l[0] = $l[0] + "x";`,
		`$m["k"] = $m["k"] + "x";`,
		`try { $s = $s + "x"; } catch (e) { }`,
	} {
		out, err := runAllLibs(t, `
			use io; use task;
			def struct Rec { a as string };
			def t as task of int init spawn {
				def s as string; def r as Rec init Rec{a: ""};
				def l as list of string init [""]; def m as map of string to string init {"k": ""};
				task.setAllocBudget(20000000);
				for (def k in 0..100000) { `+body+` }
				return len($s) + len($r.a) + len($l[0]) + len($m["k"]);
			};
			io.printf("%d", task.wait($t));`)
		if err != nil || out != "100000" {
			t.Errorf("%s: %q, %v", body, out, err)
		}
	}
	// What the string really takes is counted.
	_, err := runAllLibs(t, `
		use task;
		def t as task of int init spawn {
			task.setAllocBudget(100000);
			def s as string;
			while (true) { $s = $s + "x"; }
			return 0;
		};
		task.wait($t);`)
	if err == nil || !strings.Contains(err.Error(), "task allocation budget exceeded") {
		t.Errorf("endless append: %v", err)
	}
}
