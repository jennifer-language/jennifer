// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package heaplib

import (
	"bytes"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// run executes a program with io, task and heap installed and returns stdout.
func run(t *testing.T, src string) string {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v\noutput so far:\n%s", err, buf.String())
	}
	return buf.String()
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

const taskDecl = `
use io;
use heap;
def struct Job {
    priority as int,
    name as string
};
func priorityOf(j as Job) as int {
    return $j.priority;
}
`

// TestOrderAndTies: the smallest key leaves first, equal keys in push order;
// peek and size do not remove.
func TestOrderAndTies(t *testing.T) {
	got := run(t, taskDecl+`
def q as heap.Heap init heap.new(priorityOf);
heap.push($q, Job{priority: 3, name: "c"});
heap.push($q, Job{priority: 1, name: "a1"});
heap.push($q, Job{priority: 2, name: "b"});
heap.push($q, Job{priority: 1, name: "a2"});
heap.push($q, Job{priority: 1, name: "a3"});
def p as Job init heap.peek($q);
io.printf("peek %s size %d\n", $p.name, heap.size($q));
while (heap.size($q) > 0) {
    def j as Job init heap.pop($q);
    io.printf("%s ", $j.name);
}
io.printf("\n");
`)
	expect(t, got, "peek a1 size 5\na1 a2 a3 b c \n")
}

// TestManyElementsSorted: 2,000 pseudo-random keys come out sorted.
func TestManyElementsSorted(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
def q as heap.Heap init heap.new(id);
def x as int init 7;
for (def i in 0..2000) {
    $x = ($x * 1103515245 + 12345) % 65536;
    heap.push($q, $x);
}
def prev as int init -1;
def ok as bool init true;
while (heap.size($q) > 0) {
    def v as int init heap.pop($q);
    if ($v < $prev) {
        $ok = false;
    }
    $prev = $v;
}
io.printf("%t\n", $ok);
`)
	expect(t, got, "true\n")
}

// TestCopiesShareOneHeap: a copy of the handle, and tasks given it, all
// reach the same heap; == is identity.
func TestCopiesShareOneHeap(t *testing.T) {
	got := run(t, taskDecl+`
use task;
def q as heap.Heap init heap.new(priorityOf);
def same as heap.Heap init $q;
heap.push($same, Job{priority: 1, name: "x"});
def other as heap.Heap init heap.new(priorityOf);
io.printf("%d %t %t\n", heap.size($q), $q == $same, $q == $other);
def ts as list of task of null init [];
for (def i in 0..4) {
    $ts[] = spawn {
        for (def k in 0..500) {
            heap.push($q, Job{priority: $k, name: "w"});
        }
    };
}
for (def t in $ts) {
    task.wait($t);
}
io.printf("%d\n", heap.size($q));
`)
	expect(t, got, "1 true false\n2001\n")
}

// TestPushCopiesTheElement: changing the variable after a push does not
// change the element in the heap.
func TestPushCopiesTheElement(t *testing.T) {
	got := run(t, `
use io;
use heap;
func first(xs as list of int) as int {
    return $xs[0];
}
def q as heap.Heap init heap.new(first);
def xs as list of int init [1, 2];
heap.push($q, $xs);
$xs[] = 3;
def out as list of int init heap.pop($q);
io.printf("%d %d\n", len($out), len($xs));
`)
	expect(t, got, "2 3\n")
}

// TestKeyKinds: int and float keys mix and compare exactly; strings and bools
// order as lists.sortBy orders them.
func TestKeyKinds(t *testing.T) {
	got := run(t, `
use io;
use heap;
func idf(x as float) as float {
    return $x;
}
func ids(s as string) as string {
    return $s;
}
def f as heap.Heap init heap.new(idf);
for (def x in [2.5, -1.0, 2.0]) {
    heap.push($f, $x);
}
io.printf("%v ", heap.pop($f));
def s as heap.Heap init heap.new(ids);
for (def x in ["pear", "apple", "fig"]) {
    heap.push($s, $x);
}
io.printf("%s\n", heap.pop($s));
`)
	expect(t, got, "-1.0 apple\n")
}

// TestKeyFunctionMayUseTheHeap: the key runs before the lock is taken, so a
// key function that reads the same heap does not deadlock.
func TestKeyFunctionMayUseTheHeap(t *testing.T) {
	got := run(t, `
use io;
use heap;
func bySize(x as int) as int {
    return heap.size($q) * 100 + $x;
}
def q as heap.Heap init heap.new(bySize);
heap.push($q, 5);
heap.push($q, 1);
io.printf("%d\n", heap.pop($q));
`)
	expect(t, got, "5\n")
}

// TestErrors: each misuse is a catchable error of the expected kind.
func TestErrors(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
func wrap(x as int) as list of int {
    return [$x];
}
func boom(x as int) as int {
    throw Error{kind: "custom", message: "no key"};
}
func show(e as Error) {
    io.printf("%s: %s\n", $e.kind, $e.message);
}
def q as heap.Heap init heap.new(id);
try { heap.pop($q); } catch (e) { show($e); }
try { heap.peek($q); } catch (e) { show($e); }
def z as heap.Heap;
try { heap.size($z); } catch (e) { show($e); }
def w as heap.Heap init heap.new(wrap);
try { heap.push($w, 1); } catch (e) { show($e); }
def b as heap.Heap init heap.new(boom);
try { heap.push($b, 1); } catch (e) { show($e); }
io.printf("%d\n", heap.size($b));
`)
	want := "runtime: heap.pop: the heap is empty\n" +
		"runtime: heap.peek: the heap is empty\n" +
		"runtime: heap.size: the heap.Heap was not made by heap.new\n" +
		"runtime: heap.push: the key function must return int, float, string or bool, got list\n" +
		"custom: no key\n" +
		"0\n"
	expect(t, got, want)
}

