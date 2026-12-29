// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"bytes"
	stdos "os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// M29.45: os.waitTimeout / waitBytesTimeout bound os.wait; os.spawn takes
// the stream modes in an os.SpawnOptions struct.

// kindOf is the kind of a builtin's error: a KindedError's Kind field, ""
// (runtime) for a plain error.
func kindOf(err error) string {
	if err == nil {
		return "<nil>"
	}
	v := reflect.ValueOf(err)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct {
		if f := v.FieldByName("Kind"); f.IsValid() && f.Kind() == reflect.String {
			return f.String()
		}
	}
	return ""
}

// spawnOpts builds an os.SpawnOptions; "" leaves the stream's field out (its
// default, "capture").
func spawnOpts(stdout, stderr string) runtime.Value {
	var fields []runtime.StructField
	if stdout != "" {
		fields = append(fields, runtime.StructField{Name: "stdout", Value: runtime.StringVal(stdout)})
	}
	if stderr != "" {
		fields = append(fields, runtime.StructField{Name: "stderr", Value: runtime.StringVal(stderr)})
	}
	return runtime.NamespacedStructVal(LibraryName, "SpawnOptions", fields)
}

// TestWaitTimeoutLeavesProcessRunning: a process still running at the
// deadline throws "timeout" and keeps running; a later wait returns its
// result, and ms 0 on an exited process returns it every time.
func TestWaitTimeoutLeavesProcessRunning(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	// The child runs until the test creates the gate file, not for a set time.
	gate := filepath.Join(t.TempDir(), "gate")
	p, err := spawnFn(ctx, []runtime.Value{stringList("sh", "-c", "while [ ! -e "+gate+" ]; do sleep 0.01; done; echo done")})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = waitTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(50)})
	if kindOf(err) != "timeout" || !strings.Contains(err.Error(), "os.waitTimeout: the process did not exit within 50 ms") {
		t.Fatalf("err = %v (kind %q), want a timeout", err, kindOf(err))
	}
	if took := time.Since(start); took < 50*time.Millisecond || took > testslow.Scale(250*time.Millisecond) {
		t.Errorf("took %v, want about 50 ms", took)
	}
	if _, err := waitBytesTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(0)}); kindOf(err) != "timeout" {
		t.Errorf("poll of a running process: err = %v, want a timeout", err)
	}
	if polled, _ := pollFn(ctx, []runtime.Value{p}); polled.Bool() {
		t.Error("process finished early; the test needs it running")
	}
	if err := stdos.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := waitTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(testslow.Scale(10 * time.Second).Milliseconds())})
	if err != nil {
		t.Fatal(err)
	}
	if out := r.Fields()[1].Value.Str(); out != "done\n" {
		t.Errorf("stdout = %q", out)
	}
	for i := 0; i < 50; i++ {
		b, err := waitBytesTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(0)})
		if err != nil || string(b.Fields()[1].Value.Bytes()) != "done\n" {
			t.Fatalf("waitBytesTimeout(p, 0) after exit: %v, %v", b, err)
		}
	}
	if r, err := waitFn(ctx, []runtime.Value{p}); err != nil || r.Fields()[1].Value.Str() != "done\n" {
		t.Errorf("os.wait after: %v, %v", r, err)
	}
}

// TestWaitTimeoutArguments: ms outside 0..max and wrong shapes are "runtime".
func TestWaitTimeoutArguments(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	p, err := spawnFn(ctx, []runtime.Value{stringList("true")})
	if err != nil {
		t.Fatal(err)
	}
	defer waitFn(ctx, []runtime.Value{p})
	for _, c := range []struct {
		args []runtime.Value
		frag string
	}{
		{[]runtime.Value{p, runtime.IntVal(-1)}, "ms must be 0 to"},
		{[]runtime.Value{p, runtime.IntVal(maxTimeoutMillis + 1)}, "ms must be 0 to"},
		{[]runtime.Value{p, runtime.StringVal("1")}, "ms must be int"},
		{[]runtime.Value{p}, "expects 2 arguments"},
	} {
		for _, fn := range []runtime.Builtin{waitTimeoutFn, waitBytesTimeoutFn} {
			_, err := fn(ctx, c.args)
			if err == nil || !strings.Contains(err.Error(), c.frag) || kindOf(err) != "" {
				t.Errorf("err = %v, want runtime %q", err, c.frag)
			}
		}
	}
}

