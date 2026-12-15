// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/stdlib"
)

// syncBuf is a buffer the program's tasks and the test may share.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// debugScript runs `jennifer debug --commands` on the files (name -> source;
// the program is main.j) with the given commands, and returns the session
// transcript, the program's output and the exit status.
func debugScript(t *testing.T, files map[string]string, commands string, progArgs ...string) (string, string, int) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir) // positions show relative to the working directory
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmds := filepath.Join(dir, "commands")
	if err := os.WriteFile(cmds, []byte(commands), 0o644); err != nil {
		t.Fatal(err)
	}
	var session, out syncBuf
	args := append([]string{"--commands", cmds, filepath.Join(dir, "main.j")}, progArgs...)
	code := runDebugTo(args, &session, &out)
	return session.String(), out.String(), code
}

// expectInOrder checks that each piece appears in s after the one before it.
func expectInOrder(t *testing.T, s string, pieces ...string) {
	t.Helper()
	rest := s
	for _, p := range pieces {
		k := strings.Index(rest, p)
		if k < 0 {
			t.Fatalf("missing %q (in order) in the session:\n%s", p, s)
		}
		rest = rest[k+len(p):]
	}
}

const debugMain = `use io;

def struct Point {
    x as int,
    y as int
};

def total as int init 0;

func inner(n as int) as int {
    def doubled as int init $n * 2;
    return $doubled + 1;
}

func outer(p as Point) as int {
    def a as int init inner($p.x);
    def b as int init inner($p.y);
    return $a + $b;
}

def p as Point init Point{x: 3, y: 4};
$total = outer($p);
io.printf("total=%d\n", $total);
`

