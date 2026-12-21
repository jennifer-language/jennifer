// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"bytes"
	stdos "os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// M32.34: os.SpawnOptions.stdin and input.

func stdinField(mode string) runtime.StructField {
	return runtime.StructField{Name: "stdin", Value: runtime.StringVal(mode)}
}

func inputField(b []byte) runtime.StructField {
	return runtime.StructField{Name: "input", Value: runtime.BytesVal(b)}
}

// spawnWaitBytes spawns argv with opts and returns os.waitBytes' stdout and
// exit code.
func spawnWaitBytes(t *testing.T, opts runtime.Value, argv ...string) ([]byte, int64) {
	t.Helper()
	ctx := runtime.BuiltinCtx{}
	p, err := spawnFn(ctx, []runtime.Value{stringList(argv...), opts})
	if err != nil {
		t.Fatal(err)
	}
	r, err := waitBytesFn(ctx, []runtime.Value{p})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = releaseFn(ctx, []runtime.Value{p})
	return r.Fields()[1].Value.Bytes(), r.Fields()[0].Value.Int()
}

// TestSpawnInputLarge: cat echoes several MiB of input while its output is
// captured, so the writer and the child's full stdout pipe do not deadlock.
func TestSpawnInputLarge(t *testing.T) {
	skipIfNotLinux(t)
	in := bytes.Repeat([]byte("0123456789abcdef"), 6<<20/16)
	in[0], in[len(in)-1] = 0xff, 0x00
	done := make(chan struct{})
	var out []byte
	var code int64
	go func() {
		defer close(done)
		out, code = spawnWaitBytes(t, spawnOptsWith(inputField(in)), "cat")
	}()
	select {
	case <-done:
	case <-time.After(testslow.Scale(20 * time.Second)):
		t.Fatal("cat with 6 MiB of input blocked")
	}
	if code != 0 || !bytes.Equal(out, in) {
		t.Fatalf("exit %d, %d bytes back of %d", code, len(out), len(in))
	}
}

