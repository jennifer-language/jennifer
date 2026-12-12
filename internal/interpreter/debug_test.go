// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	listslib "jennifer-lang.dev/jennifer/internal/lib/lists"
	stringslib "jennifer-lang.dev/jennifer/internal/lib/strings"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

const dbgFile = "/dbg/prog.j"

// debugRun runs src (as dbgFile) under a debugger that setup configures and
// onStop drives. It returns the program's output and Run's error.
func debugRun(t *testing.T, src string, setup func(d *interpreter.Debugger), onStop func(*interpreter.Stop) interpreter.StepMode) (string, error) {
	t.Helper()
	toks, err := lexer.TokenizeWithFile(src, dbgFile)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var out bytes.Buffer
	in.Out = &out
	iolib.Install(in)
	listslib.Install(in)
	stringslib.Install(in)
	tasklib.Install(in)
	d := interpreter.NewDebugger()
	if err := d.AddProgram(prog); err != nil {
		t.Fatal(err)
	}
	d.OnStop = onStop
	setup(d)
	in.SetDebugger(d)
	runErr := in.Run(prog)
	return out.String(), runErr
}

// where is a stop's innermost frame as "func:line".
func where(st *interpreter.Stop) string {
	f := st.Frames()[0]
	return fmt.Sprintf("%s:%d", f.Func, f.Line)
}

func mustBreak(t *testing.T, d *interpreter.Debugger, line int, fn string) {
	t.Helper()
	if _, err := d.Break("", line, fn, dbgFile); err != nil {
		t.Fatal(err)
	}
}

const dbgCalls = `use io;
func inner(n as int) as int {
    def d as int init $n * 2;
    return $d + 1;
}
func outer(a as int) as int {
    def x as int init inner($a);
    def y as int init inner($x);
    return $x + $y;
}
def r as int init outer(1);
io.printf("%d\n", $r);
`