// TestMixedKeyClasses: a heap whose keys are numbers refuses a string key;
// once emptied it takes any class again.
func TestMixedKeyClasses(t *testing.T) {
	got := run(t, `
use io;
use heap;
func key(x as int) {
    if ($x < 0) {
        return "text";
    }
    return $x;
}
def q as heap.Heap init heap.new(key);
heap.push($q, 1);
try { heap.push($q, -1); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
heap.pop($q);
heap.push($q, -1);
io.printf("%d\n", heap.size($q));
`)
	expect(t, got, "runtime: heap.push: a string key in a heap of number keys\n1\n")
}

// TestCap: a push past the element cap throws kind "limit".
func TestCap(t *testing.T) {
	saved := maxElements
	maxElements = 3
	defer func() { maxElements = saved }()
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
def q as heap.Heap init heap.new(id);
for (def i in 0..3) {
    heap.push($q, $i);
}
try { heap.push($q, 9); } catch (e) { io.printf("%s\n", $e.kind); }
io.printf("%d\n", heap.size($q));
`)
	expect(t, got, "limit\n3\n")
}

// TestNewArguments: heap.new takes exactly one func.
func TestNewArguments(t *testing.T) {
	if _, err := newFn(runtime.BuiltinCtx{}, nil); err == nil || !strings.Contains(err.Error(), "expects 1") {
		t.Errorf("no argument: %v", err)
	}
	if _, err := newFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "must be a func") {
		t.Errorf("int argument: %v", err)
	}
	if _, err := sizeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "must be a heap.Heap") {
		t.Errorf("size of an int: %v", err)
	}
}

// TestMaxOrder: order "max" takes the largest key first, for string keys
// too (which a negated key cannot do); equal keys still leave in push order.
// "min" and "" are heap.new.
func TestMaxOrder(t *testing.T) {
	got := run(t, taskDecl+`
func word(s as string) as string {
    return $s;
}
def q as heap.Heap init heap.newWith(priorityOf, heap.Options{order: "max"});
heap.push($q, Job{priority: 3, name: "c"});
heap.push($q, Job{priority: 5, name: "e1"});
heap.push($q, Job{priority: 1, name: "a"});
heap.push($q, Job{priority: 5, name: "e2"});
def p as Job init heap.peek($q);
io.printf("peek %s: ", $p.name);
while (heap.size($q) > 0) {
    def j as Job init heap.pop($q);
    io.printf("%s ", $j.name);
}
def w as heap.Heap init heap.newWith(word, heap.Options{order: "max"});
for (def s in ["fig", "pear", "apple"]) {
    heap.push($w, $s);
}
def top as string init heap.pop($w);
io.printf("| %s", $top);
for (def order in ["", "min"]) {
    def m as heap.Heap init heap.newWith(word, heap.Options{order: $order});
    for (def s in ["fig", "pear", "apple"]) {
        heap.push($m, $s);
    }
    def low as string init heap.pop($m);
    io.printf(" | %s", $low);
}
io.printf("\n");
`)
	expect(t, got, "peek e1: e1 e2 c a | pear | apple | apple\n")
}

// TestNewWithErrors: an unknown order, a missing func and a wrong options
// value are errors before any heap exists.
func TestNewWithErrors(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
try { heap.newWith(id, heap.Options{order: "desc"}); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
`)
	expect(t, got, "runtime: heap.newWith: order \"desc\" is not \"min\" or \"max\"\n")
	if _, err := newWithFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1), runtime.IntVal(2)}); err == nil || !strings.Contains(err.Error(), "must be a func") {
		t.Errorf("int key function: %v", err)
	}
}
