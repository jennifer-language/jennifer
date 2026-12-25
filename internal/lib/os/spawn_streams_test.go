// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	stdos "os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/stdinbuf"
)

// "discard" is the null device itself, so nothing a child leaves running can
// lose its output to a broken pipe.
func TestSpawnDiscardIsNullDevice(t *testing.T) {
	skipIfNotLinux(t)
	path := filepath.Join(t.TempDir(), "fds")
	_, code := spawnWaitBytes(t, spawnOptsWith(
		runtime.StructField{Name: "stdout", Value: runtime.StringVal("discard")},
		runtime.StructField{Name: "stderr", Value: runtime.StringVal("discard")},
		// Read before redirecting: dash runs the last command in its own process.
	), "sh", "-c", `fds=$(readlink /proc/$$/fd/1 /proc/$$/fd/2); echo "$fds" > "$0"`, path)
	got, err := stdos.ReadFile(path)
	if err != nil || code != 0 {
		t.Fatalf("exit %d, %v", code, err)
	}
	if string(got) != "/dev/null\n/dev/null\n" {
		t.Errorf("the child's stdout and stderr are %q, want /dev/null twice", got)
	}
}

// A finished child's handle keeps the captured output once and no input.
func TestFinishedChildHoldsNoStreams(t *testing.T) {
	skipIfNotLinux(t)
	ctx := runtime.BuiltinCtx{}
	p, err := spawnFn(ctx, []runtime.Value{stringList("cat"), spawnOptsWith(inputField([]byte("hello")))})
	if err != nil {
		t.Fatal(err)
	}
	r, err := waitBytesFn(ctx, []runtime.Value{p})
	if err != nil || string(r.Fields()[1].Value.Bytes()) != "hello" {
		t.Fatalf("%v, %v", r, err)
	}
	id, _ := extractHandle("test", p)
	handlesMu.Lock()
	cmd := handles[id].cmd
	if cmd.Stdin != nil || cmd.Stdout != nil || cmd.Stderr != nil {
		t.Error("the finished child still references its streams")
	}
	handlesMu.Unlock()
	if _, err := killFn(ctx, []runtime.Value{p}); err != nil {
		t.Errorf("os.kill of a finished child: %v", err)
	}
	_, _ = releaseFn(ctx, []runtime.Value{p})
}

// stdin "inherit" is refused while bytes the child should get were read ahead,
// and works before the first read and after the last.
func TestInheritStdinAfterReadAhead(t *testing.T) {
	skipIfNotLinux(t)
	path := filepath.Join(t.TempDir(), "in")
	if err := stdos.WriteFile(path, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := stdos.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	prev := stdos.Stdin
	stdos.Stdin = f
	defer func() { stdos.Stdin = prev; stdinbuf.ResetForTest() }()
	stdinbuf.ResetForTest()

	r := stdinbuf.For(f)
	if line, err := r.ReadDelim('\n', 100); err != nil || string(line) != "one\n" {
		t.Fatalf("%q, %v", line, err)
	}
	opts := spawnOptsWith(stdinField("inherit"))
	_, err = spawnFn(runtime.BuiltinCtx{}, []runtime.Value{stringList("cat"), opts})
	if err == nil || !strings.Contains(err.Error(), "read 4 bytes of its stdin ahead") {
		t.Fatalf("spawn after a read: %v, want a refusal", err)
	}
	if _, err := r.ReadDelim('\n', 100); err != nil {
		t.Fatal(err)
	}
	if out, code := spawnWaitBytes(t, opts, "cat"); code != 0 || len(out) != 0 {
		t.Errorf("with everything read: %q, exit %d", out, code)
	}
	stdinbuf.ResetForTest()
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if out, _ := spawnWaitBytes(t, opts, "cat"); string(out) != "one\ntwo\n" {
		t.Errorf("before the first read the child got %q", out)
	}
}

// The directories the host reports are checked like os.getEnv's values.
func TestDirsInvalidUTF8(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("needs a filesystem that stores any byte in a name")
	}
	dir := filepath.Join(t.TempDir(), "d\xff")
	if err := stdos.Mkdir(dir, 0o755); err != nil {
		t.Skipf("filesystem refuses a non-UTF-8 name: %v", err)
	}
	t.Chdir(dir)
	t.Setenv("HOME", dir)
	t.Setenv("TMPDIR", dir)
	for name, fn := range map[string]runtime.Builtin{"cwd": cwdFn, "homeDir": homeDirFn, "tempDir": tempDirFn} {
		v, err := fn(runtime.BuiltinCtx{}, nil)
		if dataerr.KindOf(err) != "os" {
			t.Errorf("os.%s = %v, %v; want kind os", name, v, err)
		}
	}
}
