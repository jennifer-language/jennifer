// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build linux && !tinygo

package seriallib_test

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lib/convert"
	encodinglib "jennifer-lang.dev/jennifer/internal/lib/encoding"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	seriallib "jennifer-lang.dev/jennifer/internal/lib/serial"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// runSerialTasks is runSerial with the task and time libraries and the probe,
// for tests that spawn readers and cancel them. probe.write(s) writes s to
// master, so the program orders the bytes after its own steps.
func runSerialTasks(t *testing.T, src string, master ...*os.File) (string, error) {
	t.Helper()
	seriallib.ResetForTest()
	prog, err := parser.Parse(src)
	if err != nil {
		return "", err
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	convert.Install(in)
	encodinglib.Install(in)
	tasklib.Install(in)
	timelib.Install(in)
	seriallib.Install(in)
	testslow.InstallProbe(in)
	if len(master) > 0 {
		in.RegisterNamespaced("probe", "write", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
			_, err := master[0].WriteString(args[0].Str())
			return runtime.Null(), err
		})
	}
	rerr := in.Run(prog)
	return buf.String(), rerr
}

// TestReadDeadline: a read past serial.setReadDeadline is a catchable
// Error{kind: "timeout"} that returns on time; the deadline stays until
// cleared with 0, and a read after clearing gets the bytes that came.
func TestReadDeadline(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()
	start := time.Now()
	out, err := runSerialTasks(t, fmt.Sprintf(`use serial; use io; use convert;
use encoding; use time; use probe;
def p as serial.Port init serial.open(%q, serial.Options{baud: 9600});
def t0 as time.Time init time.now();
serial.setReadDeadline($p, 150);
try { serial.read($p, 4); } catch (e) { io.printf("%%s %%s;", $e.kind, $e.message); }
def took as int init time.milliseconds(time.sub(time.now(), $t0));
io.printf("%%v;", $took >= 150 and $took < %d);
try { serial.read($p, 4); } catch (e) { io.printf("%%s;", $e.kind); }
serial.setReadDeadline($p, 0);
probe.write("Z");
io.printf("[%%s]", encoding.decode("utf-8", serial.read($p, 4)));
serial.close($p);`, slave, testslow.Scale(time.Second).Milliseconds()), master)
	if err != nil {
		t.Fatalf("run: %v (out=%q)", err, out)
	}
	want := "timeout serial.read: read timed out;true;timeout;[Z]"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
	if d := time.Since(start); d > testslow.Scale(5*time.Second) {
		t.Errorf("took %v", d)
	}
}

// TestDeadlineArguments: a negative ms is refused; a write deadline does not
// touch reads and the write still goes out.
func TestDeadlineArguments(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()
	out, err := runSerialTasks(t, fmt.Sprintf(`use serial; use io; use convert;
use encoding;
def p as serial.Port init serial.open(%q, serial.Options{baud: 9600});
try { serial.setReadDeadline($p, -1); } catch (e) { io.printf("%%s;", $e.message); }
serial.setWriteDeadline($p, 1000);
serial.write($p, encoding.encode("utf-8", "ok"));
io.printf("wrote;");
serial.setWriteDeadline($p, 0);
serial.close($p);
try { serial.setReadDeadline($p, 10); } catch (e) { io.printf("closed handle"); }`, slave))
	if err != nil {
		t.Fatalf("run: %v (out=%q)", err, out)
	}
	if !strings.Contains(out, "serial.setReadDeadline: ms must be 0 (clear) or positive, got -1;") ||
		!strings.Contains(out, "wrote;") || !strings.HasSuffix(out, "closed handle") {
		t.Errorf("got %q", out)
	}
}

// TestCancelWakesRead: task.cancel of a task blocked in serial.read wakes it
// with "task cancelled" at once, and the port keeps working (the user's read
// deadline is restored, none here).
func TestCancelWakesRead(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()
	out, err := runSerialTasks(t, fmt.Sprintf(`use serial; use io; use convert;
use encoding; use task; use time; use probe;
def p as serial.Port init serial.open(%q, serial.Options{baud: 9600});
def reader as task of string init spawn {
    try { serial.read($p, 4); } catch (e) { return $e.message; }
    return "read returned";
};
probe.parked("lib/serial.readFn", 1);
def t0 as time.Time init time.now();
task.cancel($reader);
io.printf("%%s;", task.wait($reader));
io.printf("%%v;", time.milliseconds(time.sub(time.now(), $t0)) < %d);
probe.write("A");
io.printf("[%%s]", encoding.decode("utf-8", serial.read($p, 4)));
serial.close($p);`, slave, testslow.Scale(500*time.Millisecond).Milliseconds()), master)
	if err != nil {
		t.Fatalf("run: %v (out=%q)", err, out)
	}
	if out != "task cancelled;true;[A]" {
		t.Errorf("got %q, want %q", out, "task cancelled;true;[A]")
	}
}

// TestCloseIsKindClosed: a read blocked when another task closes the port
// fails with Error{kind: "closed"}.
func TestCloseIsKindClosed(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()
	out, err := runSerialTasks(t, fmt.Sprintf(`use serial; use io; use task; use probe;
def p as serial.Port init serial.open(%q, serial.Options{baud: 9600});
def reader as task of string init spawn {
    try { serial.read($p, 4); } catch (e) { return $e.kind + " " + $e.message; }
    return "read returned";
};
probe.parked("lib/serial.readFn", 1);
serial.close($p);
io.printf("%%s", task.wait($reader));`, slave))
	if err != nil {
		t.Fatalf("run: %v (out=%q)", err, out)
	}
	if out != "closed serial.read: read on a closed port" {
		t.Errorf("got %q", out)
	}
}
