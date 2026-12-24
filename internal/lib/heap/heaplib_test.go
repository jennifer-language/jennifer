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

const jobDecl = `
use io;
use heap;
def struct Job {
    priority as int,
    name as string
};
func priorityOf(j as Job) as int {
    return $j.priority;
}
func drain(q as heap.Heap) {
    while (heap.size($q) > 0) {
        def j as Job init heap.peek($q);
        io.printf("%s ", $j.name);
        $q = heap.pop($q);
    }
    io.printf("\n");
}
`

// TestOrderAndTies: the smallest key leaves first, equal keys in push order;
// peek and size do not remove.
func TestOrderAndTies(t *testing.T) {
	got := run(t, jobDecl+`
def q as heap.Heap init heap.new(priorityOf);
$q = heap.push($q, Job{priority: 3, name: "c"});
$q = heap.push($q, Job{priority: 1, name: "a1"});
$q = heap.push($q, Job{priority: 2, name: "b"});
$q = heap.push($q, Job{priority: 1, name: "a2"});
$q = heap.push($q, Job{priority: 1, name: "a3"});
def p as Job init heap.peek($q);
io.printf("peek %s size %d\n", $p.name, heap.size($q));
drain($q);
`)
	expect(t, got, "peek a1 size 5\na1 a2 a3 b c \n")
}

// TestValueSemantics: push and pop return a new heap and leave the old one
// as it was; a callee cannot change the caller's heap; a const heap stays.
func TestValueSemantics(t *testing.T) {
	got := run(t, jobDecl+`
func addOne(h as heap.Heap) {
    $h = heap.push($h, Job{priority: 0, name: "callee"});
    return heap.size($h);
}
def a as heap.Heap init heap.push(heap.new(priorityOf), Job{priority: 5, name: "x"});
def b as heap.Heap init $a;
$b = heap.push($b, Job{priority: 1, name: "y"});
def c as heap.Heap init heap.pop($b);
io.printf("%d %d %d %d\n", heap.size($a), heap.size($b), heap.size($c), addOne($a));
io.printf("%d\n", heap.size($a));
def const K as heap.Heap init heap.push(heap.new(priorityOf), Job{priority: 1, name: "k"});
def more as heap.Heap init heap.push(K, Job{priority: 2, name: "m"});
io.printf("%d %d\n", heap.size(K), heap.size($more));
drain($b);
drain($b);
`)
	expect(t, got, "1 2 1 2\n1\n1 2\ny x \ny x \n")
}

// TestEquality: equal heaps hand out equal elements in the same order; the
// order and the key function count; a heap equals its copy.
func TestEquality(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
func neg(x as int) as int {
    return 0 - $x;
}
def a as heap.Heap init heap.new(id);
def b as heap.Heap init heap.new(id);
for (def x in [3, 1, 2]) {
    $a = heap.push($a, $x);
}
for (def x in [2, 3, 1]) {
    $b = heap.push($b, $x);
}
def c as heap.Heap init heap.pop($a);
def maxA as heap.Heap init heap.new(id, heap.Options{order: "max"});
def other as heap.Heap init heap.new(neg);
io.printf("%t %t %t %t %t\n", $a == $b, $a == $c, $a == $a, heap.new(id) == $maxA, heap.new(id) == $other);
`)
	expect(t, got, "true false true false false\n")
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
    $q = heap.push($q, $x);
}
def prev as int init -1;
def ok as bool init true;
def n as int init 0;
while (heap.size($q) > 0) {
    def v as int init heap.peek($q);
    if ($v < $prev) {
        $ok = false;
    }
    $prev = $v;
    $q = heap.pop($q);
    $n = $n + 1;
}
io.printf("%t %d\n", $ok, $n);
`)
	expect(t, got, "true 2000\n")
}

// TestTasksGetTheirOwnCopy: a spawned task works on its copy; the program's
// heap does not change.
func TestTasksGetTheirOwnCopy(t *testing.T) {
	got := run(t, jobDecl+`
use task;
def q as heap.Heap init heap.push(heap.new(priorityOf), Job{priority: 1, name: "x"});
def t as task of int init spawn {
    def mine as heap.Heap init $q;
    for (def k in 0..100) {
        $mine = heap.push($mine, Job{priority: $k, name: "w"});
    }
    return heap.size($mine);
};
io.printf("%d %d\n", task.wait($t), heap.size($q));
`)
	expect(t, got, "101 1\n")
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
$q = heap.push($q, $xs);
$xs[] = 3;
def out as list of int init heap.peek($q);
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
    $f = heap.push($f, $x);
}
io.printf("%v ", heap.peek($f));
def s as heap.Heap init heap.new(ids);
for (def x in ["pear", "apple", "fig"]) {
    $s = heap.push($s, $x);
}
io.printf("%s\n", heap.peek($s));
`)
	expect(t, got, "-1.0 apple\n")
}

// TestKeyFunctionMayReadAHeap: the key function may read a heap (here the
// one it is filling, through a global); nothing is locked.
func TestKeyFunctionMayReadAHeap(t *testing.T) {
	got := run(t, `