// TestWaitTimeoutCancel: task.cancel wakes a task blocked in os.waitTimeout
// with "task cancelled"; the process keeps running and is killed after.
func TestWaitTimeoutCancel(t *testing.T) {
	skipIfNotLinux(t)
	prog, err := parser.Parse(`use io; use os; use task; use probe;
def p as os.Process init os.spawn(["sleep", "30"]);
def t as task of string init spawn {
    try { def r as os.Result init os.waitTimeout($p, 3600000); } catch (e) { return $e.message; }
    return "returned";
};
probe.parked("lib/os.waitTimeoutFn", 1);
task.cancel($t);
io.printf("%s;%t", task.wait($t), os.poll($p));
os.kill($p);
def r as os.Result init os.wait($p);`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	timelib.Install(in)
	Install(in)
	testslow.InstallProbe(in)
	done := make(chan error, 1)
	go func() { done <- in.Run(prog) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(testslow.Scale(15 * time.Second)):
		t.Fatal("blocked")
	}
	if buf.String() != "task cancelled;false" {
		t.Errorf("out = %q", buf.String())
	}
}

// TestWaitTimeoutNoLeak: timed-out waits leave no goroutine behind.
func TestWaitTimeoutNoLeak(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	p, err := spawnFn(ctx, []runtime.Value{stringList("sleep", "30")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = killFn(ctx, []runtime.Value{p})
		_, _ = waitFn(ctx, []runtime.Value{p})
	}()
	goruntime.GC()
	before := goruntime.NumGoroutine()
	for i := 0; i < 30; i++ {
		if _, err := waitTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(1)}); kindOf(err) != "timeout" {
			t.Fatalf("err = %v", err)
		}
	}
	if n := goruntime.NumGoroutine(); n > before {
		t.Errorf("goroutines: %d before, %d after", before, n)
	}
}