// step goes into a call, next runs calls through, finish returns to the
// caller; a breakpoint by function stops at its first statement.
func TestDebugStepNextFinish(t *testing.T) {
	var got []string
	plan := []interpreter.StepMode{
		interpreter.ResumeStep,   // outer:7 -> inner:3
		interpreter.ResumeNext,   // inner:3 -> inner:4
		interpreter.ResumeFinish, // inner:4 -> outer:8 (the caller's next statement)
		interpreter.ResumeNext,   // outer:8 -> outer:9, over the call
		interpreter.ResumeFinish, // -> top level:12
		interpreter.ResumeContinue,
	}
	out, err := debugRun(t, dbgCalls, func(d *interpreter.Debugger) {
		mustBreak(t, d, 0, "outer")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		got = append(got, where(st))
		mode := plan[0]
		plan = plan[1:]
		return mode
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "outer:7 inner:3 inner:4 outer:8 outer:9 <top level>:12"
	if strings.Join(got, " ") != want {
		t.Errorf("stops %q, want %q", strings.Join(got, " "), want)
	}
	if out != "10\n" {
		t.Errorf("output %q", out)
	}
}

// A breakpoint on a line without a statement of its own moves to the next
// statement; past the last statement it is refused, as is an unknown
// function.
func TestDebugBreakLines(t *testing.T) {
	_, _ = debugRun(t, dbgCalls, func(d *interpreter.Debugger) {
		bp, err := d.Break("", 2, "", dbgFile) // the `func inner` header
		if err != nil || len(bp.Locs) != 1 || bp.Locs[0].Line != 3 {
			t.Errorf("header line: %+v %v", bp, err)
		}
		if _, err := d.Break("", 40, "", dbgFile); err == nil {
			t.Error("a line past the end resolved")
		}
		if _, err := d.Break("", 0, "nosuch", dbgFile); err == nil {
			t.Error("an unknown function resolved")
		}
		bp, err = d.Break("", 0, "mod.f", dbgFile)
		if err != nil || !bp.Pending() {
			t.Errorf("a module function should be pending: %+v %v", bp, err)
		}
		if err := d.Delete(bp.ID); err != nil {
			t.Error(err)
		}
		if err := d.Delete(99); err == nil {
			t.Error("deleted a breakpoint that does not exist")
		}
		_ = d.Delete(0)
	}, func(*interpreter.Stop) interpreter.StepMode { return interpreter.ResumeContinue })
}

// Each recursive call is a frame of its own; locals and print read the
// selected frame.
func TestDebugRecursionFrames(t *testing.T) {
	src := `func fact(n as int) as int {
    if ($n <= 1) {
        return 1;
    }
    return $n * fact($n - 1);
}
def r as int init fact(4);
`
	stops := 0
	_, err := debugRun(t, src, func(d *interpreter.Debugger) {
		mustBreak(t, d, 3, "")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		stops++
		fs := st.Frames()
		var names []string
		for _, f := range fs {
			names = append(names, fmt.Sprintf("%s:%d", f.Func, f.Line))
		}
		if got := strings.Join(names, " "); got != "fact:3 fact:5 fact:5 fact:5 <top level>:7" {
			t.Errorf("frames %q", got)
		}
		for k, want := range []string{"1", "2", "3", "4"} {
			if v, err := st.Eval(k, "$n"); err != nil || v != want {
				t.Errorf("frame %d: $n = %q %v, want %s", k, v, err, want)
			}
		}
		vars, err := st.Locals(1)
		if err != nil || len(vars) != 1 || vars[0].Name != "$n" || vars[0].Value != "2" || vars[0].Type != "int" {
			t.Errorf("locals of frame 1: %+v %v", vars, err)
		}
		if _, err := st.Eval(9, "$n"); err == nil {
			t.Error("frame 9 exists")
		}
		return interpreter.ResumeContinue
	})
	if err != nil || stops != 1 {
		t.Fatalf("stops %d, err %v", stops, err)
	}
}

// print evaluates in the frame without changing anything: a failing
// expression reports its error, a statement or a call that could change
// state is refused, and the program runs on unchanged.
func TestDebugPrint(t *testing.T) {
	src := `use io;
use strings;
use lists;
def struct P {
    name as string,
    tags as list of string
};
def g as int init 5;
func bump() as int {
    $g = $g + 1;
    return $g;
}
func show(p as P) {
    def n as int init len($p.tags);
    io.printf("%s %d %d\n", $p.name, $n, $g);
}
show(P{name: "ann", tags: ["a", "b"]});
`
	cases := []struct{ expr, want, err string }{
		{"$p.name", `"ann"`, ""},
		{"$p.tags[1]", `"b"`, ""},
		{"$p", `P{name: "ann", tags: ["a", "b"]}`, ""},
		{"$g * 2", "10", ""},
		{"strings.upper($p.name) + \"!\"", `"ANN!"`, ""},
		{"len($p.tags)", "2", ""},
		{"$p.tags[7]", "", "out of bounds"},
		{"$nope", "", "undefined variable"},
		{"$g = 1", "", "not a statement"},
		{"bump()", "", "does not call bump()"},
		{"io.printf(\"x\")", "", "does not call io.printf()"},
		{"lists.map($p.tags, strings.upper)", "", "does not call lists.map()"},
		{"lists.shuffle($p.tags)", "", "does not call lists.shuffle()"},
		{"lists.reverse($p.tags)", `["b", "a"]`, ""},
		{"spawn { return 1; }", "", "does not start tasks"},
		{"task.wait(1)", "", "requires `use task;`"},
		{"strings.toUpper($p.name)", "", "strings has no function toupper()"},
		{"1 +", "", "parse"},
		{"", "", "needs an expression"},
	}
	out, err := debugRun(t, src, func(d *interpreter.Debugger) {
		mustBreak(t, d, 0, "show")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		for _, c := range cases {
			v, err := st.Eval(0, c.expr)
			switch {
			case c.err == "" && (err != nil || v != c.want):
				t.Errorf("print %s = %q %v, want %s", c.expr, v, err, c.want)
			case c.err != "" && (err == nil || !strings.Contains(strings.ToLower(err.Error()), c.err)):
				t.Errorf("print %s: error %v, want one containing %q", c.expr, err, c.err)
			}
		}
		return interpreter.ResumeContinue
	})
	if err != nil {
		t.Fatal(err)
	}
	if out != "ann 2 5\n" {
		t.Errorf("print changed the program: %q", out)
	}
}

// A spawned task sees its own copy of every global and enclosing local in
// print and locals, also those its code never reads (the spawn-capture scan
// copies only what the task reads when no debugger is attached).
func TestDebugPrintInSpawnedTask(t *testing.T) {
	src := `use io;
use task;
def const LIMIT as int init 3;
def data as list of int init [1, 2, 3];
func part(n as int) as int {
    return $n + 1;
}
func run() as int {
    def unused as string init "x";
    def t as task of int init spawn {
        return part(2);
    };
    return task.wait($t);
}
io.printf("%d %d\n", run(), len($data));
`
	stops := 0
	out, err := debugRun(t, src, func(d *interpreter.Debugger) {
		mustBreak(t, d, 0, "part")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		stops++
		for _, c := range []struct {
			frame      int
			expr, want string
		}{
			{0, "LIMIT", "3"},
			{0, "$data", "[1, 2, 3]"},
			{1, "$unused", `"x"`},
		} {
			if v, err := st.Eval(c.frame, c.expr); err != nil || v != c.want {
				t.Errorf("frame %d: print %s = %q %v, want %s", c.frame, c.expr, v, err, c.want)
			}
		}
		return interpreter.ResumeContinue
	})
	if err != nil || stops != 1 {
		t.Fatalf("stops %d, err %v", stops, err)
	}
	if out != "3 3\n" {
		t.Errorf("output %q", out)
	}
}

// A parameter whose last use moved it into a local (M30.5) shows as moved,
// in locals and in print; a variable a later `def` binds again is shown again.
func TestDebugMovedLocal(t *testing.T) {
	src := `def struct Doc {
    items as list of int
};
func grow(doc as Doc, n as int) as Doc {
    def out as Doc init $doc;
    $out.items[] = $n;
    return $out;
}
def d as Doc init grow(Doc{items: [1]}, 2);
`
	_, err := debugRun(t, src, func(d *interpreter.Debugger) {
		mustBreak(t, d, 7, "")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		vars, err := st.Locals(0)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]interpreter.Var{}
		for _, v := range vars {
			got[v.Name] = v
		}
		if !got["$doc"].Moved || got["$out"].Moved || got["$out"].Value != "Doc{items: [1, 2]}" {
			t.Errorf("locals %+v", vars)
		}
		if _, err := st.Eval(0, "$doc.items"); err == nil || !strings.Contains(err.Error(), "moved") {
			t.Errorf("print of a moved parameter: %v", err)
		}
		return interpreter.ResumeContinue
	})
	if err != nil {
		t.Fatal(err)
	}
}

// catch stops where an error is thrown, before any frame unwinds, once per
// error, and only for the kinds asked for.
func TestDebugCatch(t *testing.T) {
	src := `use io;
func check(v as int) {
    if ($v < 0) {
        throw Error{kind: "value", message: "negative"};
    }
    def xs as list of int init [1];
    io.printf("%d\n", $xs[$v]);
}
try {
    check(-1);
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
try {
    check(3);
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
`
	for _, c := range []struct {
		kinds []string
		want  string
	}{
		{nil, "check:4 value check:7 runtime"},
		{[]string{"value"}, "check:4 value"},
		{[]string{"limit"}, ""},
	} {
		var got []string
		out, err := debugRun(t, src, func(d *interpreter.Debugger) {
			d.SetCatch(true, c.kinds)
		}, func(st *interpreter.Stop) interpreter.StepMode {
			if st.Reason != interpreter.StopCatch {
				t.Errorf("reason %v", st.Reason)
			}
			kind, _, _, _, _ := runtime.ClassifyError(st.Err)
			got = append(got, where(st), kind)
			if v, err := st.Eval(0, "$v"); err != nil || (v != "-1" && v != "3") {
				t.Errorf("the throwing frame's $v: %q %v", v, err)
			}
			return interpreter.ResumeContinue
		})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("catch %v: stops %q, want %q", c.kinds, strings.Join(got, " "), c.want)
		}
		if out != "caught value\ncaught runtime\n" {
			t.Errorf("output %q", out)
		}
	}
}