use io;
use heap;
func bySize(x as int) as int {
    return heap.size($q) * 100 + $x;
}
def q as heap.Heap init heap.new(bySize);
$q = heap.push($q, 5);
$q = heap.push($q, 1);
io.printf("%d\n", heap.peek($q));
`)
	expect(t, got, "5\n")
}

// TestMaxOrder: order "max" takes the largest key first, for string keys
// too; equal keys still leave in push order; "min" and heap.Options{} are
// heap.new.
func TestMaxOrder(t *testing.T) {
	got := run(t, jobDecl+`
func word(s as string) as string {
    return $s;
}
def q as heap.Heap init heap.new(priorityOf, heap.Options{order: "max"});
$q = heap.push($q, Job{priority: 3, name: "c"});
$q = heap.push($q, Job{priority: 5, name: "e1"});
$q = heap.push($q, Job{priority: 1, name: "a"});
$q = heap.push($q, Job{priority: 5, name: "e2"});
drain($q);
def w as heap.Heap init heap.new(word, heap.Options{order: "max"});
for (def s in ["fig", "pear", "apple"]) {
    $w = heap.push($w, $s);
}
io.printf("%s", heap.peek($w));
for (def o in [heap.Options{}, heap.Options{order: "min"}]) {
    def m as heap.Heap init heap.new(word, $o);
    for (def s in ["fig", "pear", "apple"]) {
        $m = heap.push($m, $s);
    }
    io.printf(" | %s", heap.peek($m));
}
io.printf("\n");
`)
	expect(t, got, "e1 e2 c a \npear | apple | apple\n")
}

// TestOrderDefault: heap.Options.order declares the default "min" (M32.12),
// which `def o as heap.Options;` and a literal leaving it out get; an
// explicit "" is refused like any unknown order.
func TestOrderDefault(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
def o as heap.Options;
io.printf("%s %s\n", $o.order, heap.Options{}.order);
try {
    heap.new(id, heap.Options{order: ""});
    io.printf("accepted\n");
} catch (e) {
    io.printf("%s\n", $e.message);
}
`)
	expect(t, got, "min min\nheap.new: order \"\" is not \"min\" or \"max\"\n")
}

// TestErrors: each misuse is a catchable error of the expected kind; a failed
// push leaves the heap as it was.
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
try { heap.peek($q); } catch (e) { show($e); }
try { heap.pop($q); } catch (e) { show($e); }
def z as heap.Heap;
try { heap.size($z); } catch (e) { show($e); }
def w as heap.Heap init heap.new(wrap);
try { heap.push($w, 1); } catch (e) { show($e); }
def b as heap.Heap init heap.new(boom);
try { $b = heap.push($b, 1); } catch (e) { show($e); }
io.printf("%d\n", heap.size($b));
try { heap.newWith(id, heap.Options{order: "desc"}); } catch (e) { show($e); }
try { heap.new(id, heap.Options{order: "desc"}); } catch (e) { show($e); }
`)
	want := "runtime: heap.peek: the heap is empty\n" +
		"runtime: heap.pop: the heap is empty\n" +
		"runtime: heap.size: the heap.Heap was not made by heap.new\n" +
		"runtime: heap.push: the key function must return int, float, string or bool, got list\n" +
		"custom: no key\n" +
		"0\n" +
		"runtime: heap.newWith: order \"desc\" is not \"min\" or \"max\"\n" +
		"runtime: heap.new: order \"desc\" is not \"min\" or \"max\"\n"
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
def q as heap.Heap init heap.push(heap.new(key), 1);
try { heap.push($q, -1); } catch (e) { io.printf("%s: %s\n", $e.kind, $e.message); }
$q = heap.pop($q);
$q = heap.push($q, -1);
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
    $q = heap.push($q, $i);
}
try { $q = heap.push($q, 9); } catch (e) { io.printf("%s\n", $e.kind); }
io.printf("%d\n", heap.size($q));
`)
	expect(t, got, "limit\n3\n")
}