// A scripted session: breakpoints by line and by function, step, next and
// finish across calls, print and locals in the selected frame, stack, list,
// and the errors of bad commands, all without disturbing the program.
func TestDebugSession(t *testing.T) {
	session, out, code := debugScript(t, map[string]string{"main.j": debugMain}, `
print $p
break 20
break 9
break nosuch
break main.j:99
break inner
breakpoints
continue
locals
print $p.x + $p.y
print $total
print io.printf("x")
step
print $p.z
locals
step
step
stack
locals
next
frame 1
print $p
list
frame 7
finish
next
delete 1
delete 9
bogus
continue
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, session)
	}
	if out != "total=16\n" {
		t.Errorf("program output %q", out)
	}
	expectInOrder(t, session,
		"(debug) print $p\nthe program has not started",
		"breakpoint 1 at main.j:21:1 (line 20 has no statement)",
		"breakpoint 2 at main.j:11:5 (line 9 has no statement)",
		`break: no function "nosuch" in the program`,
		"break: main.j has no statement on or after line 99",
		"breakpoint 3 at inner, main.j:11:5",
		"1  at main.j:21:1", "3  at inner, main.j:11:5", "catch: off",
		"[task 1] breakpoint 1: <top level> at main.j:21:1",
		"   21 | def p as Point init Point{x: 3, y: 4};",
		"(debug) locals\n$total as int = 0\n(debug)",
		"error: undefined variable \"p\"",
		"(debug) print $total\n0\n",
		"error: print does not call io.printf()",
		"(debug) step\n[task 1] <top level> at main.j:22:1",
		"(debug) print $p.z\nerror: struct \"Point\" has no field \"z\"",
		"(debug) locals\n$total as int = 0\n$p as Point = Point{x: 3, y: 4}\n",
		"(debug) step\n[task 1] outer at main.j:16:5",
		"(debug) step\n[task 1] breakpoint 2: inner at main.j:11:5",
		"*#0  inner at main.j:11:5\n #1  outer at main.j:16:5\n #2  <top level> at main.j:22:1",
		"(debug) locals\n$n as int = 3\n",
		"(debug) next\n[task 1] inner at main.j:12:5",
		"#1  outer at main.j:16:5",
		"(debug) print $p\nPoint{x: 3, y: 4}",
		">  16 |     def a as int init inner($p.x);",
		"frame: give a frame number from 0 to 2",
		"(debug) finish\n[task 1] outer at main.j:17:5",
		"(debug) next\n[task 1] breakpoint 2: inner at main.j:11:5",
		"deleted breakpoint 1",
		"delete: no breakpoint 9",
		`unknown command "bogus"`,
		"program exited with status 0",
	)
}

// Breakpoints in a module (pending until it loads, then by file and by
// stem.func) and in a spawn body; tasks lists the main task and the
// spawned one; catch stops at a throw by kind; the program's own
// output is untouched.
func TestDebugModuleSpawnCatch(t *testing.T) {
	files := map[string]string{
		"util.j": `use strings;

export func shout(s as string) as string {
    def up as string init strings.upper($s);
    return $up + "!";
}

export func fail(kind as string) {
    throw Error{kind: $kind, message: "failed with " + $kind};
}
`,
		"main.j": `use io;
use task;
import "./util.j" as util;

func work(id as int) as int {
    def acc as int init $id * 3;
    return $acc;
}

io.printf("%s\n", util.shout("hi"));
def t as task of int init spawn {
    return work(7);
};
io.printf("work=%d\n", task.wait($t));
try {
    util.fail("value");
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
try {
    util.fail("other");
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
`,
	}
	session, out, code := debugScript(t, files, `
break util.shout
break util.j:5
break 6
catch value
continue
print $s
stack
continue
locals
continue
tasks
stack
print $id
continue
locals
stack
continue
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, session)
	}
	if out != "HI!\nwork=21\ncaught value\ncaught other\n" {
		t.Errorf("program output %q", out)
	}
	expectInOrder(t, session,
		"breakpoint 1 pending: util.shout (its module has not loaded)",
		"breakpoint 2 pending: util.j:5 (no loaded file matches it yet)",
		"breakpoint 3 at main.j:6:5",
		"catch: stop where an error of kind value is thrown",
		"breakpoint 1 resolved at util.shout, ", "util.j:4:5",
		"breakpoint 2 resolved at ", "util.j:5:5",
		"[task 1] breakpoint 1: util.shout at ",
		"(debug) print $s\n\"hi\"",
		"*#0  util.shout at ", "#1  <top level> at main.j:10:1",
		"[task 1] breakpoint 2: util.shout at ",
		"$s as string = \"hi\"\n$up as string = \"HI\"",
		"[task 2] breakpoint 3: work at main.j:6:5",
		"  task 1  running  main.j:", "(main)",
		"* task 2  paused   main.j:6:5  (spawned at main.j:11:27)",
		"*#0  work at main.j:6:5\n #1  <spawn> at main.j:12:5",
		"(debug) print $id\n7",
		`[task 1] error thrown, kind "value": failed with value`,
		"in util.fail at ",
		"$kind as string = \"value\"",
		"#1  <top level> at main.j:16:5",
		"program exited with status 0",
	)
	if strings.Contains(session, "failed with other") {
		t.Errorf("catch value stopped at another kind:\n%s", session)
	}
}

// Every catch stops at a runtime error too, at the statement it happens in;
// an uncaught error ends the program with status 1, as under run.
func TestDebugUncaughtError(t *testing.T) {
	session, _, code := debugScript(t, map[string]string{"main.j": `use io;
func pick(xs as list of int, k as int) as int {
    return $xs[$k];
}
io.printf("%d\n", pick([1, 2], 5));
`}, `
catch
continue
print $k
stack
continue
`)
	if code != 1 {
		t.Fatalf("exit %d\n%s", code, session)
	}
	expectInOrder(t, session,
		"catch: stop where any error is thrown",
		`[task 1] error thrown, kind "runtime": list index 5 out of bounds`,
		"in pick at main.j:3:5",
		"(debug) print $k\n5",
		"*#0  pick at main.j:3:5\n #1  <top level> at main.j:5:1",
		"program exited with status 1",
	)
}

// print calls only the pure functions of its allowed libraries: the hash and
// crc stream functions and everything that draws on or reseeds the shared
// random source are refused, so the program's hash and its seeded random
// number come out as they do without the debugger.
func TestDebugPrintPureFunctions(t *testing.T) {
	prog := map[string]string{"main.j": `use crc;
use encoding;
use hash;
use io;
use lists;
use math;
use stats;
def s as hash.Stream init hash.stream("sha256");
def c as crc.Stream init crc.stream("crc32");
hash.update($s, encoding.fromText("hex", "61"));
math.randSeed(1);
def d as bytes init hash.finalize($s);
io.printf("%d %d\n", len($d), math.randInt(0, 1000000));
`}
	_, want, code := debugScript(t, prog, "continue\n")
	if code != 0 {
		t.Fatalf("plain run: exit %d", code)
	}
	refused := []string{
		`hash.finalize($s)`, `hash.update($s, encoding.fromText("hex", "62"))`,
		`hash.discard($s)`, `hash.stream("sha256")`,
		`crc.finalize($c)`, `crc.update($c, encoding.fromText("hex", "62"))`,
		`crc.discard($c)`, `crc.stream("crc32")`,
		`lists.shuffle([1, 2, 3, 4, 5, 6, 7, 8, 9])`, `stats.normalSample(0.0, 1.0)`,
		`math.randInt(0, 9)`, `math.rand()`, `math.randSeed(2)`,
		`lists.map([1], math.abs)`,
	}
	cmds := "break 12\ncontinue\n"
	for _, e := range refused {
		cmds += "print " + e + "\n"
	}
	cmds += "print encoding.toText(\"hex\", hash.compute(\"sha256\", encoding.fromText(\"hex\", \"61\")))\n" +
		"print lists.reverse([1, 2])\ncontinue\n"
	session, out, code := debugScript(t, prog, cmds)
	if code != 0 || out != want {
		t.Fatalf("print changed the program: exit %d, output %q, want %q\n%s", code, out, want, session)
	}
	var pieces []string
	for _, e := range refused {
		name := e[:strings.Index(e, "(")]
		pieces = append(pieces, "(debug) print "+e+"\nerror: print does not call "+name+"()")
	}
	pieces = append(pieces,
		`"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"`,
		"[2, 1]")
	expectInOrder(t, session, pieces...)
}

// Every function print may call is a registered library function: the
// allowlist names functions, so a typo or a rename would silently refuse it.
func TestDebugPrintCallablesRegistered(t *testing.T) {
	in := interpreter.New()
	stdlib.InstallAll(in)
	for lib, names := range interpreter.PrintCallables() {
		for _, n := range names {
			if in.LookupNamespacedBuiltin(lib, n) == nil {
				t.Errorf("print allows %s.%s, which is not a registered builtin", lib, n)
			}
		}
	}
}

// The program's exit status is the session's; quit (or the end of the
// commands) while the program runs ends it with status 1; quit before it
// starts with 0.
func TestDebugExitAndQuit(t *testing.T) {
	prog := map[string]string{"main.j": `use io;
use os;
io.printf("%s\n", os.ARGS[1]);
exit 3;
`}
	session, out, code := debugScript(t, prog, "continue\n", "arg1")
	if code != 3 || out != "arg1\n" || !strings.Contains(session, "program exited with status 3") {
		t.Errorf("exit: %d %q\n%s", code, out, session)
	}
	session, out, code = debugScript(t, prog, "step\nquit\n", "x")
	if code != 1 || out != "" || !strings.Contains(session, "session ended; the program did not finish") {
		t.Errorf("quit: %d %q\n%s", code, out, session)
	}
	session, _, code = debugScript(t, prog, "step\n", "x")
	if code != 1 || !strings.Contains(session, "session ended") {
		t.Errorf("end of commands: %d\n%s", code, session)
	}
	session, out, code = debugScript(t, prog, "help\nquit\n", "x")
	if code != 0 || out != "" || !strings.Contains(session, "break LOC [b]") {
		t.Errorf("quit before start: %d %q\n%s", code, out, session)
	}
	session, _, code = debugScript(t, prog, "step\nfinish\nrun\ncontinue\n", "x")
	if code != 3 || !strings.Contains(session, "finish: the task is in its outermost frame") ||
		!strings.Contains(session, "the program is running") {
		t.Errorf("finish at top level: %d\n%s", code, session)
	}
}

// Bad arguments are refused before anything runs.
func TestDebugArgs(t *testing.T) {
	dir := t.TempDir()
	prog := filepath.Join(dir, "p.j")
	if err := os.WriteFile(prog, []byte("def x as int init 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{},
		{"--bogus", prog},
		{"--commands"},
		{"--commands=", prog},
		{"--commands", filepath.Join(dir, "missing"), prog},
		{"--commands", prog, "-"},
		{"--commands", prog, filepath.Join(dir, "missing.j")},
	} {
		if code := runDebugTo(args, &syncBuf{}, &syncBuf{}); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	if _, ok := parseDebugArgs([]string{"--commands=c", "-I", "lib", "--vendor=v", "--sysmoddir", "s", "p.j", "a", "--b"}); !ok {
		t.Error("a full flag set was refused")
	}
	opts, _ := parseDebugArgs([]string{"--commands=c", "p.j", "a", "--b"})
	if opts.path != "p.j" || strings.Join(opts.progArgs, " ") != "a --b" {
		t.Errorf("program arguments %+v", opts)
	}
}

// A breakpoint inside a func literal (M32.4) stops in the literal's own frame,
// named after the function that wrote it, with its captured locals listed.
func TestDebugFuncLiteral(t *testing.T) {
	src := `use io;

func makeAdder(k as int) as func(int) as int {
    return func(n as int) as int {
        return $n + $k;
    };
}

def add as func(int) as int init makeAdder(5);
io.printf("%d\n", $add(1));
`
	session, out, code := debugScript(t, map[string]string{"main.j": src}, `
break 5
continue
locals
stack
continue
`)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, session)
	}
	if out != "6\n" {
		t.Errorf("program output %q", out)
	}
	expectInOrder(t, session,
		"breakpoint 1 at main.j:5:9",
		"breakpoint 1: <func literal in makeAdder> at main.j:5:9",
		"$n as int = 1", "$k as int = 5",
		"#0  <func literal in makeAdder> at main.j:5:9", "#1  <top level> at main.j:10:")
}
