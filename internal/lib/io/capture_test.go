// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package iolib_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func runCapture(t *testing.T, src string) (string, error) {
	t.Helper()
	in := interpreter.New()
	var out bytes.Buffer
	in.Out = &out
	in.In = strings.NewReader("typed\n")
	iolib.Install(in)
	oslib.Install(in)
	tasklib.Install(in)
	prog, err := parser.Parse("use io; use os; use task;\n" + src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	err = in.Run(prog)
	return out.String(), err
}

func TestCapture(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"text", `
			def s as string init io.capture(func() { io.printf("a%d", 1); io.printf("b"); });
			io.printf("[%s]", $s);`, "[a1b]"},
		{"nothing printed", `io.printf("[%s]", io.capture(func() {}));`, "[]"},
		{"the result is dropped", `io.printf("[%s]", io.capture(func() { io.printf("x"); return 5; }));`, "[x]"},
		{"nested", `
			func inner() { io.printf("in"); }
			func outer() {
				io.printf("<");
				def got as string init io.capture(inner);
				io.printf("%d>", len($got));
			}
			io.printf("[%s]", io.capture(outer));`, "[<2>]"},
		{"error", `
			func boom() { io.printf("lost"); throw Error{kind: "mine", message: "m"}; }
			try { io.capture(boom); } catch (e) { io.printf("%s after", $e.kind); }`, "mine after"},
		{"deferred call", `
			func f() { defer io.printf("late"); io.printf("now "); }
			io.printf("[%s]", io.capture(f));`, "[now late]"},
		{"a task keeps the program's stdout", `
			func f() {
				def t as task of null init spawn { io.printf("task "); };
				task.wait($t);
				io.printf("own");
			}
			io.printf("[%s]", io.capture(f));`, "task [own]"},
		{"in a task", `
			def t as task of string init spawn { return io.capture(func() { io.printf("x"); }); };
			io.printf("[%s]", task.wait($t));`, "[x]"},
		{"a prompt", `
			io.printf("[%s]", io.capture(func() { def l as string init io.readLine("name? "); io.printf("%s", $l); }));`, "[name? typed]"},
		{"no terminal", `io.printf("%s", io.capture(func() { io.printf("%t", os.isTerminal("stdout")); }));`, "false"},
	} {
		got, err := runCapture(t, tc.src)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		} else if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCaptureWritesGlobals(t *testing.T) {
	got, err := runCapture(t, `
		def n as int init 0;
		func f() { $n = $n + 1; }
		io.capture(f);
		io.capture(f);
		io.printf("%d", $n);`)
	if err != nil || got != "2" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestCaptureExit(t *testing.T) {
	got, err := runCapture(t, `io.capture(func() { io.printf("lost"); exit 3; }); io.printf("not reached");`)
	var exit *runtime.ExitSignal
	if !errors.As(err, &exit) || got != "" {
		t.Errorf("got %q, %v; want an exit and no output", got, err)
	}
}

// The cap holds even when the function catches the error and carries on.
func TestCaptureCap(t *testing.T) {
	got, err := runCapture(t, `
		func fill() {
			def block as string init io.sprintf("%s|pad=4096", "x");
			try { while (true) { io.printf("%s", $block); } } catch (e) {}
			io.printf("more");
		}
		try { io.capture(fill); } catch (e) { io.printf("%s", $e.kind); }`)
	if err != nil || got != "limit" {
		t.Errorf("got %q, %v", got, err)
	}
	if limits.MaxCaptureBytes < 1<<20 {
		t.Errorf("cap %d", limits.MaxCaptureBytes)
	}
}

func TestCaptureCountsOnceAgainstTheBudget(t *testing.T) {
	got, err := runCapture(t, `
		func print() { for (def i in 0..1000) { io.printf("0123456789"); } }
		task.setAllocBudget(100000);
		def start as int init task.allocatedBytes();
		def s as string init io.capture(print);
		io.printf("%t ", task.allocatedBytes() - $start < 15000);
		func many() { while (true) { io.printf("0123456789"); } }
		try { io.capture(many); } catch (e) { io.printf("%s", $e.kind); }`)
	if err != nil || got != "true limit" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestCaptureMisuse(t *testing.T) {
	for _, src := range []string{
		`io.capture();`, `io.capture("f");`,
		`func f(n as int) {} io.capture(f);`,
		`def f as func; io.capture($f);`,
	} {
		if _, err := runCapture(t, src); err == nil {
			t.Errorf("%s: no error", src)
		}
	}
}