// TestArguments: heap.new takes exactly one func; a non-heap is refused.
func TestArguments(t *testing.T) {
	if _, err := newFn(runtime.BuiltinCtx{}, nil); err == nil || !strings.Contains(err.Error(), "expects 1") {
		t.Errorf("no argument: %v", err)
	}
	if _, err := newFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "must be a func") {
		t.Errorf("int argument: %v", err)
	}
	if _, err := sizeFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "must be a heap.Heap") {
		t.Errorf("size of an int: %v", err)
	}
	if _, err := newWithFn(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1), runtime.IntVal(2)}); err == nil || !strings.Contains(err.Error(), "must be a func") {
		t.Errorf("newWith with an int: %v", err)
	}
}

// TestNewOptionalOptions: heap.new takes its heap.Options as an optional
// last argument; empty options are the plain min-heap, a wrong-type options
// argument and a third argument are refused naming heap.new, and newWith is
// the same call under its own name.
func TestNewOptionalOptions(t *testing.T) {
	got := run(t, `
use io;
use heap;
func id(x as int) as int {
    return $x;
}
def plain as heap.Heap init heap.new(id);
def empty as heap.Heap init heap.new(id, heap.Options{});
def maxQ as heap.Heap init heap.new(id, heap.Options{order: "max"});
def alias as heap.Heap init heap.newWith(id, heap.Options{order: "max"});
for (def x in [3, 1, 2]) {
    $plain = heap.push($plain, $x);
    $empty = heap.push($empty, $x);
    $maxQ = heap.push($maxQ, $x);
    $alias = heap.push($alias, $x);
}
io.printf("%d %d %d %d %t\n", heap.peek($plain), heap.peek($empty), heap.peek($maxQ), heap.peek($alias), $plain == $empty);
`)
	expect(t, got, "1 1 3 3 true\n")
	key := runtime.Value{Kind: runtime.KindFunc}
	if _, err := newFn(runtime.BuiltinCtx{}, []runtime.Value{key, runtime.StringVal("max")}); err == nil || !strings.Contains(err.Error(), "heap.new: options must be a heap.Options, got string") {
		t.Errorf("new with a string option: %v", err)
	}
	opts := runtime.NamespacedStructVal(LibraryName, "Options", nil)
	if _, err := newFn(runtime.BuiltinCtx{}, []runtime.Value{key, opts, opts}); err == nil || !strings.Contains(err.Error(), "heap.new expects 1 or 2 arguments") {
		t.Errorf("new with three arguments: %v", err)
	}
}

// TestAllocBudgetCountsPushes: a heap grows outside any list or map, so its
// pushes must be charged to the task's allocation budget themselves
// (runtime.AllocSizer); before, a loop could grow a heap past any budget.
func TestAllocBudgetCountsPushes(t *testing.T) {
	got := run(t, `
use io;
use heap;
use task;
func id(x as int) as int {
    return $x;
}
def q as heap.Heap init heap.new(id);
task.setAllocBudget(100000);
try {
    for (def i in 0..10000) {
        $q = heap.push($q, $i);
    }
    io.printf("no limit\n");
} catch (e) {
    io.printf("%s at %d\n", $e.kind, heap.size($q));
}
`)
	if !strings.HasPrefix(got, "limit at ") {
		t.Fatalf("got %q, want the budget to stop the pushes", got)
	}
}

// TestHeapNestingIsCapped: a heap counts as a nesting level like a list, so a
// heap pushed into heaps without end stops with a catchable "limit" before a
// comparison would recurse that deep. The height is the elements' at hand: one
// that held a deep element and gave it up is flat again.
func TestHeapNestingIsCapped(t *testing.T) {
	out := run(t, `
use io;
use heap;
func one(h as heap.Heap) { return 1; }
func nested() {
    def h as heap.Heap init heap.new(one);
    def n as int init 0;
    try {
        while (true) { $h = heap.push(heap.new(one), $h); $n = $n + 1; }
    } catch (e) {
        io.printf("%s ", $e.kind);
    }
    return $h;
}
def a as heap.Heap init nested();
def b as heap.Heap init nested();
io.printf("%t ", $a == $b);
try { def xs as list of heap.Heap init [$a]; } catch (e) { io.printf("%s ", $e.kind); }
def flat as heap.Heap init heap.pop(heap.push(heap.new(one), heap.peek($a)));
for (def i in 0..3) { $flat = heap.push(heap.new(one), $flat); }
io.printf("%d\n", heap.size($flat));
`)
	expect(t, out, "limit limit true limit 1\n")
}