// TestSpawnInputWaitTimeout: input with a child that reads 3 bytes of it and
// then never reads again: waitTimeout throws "timeout", os.kill ends the child,
// os.wait returns, and the writer leaves no goroutine behind.
func TestSpawnInputWaitTimeout(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	head := filepath.Join(t.TempDir(), "head")
	goruntime.GC()
	before := goruntime.NumGoroutine()
	in := bytes.Repeat([]byte("abc"), 4<<20/3)
	p, err := spawnFn(ctx, []runtime.Value{stringList("sh", "-c", "head -c 3 >"+head+"; exec sleep 30"), spawnOptsWith(inputField(in))})
	if err != nil {
		t.Fatal(err)
	}
	// The child got its input before the deadline.
	deadline := time.Now().Add(testslow.Scale(5 * time.Second))
	for {
		if b, _ := stdos.ReadFile(head); string(b) == "abc" {
			break
		}
		if time.Now().After(deadline) {
			b, _ := stdos.ReadFile(head)
			_, _ = killFn(ctx, []runtime.Value{p})
			t.Fatalf("the child read %q of its input, want \"abc\"", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := waitTimeoutFn(ctx, []runtime.Value{p, runtime.IntVal(50)}); kindOf(err) != "timeout" {
		t.Fatalf("err = %v (kind %q), want a timeout", err, kindOf(err))
	}
	if _, err := killFn(ctx, []runtime.Value{p}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := waitFn(ctx, []runtime.Value{p})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("os.wait after os.kill: %v", err)
		}
	case <-time.After(testslow.Scale(10 * time.Second)):
		t.Fatal("os.wait after os.kill blocked on the input writer")
	}
	_, _ = releaseFn(ctx, []runtime.Value{p})
	deadline = time.Now().Add(testslow.Scale(5 * time.Second))
	for goruntime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := goruntime.NumGoroutine(); n > before {
		t.Errorf("goroutines: %d before, %d after", before, n)
	}
}

// TestSpawnInputChildExitsEarly: a child that exits, or closes its stdin,
// before reading all its input ends the write without an error.
func TestSpawnInputChildExitsEarly(t *testing.T) {
	skipIfNotLinux(t)
	in := bytes.Repeat([]byte("x"), 4<<20)
	if out, code := spawnWaitBytes(t, spawnOptsWith(inputField(in)), "sh", "-c", "exit 3"); code != 3 || len(out) != 0 {
		t.Errorf("exit 3: exit %d, out %q", code, out)
	}
	if out, code := spawnWaitBytes(t, spawnOptsWith(inputField(in)), "head", "-c", "2"); code != 0 || string(out) != "xx" {
		t.Errorf("head -c 2: exit %d, out %q", code, out)
	}
	if out, code := spawnWaitBytes(t, spawnOptsWith(inputField(in)), "sh", "-c", "exec 0<&-; sleep 0.1; echo ok"); code != 0 || string(out) != "ok\n" {
		t.Errorf("closed stdin: exit %d, out %q", code, out)
	}
}

// TestSpawnStdinFile: a path as stdin is read by the child.
func TestSpawnStdinFile(t *testing.T) {
	skipIfNotLinux(t)
	in := filepath.Join(t.TempDir(), "job.sh")
	if err := stdos.WriteFile(in, []byte("echo from file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, code := spawnWaitBytes(t, spawnOptsWith(stdinField(in)), "sh"); code != 0 || string(out) != "from file\n" {
		t.Errorf("exit %d, out %q", code, out)
	}
}

// TestSpawnStdinInheritAndNull: "inherit" hands the child the parent's stdin;
// "null", and options naming neither new field, give it the null device.
func TestSpawnStdinInheritAndNull(t *testing.T) {
	skipIfNotLinux(t)
	path := filepath.Join(t.TempDir(), "in")
	if err := stdos.WriteFile(path, []byte("parent stdin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := stdos.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	saved := stdos.Stdin
	stdos.Stdin = f
	defer func() { stdos.Stdin = saved }()
	if out, _ := spawnWaitBytes(t, spawnOptsWith(stdinField("inherit")), "cat"); string(out) != "parent stdin\n" {
		t.Errorf("inherit: out %q", out)
	}
	for _, opts := range []runtime.Value{
		spawnOptsWith(stdinField("null")),
		spawnOptsWith(),
		spawnOptsWith(inputField(nil)),
	} {
		if out, code := spawnWaitBytes(t, opts, "sh", "-c", "cat; readlink /proc/self/fd/0"); code != 0 || string(out) != "/dev/null\n" {
			t.Errorf("%v: exit %d, out %q", opts, code, out)
		}
	}
}

// TestSpawnStdinRefused: a missing file, a directory, an unknown value ("" too),
// input with a stdin other than "null", and wrong field types are refused as
// "runtime" before anything starts or any output file is created.
func TestSpawnStdinRefused(t *testing.T) {
	skipIfNotLinux(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "out.log")
	file := filepath.Join(dir, "in")
	if err := stdos.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := runtime.StructField{Name: "stdout", Value: runtime.StringVal(log)}
	for _, c := range []struct {
		fields []runtime.StructField
		want   string
	}{
		{[]runtime.StructField{stdinField(filepath.Join(dir, "missing")), out}, `os.spawn: cannot open stdin file "` + filepath.Join(dir, "missing") + `"`},
		{[]runtime.StructField{stdinField(dir), out}, `os.spawn: stdin file "` + dir + `" is a directory`},
		{[]runtime.StructField{stdinField("inhert"), out}, `os.spawn: unknown stdin mode "inhert"`},
		{[]runtime.StructField{stdinField(""), out}, `os.spawn: unknown stdin mode ""`},
		{[]runtime.StructField{stdinField(file), inputField([]byte("x")), out}, `os.spawn: os.SpawnOptions.input needs stdin "null", got stdin "` + file + `"`},
		{[]runtime.StructField{stdinField("inherit"), inputField([]byte("x")), out}, `os.spawn: os.SpawnOptions.input needs stdin "null", got stdin "inherit"`},
		{[]runtime.StructField{{Name: "stdin", Value: runtime.IntVal(0)}}, "os.spawn: os.SpawnOptions.stdin must be string, got int"},
		{[]runtime.StructField{{Name: "input", Value: runtime.StringVal("x")}}, "os.spawn: os.SpawnOptions.input must be bytes, got string"},
	} {
		_, err := spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("touch", filepath.Join(dir, "started")), spawnOptsWith(c.fields...)})
		if err == nil || !strings.HasPrefix(err.Error(), c.want) || kindOf(err) != "" {
			t.Errorf("err %v (kind %q), want runtime %q", err, kindOf(err), c.want)
		}
	}
	for _, p := range []string{log, filepath.Join(dir, "started")} {
		if _, err := stdos.Stat(p); err == nil {
			t.Errorf("a refused spawn created %s", p)
		}
	}
}

// TestSpawnInputLiteral: from Jennifer, a literal naming input feeds the child,
// and one naming neither new field keeps the null stdin.
func TestSpawnInputLiteral(t *testing.T) {
	skipIfNotLinux(t)
	prog, err := parser.Parse(`use io; use os;
def b as bytes;
$b[] = 104; $b[] = 105;
def p as os.Process init os.spawn(["cat"], os.SpawnOptions{input: $b});
def r as os.Result init os.waitTimeout($p, 10000);
def q as os.Process init os.spawn(["sh", "-c", "cat; readlink /proc/self/fd/0"], os.SpawnOptions{stderr: "discard"});
def s as os.Result init os.waitTimeout($q, 10000);
io.printf("%s;%s", $r.stdout, $s.stdout);`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	if buf.String() != "hi;/dev/null\n" {
		t.Errorf("out = %q", buf.String())
	}
}