// A breakpoint in a spawn body pauses the task that hits it; a second task
// hitting it meanwhile waits for its turn, and Tasks shows both.
func TestDebugTasksTakeTurns(t *testing.T) {
	src := `use task;
use io;
func work(id as int) as int {
    def r as int init $id * 10;
    return $r;
}
def a as task of int init spawn {
    return work(1);
};
def b as task of int init spawn {
    return work(2);
};
io.printf("%d\n", task.wait($a) + task.wait($b));
`
	var seen []int
	var sawWaiting bool
	var dbg *interpreter.Debugger
	out, err := debugRun(t, src, func(d *interpreter.Debugger) {
		dbg = d
		mustBreak(t, d, 4, "")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		seen = append(seen, st.Task)
		fs := st.Frames()
		if len(fs) != 2 || fs[1].Func != "<spawn>" {
			t.Errorf("frames %+v", fs)
		}
		if len(seen) == 1 {
			// The other task reaches the breakpoint while this one is stopped,
			// and waits.
			deadline := time.Now().Add(testslow.Scale(5 * time.Second))
			for time.Now().Before(deadline) && !sawWaiting {
				for _, ti := range dbg.Tasks() {
					if ti.State == "waiting" && ti.ID != st.Task && ti.Line == 4 {
						sawWaiting = true
					}
				}
				time.Sleep(time.Millisecond)
			}
		}
		for _, ti := range dbg.Tasks() {
			if ti.ID == st.Task && (ti.State != "paused" || ti.SpawnLine == 0) {
				t.Errorf("stopped task listed as %+v", ti)
			}
		}
		return interpreter.ResumeContinue
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 2 || seen[0] == seen[1] || seen[0] < 2 || seen[1] < 2 {
		t.Errorf("stops by tasks %v", seen)
	}
	if !sawWaiting {
		t.Error("the second task never waited for its turn")
	}
	if out != "30\n" {
		t.Errorf("output %q", out)
	}
}

// A task waiting for its turn at a breakpoint that is deleted meanwhile does
// not stop there.
func TestDebugDeletedBreakpointWhileWaiting(t *testing.T) {
	src := `use task;
use io;
func work(id as int) as int {
    def r as int init $id * 10;
    return $r;
}
def a as task of int init spawn {
    return work(1);
};
def b as task of int init spawn {
    return work(2);
};
io.printf("%d\n", task.wait($a) + task.wait($b));
`
	var stops []string
	var sawWaiting bool
	var dbg *interpreter.Debugger
	out, err := debugRun(t, src, func(d *interpreter.Debugger) {
		dbg = d
		mustBreak(t, d, 4, "")
	}, func(st *interpreter.Stop) interpreter.StepMode {
		stops = append(stops, fmt.Sprintf("task %d %v bp %d", st.Task, st.Reason, st.Breakpoint))
		if len(stops) == 1 {
			deadline := time.Now().Add(testslow.Scale(5 * time.Second))
			for time.Now().Before(deadline) && !sawWaiting {
				for _, ti := range dbg.Tasks() {
					if ti.State == "waiting" && ti.ID != st.Task && ti.Line == 4 {
						sawWaiting = true
					}
				}
				time.Sleep(time.Millisecond)
			}
			if err := dbg.Delete(0); err != nil {
				t.Error(err)
			}
		}
		return interpreter.ResumeContinue
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sawWaiting {
		t.Fatal("the second task never waited for its turn")
	}
	if len(stops) != 1 {
		t.Errorf("stops %v, want only the first", stops)
	}
	if out != "30\n" {
		t.Errorf("output %q", out)
	}
}

// A pause request stops the next statement any task reaches; a killed
// session never resumes the task.
func TestDebugPauseAndKill(t *testing.T) {
	src := `def n as int init 0;
while (true) {
    $n = $n + 1;
}
`
	toks, err := lexer.TokenizeWithFile(src, dbgFile)
	if err != nil {
		t.Fatal(err)
	}
	prog, err := parser.ParseTokens(toks)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	d := interpreter.NewDebugger()
	stopped := make(chan string, 1)
	d.OnStop = func(st *interpreter.Stop) interpreter.StepMode {
		v, _ := st.Eval(0, "$n >= 0")
		stopped <- fmt.Sprintf("%v %s", st.Reason == interpreter.StopPause, v)
		return interpreter.ResumeKill
	}
	if err := d.AddProgram(prog); err != nil {
		t.Fatal(err)
	}
	in.SetDebugger(d)
	go func() { _ = in.Run(prog) }() // never returns: the session ends
	// Wait until the loop runs, so no statement leaves a pause pending.
	for deadline := time.Now().Add(testslow.Scale(5 * time.Second)); ; time.Sleep(time.Millisecond) {
		if ts := d.Tasks(); len(ts) > 0 && ts[0].Line == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the loop never ran")
		}
	}
	if d.PausePending() {
		t.Fatal("a pause pending before any was asked for")
	}
	d.RequestPause()
	select {
	case got := <-stopped:
		if got != "true true" {
			t.Errorf("stop %q", got)
		}
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("the pause did not stop the loop")
	}
	select {
	case <-d.Done():
	case <-time.After(testslow.Scale(5 * time.Second)):
		t.Fatal("ResumeKill did not end the session")
	}
}

// Stepping before the program starts stops at the entry program's first
// statement.
func TestDebugStepIntoEntry(t *testing.T) {
	var got []string
	_, err := debugRun(t, dbgCalls, func(d *interpreter.Debugger) {
		d.StepIntoEntry()
	}, func(st *interpreter.Stop) interpreter.StepMode {
		got = append(got, where(st))
		if len(got) < 3 {
			return interpreter.ResumeStep
		}
		return interpreter.ResumeContinue
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "<top level>:11 outer:7 inner:3" {
		t.Errorf("stops %v", got)
	}
}