// TestSpawnStreamOptions: the zero SpawnOptions captures both streams; the modes are
// os.spawn's; a bad mode or field type is refused.
func TestSpawnStreamOptions(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	p, err := spawnFn(ctx, []runtime.Value{
		stringList("sh", "-c", "echo out; echo err >&2"),
		runtime.NamespacedStructVal(LibraryName, "SpawnOptions", nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := waitFn(ctx, []runtime.Value{p})
	if err != nil || r.Fields()[1].Value.Str() != "out\n" || r.Fields()[2].Value.Str() != "err\n" {
		t.Fatalf("zero options: %v, %v", r, err)
	}
	log := filepath.Join(t.TempDir(), "x.log")
	p, err = spawnFn(ctx, []runtime.Value{stringList("sh", "-c", "echo out; echo err >&2"), spawnOpts(log, "discard")})
	if err != nil {
		t.Fatal(err)
	}
	r, err = waitFn(ctx, []runtime.Value{p})
	if err != nil || r.Fields()[1].Value.Str() != "" || r.Fields()[2].Value.Str() != "" {
		t.Fatalf("file + discard: %v, %v", r, err)
	}
	if body, err := stdos.ReadFile(log); err != nil || string(body) != "out\n" {
		t.Errorf("log = %q, %v", body, err)
	}
	for _, c := range []struct {
		opts runtime.Value
		want string
	}{
		{spawnOpts("inhert", ""), `os.spawn: unknown stdout mode "inhert"`},
		{spawnOpts("", "discrad"), `os.spawn: unknown stderr mode "discrad"`},
		// stdout and stderr declare the default "capture" (M32.12): an
		// explicit "" is an unknown mode.
		{spawnOptsWith(runtime.StructField{Name: "stdout", Value: runtime.StringVal("")}), `os.spawn: unknown stdout mode ""`},
		{spawnOptsWith(runtime.StructField{Name: "stderr", Value: runtime.StringVal("")}), `os.spawn: unknown stderr mode ""`},
		{optsMap("stdout", "discard"), "os.spawn: options must be an os.SpawnOptions"},
	} {
		_, err := spawnFn(ctx, []runtime.Value{stringList("true"), c.opts})
		if err == nil || !strings.HasPrefix(err.Error(), c.want) {
			t.Errorf("err %v, want prefix %q", err, c.want)
		}
	}
	if _, err := spawnFn(ctx, []runtime.Value{stringList("true"), spawnOpts("", ""), spawnOpts("", "")}); err == nil ||
		!strings.Contains(err.Error(), "os.spawn expects 1 or 2 arguments (argv list, os.SpawnOptions), got 3") {
		t.Errorf("three arguments: %v", err)
	}
}

// TestCancelWakesBlockedCalls: task.cancel ends an unbounded os.wait, which
// leaves the child and its handle, and an os.run, whose child it kills. An
// exited process wins over the cancel.
func TestCancelWakesBlockedCalls(t *testing.T) {
	skipIfNotLinux(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	p, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("sleep", "30")})
	if err != nil {
		t.Fatal(err)
	}
	argv := stringList("sh", "-c", "echo $$ > "+pidFile+".new; mv "+pidFile+".new "+pidFile+"; exec sleep 30")
	for _, c := range []struct {
		name string
		fn   runtime.Builtin
		arg  runtime.Value
	}{{"os.wait", waitFn, p}, {"os.waitBytes", waitBytesFn, p}, {"os.run", runFn, argv}, {"os.runBytes", runBytesFn, argv}} {
		run := strings.HasPrefix(c.name, "os.run")
		_ = stdos.Remove(pidFile)
		ts := &runtime.TaskState{}
		done := make(chan error, 1)
		go func() {
			_, err := c.fn(runtime.BuiltinCtx{Cancel: ts}, []runtime.Value{c.arg})
			done <- err
		}()
		if run {
			for {
				if _, err := stdos.Stat(pidFile); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
		} else {
			time.Sleep(20 * time.Millisecond)
		}
		ts.RequestCancel()
		select {
		case err := <-done:
			if kindOf(err) != "cancelled" {
				t.Errorf("%s: %v, want kind cancelled", c.name, err)
			}
		case <-time.After(testslow.Scale(10 * time.Second)):
			t.Fatalf("%s did not wake", c.name)
		}
		if run {
			pid, _ := stdos.ReadFile(pidFile)
			if _, err := stdos.Stat("/proc/" + strings.TrimSpace(string(pid))); err == nil {
				t.Errorf("%s: the child still runs", c.name)
			}
		}
		if _, err := c.fn(runtime.BuiltinCtx{Cancel: ts}, []runtime.Value{c.arg}); kindOf(err) != "cancelled" {
			t.Errorf("%s in a cancelled task: %v, want kind cancelled", c.name, err)
		}
	}
	if polled, err := pollFn(runtime.BuiltinCtx{}, []runtime.Value{p}); err != nil || polled.Bool() {
		t.Errorf("the waited-for process is gone: %v, %v", polled, err)
	}
	if _, err := killFn(runtime.BuiltinCtx{}, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	if _, err := waitFn(runtime.BuiltinCtx{}, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	ts := &runtime.TaskState{}
	ts.RequestCancel()
	if _, err := waitFn(runtime.BuiltinCtx{Cancel: ts}, []runtime.Value{p}); err != nil {
		t.Errorf("os.wait on an exited process in a cancelled task: %v", err)
	}
}

// TestCancelledTaskCanReap: a cancelled task that asked a child to end can wait
// for it, so os.release finds it gone. A bounded wait keeps its bound.
func TestCancelledTaskCanReap(t *testing.T) {
	skipIfNotLinux(t)
	ts := &runtime.TaskState{}
	ts.RequestCancel()
	ctx := runtime.BuiltinCtx{Cancel: ts}
	signal := func(name string) runtime.Builtin {
		return func(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
			return signalFn(ctx, append(args, runtime.StringVal(name)))
		}
	}
	for name, stop := range map[string]runtime.Builtin{"kill": killFn, "term": signal("term"), "SIGKILL": signal("kill")} {
		p, err := spawnFn(ctx, []runtime.Value{stringList("sleep", "30")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := waitFn(ctx, []runtime.Value{p}); kindOf(err) != "cancelled" {
			t.Errorf("%s: wait for a running child: %v, want kind cancelled", name, err)
		}
		if _, err := stop(ctx, []runtime.Value{p}); err != nil {
			t.Fatal(err)
		}
		if _, err := waitFn(ctx, []runtime.Value{p}); err != nil {
			t.Errorf("%s: wait after it: %v", name, err)
		}
		if _, err := releaseFn(ctx, []runtime.Value{p}); err != nil {
			t.Errorf("%s: release: %v", name, err)
		}
	}

	ready := filepath.Join(t.TempDir(), "ready")
	p, err := spawnFn(ctx, []runtime.Value{stringList("sh", "-c", "trap '' TERM; : > "+ready+"; while :; do sleep 0.1; done")})
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := stdos.Stat(ready); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := killFn(ctx, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	if _, err := waitTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(100)}); kindOf(err) != "timeout" {
		t.Errorf("bounded wait for a child that ignores SIGTERM: %v, want kind timeout", err)
	}
	if _, err := signal("kill")(ctx, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	if _, err := waitFn(ctx, []runtime.Value{p}); err != nil {
		t.Errorf("wait after SIGKILL: %v", err)
	}
}

// TestEnvNameRules: every reader and writer refuses a name no variable can have.
func TestEnvNameRules(t *testing.T) {
	for _, name := range []string{"", "A=B", "A\x00"} {
		n := runtime.StringVal(name)
		for what, err := range map[string]error{
			"getEnv":      errOf(getEnvFn(runtime.BuiltinCtx{}, []runtime.Value{n})),
			"getEnvBytes": errOf(getEnvBytesFn(runtime.BuiltinCtx{}, []runtime.Value{n})),
			"hasEnv":      errOf(hasEnvFn(runtime.BuiltinCtx{}, []runtime.Value{n})),
			"setEnv":      errOf(setEnvFn(runtime.BuiltinCtx{}, []runtime.Value{n, n})),
			"unsetEnv":    errOf(unsetEnvFn(runtime.BuiltinCtx{}, []runtime.Value{n})),
		} {
			if err == nil {
				t.Errorf("os.%s(%q): no error", what, name)
			}
		}
	}
}

func errOf(_ runtime.Value, err error) error { return err }
