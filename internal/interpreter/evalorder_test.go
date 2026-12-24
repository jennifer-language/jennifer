// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// A value is what its expression had when it was evaluated, even when an
// expression evaluated after it (or a deferred call) changes the global it read
// in place.
func TestValueFixedAtEvaluation(t *testing.T) {
	out, err := run(t, `use io;
def buf as list of int init [1, 2, 3];
func clear() { $buf[0] = 0; return 0; }
func take() { defer clear(); return $buf; }
io.printf("defer %v\n", take());

def xs as list of int init [1, 2, 3];
func bump() { $xs[0] = 99; return [1, 2, 3]; }
io.printf("binary %v\n", $xs == bump());

def g as list of list of int init [[1, 2], [3]];
func f() { $g[0][0] = 77; return 1; }
$g[f()] = $g[0];
io.printf("assign %v\n", $g);

def m as list of int init [5, 6];
func mut() { $m[0] = 0; return 1; }
match ($m) {
    when [9, mut()] { io.printf("match no\n"); }
    when [5, 6] { io.printf("match ok\n"); }
    else { io.printf("match changed\n"); }
}

def h as list of int init [1, 2, 3];
func grow() { $h[0] = 42; return 0; }
io.printf("index %v\n", $h[grow()]);

def s as list of int init [1, 2, 3];
func chg() { $s[1] = 50; return 2; }
io.printf("slice %v\n", $s[0..chg()]);

def c as list of int init [1, 2, 3];
func get() { return $c; }
func mutC() { $c[0] = 99; return 0; }
func show(ys as list of int, n as int) { return $ys[0]; }
io.printf("call %v\n", show(get(), mutC()));
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"defer [1, 2, 3]", "binary true", "assign [[77, 2], [1, 2]]", "match ok",
		"index 1", "slice [1, 2]", "call 1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// A write over the allocation budget changes nothing: the budget is charged
// before the root's backing is changed in place.
func TestBudgetChargedBeforeWrite(t *testing.T) {
	src := `use io;
use task;
def struct Box { items as list of list of int };
func main() {
    def big as list of int init 0..40000;
    def b as Box init Box{items: []};
    def xs as list of list of int init [];
    def m as map of string to list of int init {};
    task.setAllocBudget(1024 * 1024);
    try { $b.items[] = $big; } catch (e) { io.printf("nested %s %d\n", $e.kind, len($b.items)); }
    try { $xs[] = $big; } catch (e) { io.printf("root %s %d\n", $e.kind, len($xs)); }
    try { $m["k"] = $big; } catch (e) { io.printf("map %s %d\n", $e.kind, len($m)); }
}
main();`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"nested limit 0", "root limit 0", "map limit 0"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("missing %q in:\n%s", want, buf.String())
		}
	}
}

// A for-each over a collection that records no element type (a literal, a
// function's result) gives the variable the type of the element it holds, and
// a catch variable bound to a thrown non-Error value the type of that value:
// both can be assigned a value of that type, and only that.
func TestUntypedLoopAndCatchVariables(t *testing.T) {
	out, err := run(t, `use io;
func lit() { return [1, 2, 3]; }
def s as int init 0;
for (def x in [1, 2, 3]) { $x = $x + 1; $s = $s + $x; }
for (def y in lit()) { $y = $y * 2; $s = $s + $y; }
io.printf("sum %d\n", $s);
try { throw 5; } catch (e) { $e = $e + 1; io.printf("caught %d\n", $e); }
try {
    for (def z in [1]) { $z = "text"; }
} catch (e) { io.printf("mismatch %s\n", $e.message); }
`)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sum 21", "caught 6", `mismatch cannot assign string to int variable "z"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// The for-each and spawn snapshots are deep copies, charged to the task's
// allocation budget like any other copy. A for-each whose body writes neither
// its source nor its variable iterates in place: no snapshot, no charge.
func TestBudgetChargesSnapshots(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"for-each":           {`for (def k in 0..200) { for (def r in $rows) { $c = $c + 1; $rows[0] = [0]; break; } }`, "limit"},
		"read-only for-each": {`for (def k in 0..200) { for (def r in $rows) { $c = $c + 1; break; } }`, "none"},
		"spawn":              {`for (def k in 0..200) { def t as task of int init spawn { return len($rows); }; task.wait($t); }`, "limit"},
	} {
		body := c.body
		src := `use io;
use task;
func main() {
    def rows as list of list of int init [];
    for (def i in 0..2000) { $rows[] = [1, 2, 3, 4, 5]; }
    def c as int init 0;
    task.setAllocBudget(1024 * 1024);
    try { ` + body + ` io.printf("none\n"); } catch (e) { io.printf("%s\n", $e.kind); }
}
main();`
		prog, err := parser.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		in := interpreter.New()
		var buf bytes.Buffer
		in.Out = &buf
		iolib.Install(in)
		tasklib.Install(in)
		if err := in.Run(prog); err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(buf.String()) != c.want {
			t.Errorf("%s: got %q, want %s", name, buf.String(), c.want)
		}
	}
}

// An index that writes another global does not make the indexed global a
// copy (a 100k list copied per access was quadratic); one that writes the
// indexed global still reads the value from before it ran.
func TestIndexSnapshotOnlyForTheWrittenGlobal(t *testing.T) {
	out, err := run(t, `use io;
def xs as list of int init 0..100000;
def calls as int init 0;
def ys as list of int init [1, 2, 3];
func idx(k as int) { $calls = $calls + 1; return $k; }
func grow(k as int) { $ys[0] = 100; return $k; }
def s as int init 0;
for (def k in 0..20000) { $s = $s + $xs[idx($k)]; }
io.printf("%d %d %d\n", $s, $calls, $ys[grow(0)]);`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "199990000 20000 1" {
		t.Errorf("got %q", out)
	}
}

// A map literal's compound key keeps the value it had before its value
// expression ran.
func TestMapLiteralKeyFixedBeforeValue(t *testing.T) {
	out, err := run(t, `use io;
def g as list of int init [1, 2];
func mut() { $g[0] = 99; return 5; }
def m as map of list of int to int init {$g: mut()};
io.printf("%a", $m);
`)
	if err != nil {
		t.Fatal(err)
	}
	if out != "{[1, 2]: 5}" {
		t.Errorf("got %q", out)
	}
}
