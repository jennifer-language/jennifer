// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package oslib

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	stdos "os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	netlib "jennifer-lang.dev/jennifer/internal/lib/net"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/stdinbuf"
	"jennifer-lang.dev/jennifer/internal/types"
)

// procWaitDelay bounds how long cmd.Wait waits for a child's stdout / stderr
// pipes to close after the child process itself has exited. Without it, Wait
// blocks until every descendant that inherited the pipes exits - so os.wait
// after os.kill, and os.run of a command that backgrounds a process, hang for as
// long as a grandchild lives (forever for a daemon). The grace is generous
// enough never to truncate a normal command's own output (which flushes at
// exit), and short enough to bound the pathological case; when it fires the
// process has already reported its exit code, so the result stays valid.
const procWaitDelay = 500 * time.Millisecond

// execSupported reports whether the host's Go runtime actually
// supports `os/exec`. TinyGo (today) compiles `os/exec` but the
// underlying syscall layer panics or errors with cryptic messages
// like "files setting not implemented". The pre-check turns that
// into a friendly Jennifer-level error pointing at the build choice.
func execSupported() bool {
	return goruntime.Compiler != "tinygo"
}

func execUnsupportedErr(fnName string) error {
	return fmt.Errorf("%s: external-program execution is not supported by `jennifer-tiny` (TinyGo build; compiler=%s); use the default `jennifer` binary (`make build` produces both, or `make build-go` for just the Go binary)", fnName, goruntime.Compiler)
}

// processState holds the Go-side state for an `os.spawn`'d child.
// The Jennifer-visible `os.Process` value only carries the pid; the
// rest of the bookkeeping lives in this struct and is reached
// through the handles map keyed by pid.
// maxCaptureBytes caps the output captured per stream from a child process, so
// a verbose child can't grow the interpreter heap by its entire (possibly
// unbounded) output. Past the cap, further bytes are discarded and a marker is
// appended - the child is never blocked (Write always reports a full write).
const maxCaptureBytes = 16 << 20 // 16 MiB per stream

// capBuffer is a bytes.Buffer that stops storing past maxCaptureBytes and flags
// the truncation, so String() can append a marker.
type capBuffer struct {
	buf       bytes.Buffer
	truncated bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	room := maxCaptureBytes - c.buf.Len()
	if room <= 0 {
		c.truncated = true
		return len(p), nil // discard but don't block the child
	}
	if len(p) > room {
		c.buf.Write(p[:room])
		c.truncated = true
		return len(p), nil
	}
	return c.buf.Write(p)
}

func (c *capBuffer) String() string { return capturedText(c.buf.String(), c.truncated) }

// capturedText is the text form of a captured stream: when the cap truncated
// it, a rune the cap split is dropped (so valid UTF-8 output stays valid) and
// a marker is appended. The bytes form (os.runBytes / waitBytes) is raw as-is.
func capturedText(raw string, truncated bool) string {
	if !truncated {
		return raw
	}
	start := len(raw) - 1
	for start > 0 && start > len(raw)-utf8.UTFMax && !utf8.RuneStart(raw[start]) {
		start--
	}
	if start >= 0 && !utf8.FullRuneInString(raw[start:]) {
		raw = raw[:start]
	}
	return raw + "\n[output truncated at 16 MiB]"
}

type processState struct {
	cmd *exec.Cmd
	// stdout / stderr hold the capture buffer for a stream only when that stream
	// is captured (the default); they are nil for an inherited / discarded /
	// file-redirected stream, in which case os.wait's corresponding field is "".
	stdout *capBuffer
	stderr *capBuffer
	// outFile / errFile are the open files for a `path`-redirected stream; the
	// reaper closes them when the child exits.
	outFile  *stdos.File
	errFile  *stdos.File
	done     chan struct{} // closed when cmd.Wait() returns
	exitCode int64
	waitErr  error
	// outRaw / errRaw hold the captured bytes once the process is reaped, and
	// outTrunc / errTrunc whether the cap cut them; the reaper drains the
	// buffers into these and drops the *bytes.Buffer so a terminated handle no
	// longer pins a live growable buffer for the program's life. os.wait (text)
	// and os.waitBytes read these (idempotent, unchanged result).
	outRaw   string
	errRaw   string
	outTrunc bool
	errTrunc bool
	// group is set when the child was started as the leader of a new process
	// group (os.SpawnOptions.group); pid is its OS pid, which is then also the
	// group id that os.signal addresses.
	group bool
	pid   int
	// ending is set once the program asked the process to end (os.kill, or
	// os.signal with "term" or "kill"): a wait for it then runs to its end in a
	// cancelled task too (awaitExit).
	ending atomic.Bool
}

var (
	handlesMu sync.Mutex
	// handles is keyed by a monotonic internal id, NOT the OS pid. Keying by
	// pid would be wrong: once the reaper Wait()s a child the OS can
	// recycle its pid, so a later os.spawn would overwrite the entry and
	// os.wait / poll / kill on the old handle would hit the wrong process. A
	// never-reused id makes each os.Process refer to exactly its own child for
	// the handle's whole life. (Matches net / fs / httpd, which also hand out
	// opaque integer handles into a registry.)
	handles = map[int64]*processState{}
	nextID  int64
)

// maxProcHandles bounds the process registry so a script that leaks
// os.Process handles (spawns without os.release) surfaces a catchable error
// instead of forking children without limit. A finished handle counts until
// os.release drops it: os.wait keeps it so a repeated wait returns the result.
const maxProcHandles = 4096

// argvFromList unwraps a Jennifer `list of string` into a Go []string.
// Empty list and non-list values produce a typed error tagged with
// the caller's function name (`os.run` / `os.spawn`).
func argvFromList(fnName string, v runtime.Value) ([]string, error) {
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("%s: argv must be a list of string, got %s", fnName, v.Kind)
	}
	if len(v.List()) == 0 {
		return nil, fmt.Errorf("%s: argv must contain at least one element (the program name)", fnName)
	}
	out := make([]string, len(v.List()))
	for i, elem := range v.List() {
		if elem.Kind != runtime.KindString {
			return nil, fmt.Errorf("%s: argv[%d] must be string, got %s", fnName, i, elem.Kind)
		}
		out[i] = elem.Str()
	}
	return out, nil
}

// makeResult constructs an `os.Result{...}` Value from the captured
// streams and exit code. Used by both `os.run` (synchronous path) and
// `os.wait` (waiting on a `spawn`'d handle). Captured output that is not valid
// UTF-8 is a data error (kind dataKind) naming fnName, the stream and the byte offset; binary
// output is read with os.runBytes / waitBytes.
func makeResult(fnName string, exitCode int64, stdout, stderr string) (runtime.Value, error) {
	if err := dataerr.Wrap(dataKind, limits.CheckUTF8(fnName+": stdout", stdout)); err != nil {
		return runtime.Null(), err
	}
	if err := dataerr.Wrap(dataKind, limits.CheckUTF8(fnName+": stderr", stderr)); err != nil {
		return runtime.Null(), err
	}
	return runtime.NamespacedStructVal("os", "Result", []runtime.StructField{
		{Name: "exitCode", Value: runtime.IntVal(exitCode)},
		{Name: "stdout", Value: runtime.StringVal(stdout)},
		{Name: "stderr", Value: runtime.StringVal(stderr)},
	}), nil
}

// makeBytesResult constructs an `os.BytesResult{exitCode, stdout, stderr,
// truncated}` Value for os.runBytes / waitBytes: the captured bytes as
// written, no UTF-8 check and no truncation marker; truncated reports that the
// 16 MiB cap cut either stream.
func makeBytesResult(exitCode int64, stdout, stderr string, truncated bool) runtime.Value {
	return runtime.NamespacedStructVal("os", "BytesResult", []runtime.StructField{
		{Name: "exitCode", Value: runtime.IntVal(exitCode)},
		{Name: "stdout", Value: runtime.BytesVal([]byte(stdout))},
		{Name: "stderr", Value: runtime.BytesVal([]byte(stderr))},
		{Name: "truncated", Value: runtime.BoolVal(truncated)},
	})
}

// captureResult builds the result of fnName from captured streams: an
// os.BytesResult when asBytes, else an os.Result (UTF-8 checked, marked when
// truncated).
func captureResult(fnName string, asBytes bool, exitCode int64, out, errOut string, outTrunc, errTrunc bool) (runtime.Value, error) {
	if asBytes {
		return makeBytesResult(exitCode, out, errOut, outTrunc || errTrunc), nil
	}
	return makeResult(fnName, exitCode, capturedText(out, outTrunc), capturedText(errOut, errTrunc))
}

// makeProcess constructs an `os.Process{handle, pid}` Value. `handle` is the
// internal registry id (a monotonic, never-reused key for os.wait / poll / kill /
// release); `pid` is the real OS process id (for logging, `ps`, `/proc`, or an
// out-of-band signal). They are distinct on purpose: the OS recycles a pid once
// the child is reaped, so the registry must key on the stable handle, not the pid.
func makeProcess(handle, pid int64, conn runtime.Value) runtime.Value {
	return runtime.NamespacedStructVal("os", "Process", []runtime.StructField{
		{Name: "handle", Value: runtime.IntVal(handle)},
		{Name: "pid", Value: runtime.IntVal(pid)},
		{Name: "conn", Value: conn},
	})
}

// extractHandle pulls the registry handle out of an `os.Process` value, which
// os.wait / poll / kill / release use to find the child. A non-Process value is a
// typed runtime error; a missing field is an internal error (the struct was built
// outside this library). The OS pid field is informational only and is not used
// here (the handle, not the recyclable pid, identifies the child).
func extractHandle(fnName string, v runtime.Value) (int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != "os" || v.StructName() != "Process" {
		return 0, fmt.Errorf("%s: argument must be an os.Process, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "handle" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: os.Process.handle is not int (got %s)", fnName, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: os.Process has no handle field", fnName)
}

// stdinBytes extracts the optional `stdin` argument to os.run: a string or
// bytes value, fed to the child's standard input (which is then closed, so the
// child sees EOF). Any other kind is a typed runtime error.
func stdinBytes(fnName string, v runtime.Value) ([]byte, error) {
	switch v.Kind {
	case runtime.KindString:
		return []byte(v.Str()), nil
	case runtime.KindBytes:
		return v.Bytes(), nil
	default:
		return nil, fmt.Errorf("%s: stdin must be a string or bytes, got %s", fnName, v.Kind)
	}
}

// runFn implements `os.run(argv[, stdin]) -> os.Result`. Blocking: runs the
// command to completion and returns the captured streams and exit code as a
// single result struct. An optional second argument (a string or bytes) is
// written to the child's stdin, then closed. A non-zero exit code is NOT an
// error - the caller branches on `$result.exitCode`. Boundary failures (program
// not found, not executable, fork/exec failure) are typed runtime errors.
//
// Deadlock-free by construction: the whole stdin is buffered up front (a
// bytes.Reader) and the output is drained into the capped buffers as the child
// runs, so neither side blocks on a full pipe. Output stays capped at 16 MiB per
// stream (capBuffer).
func runFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return runCommand(ctx, "os.run", args, false)
}

// runBytesFn implements `os.runBytes(argv[, stdin]) -> os.BytesResult`: os.run
// with stdout and stderr returned as bytes (binary output, no UTF-8 check).
func runBytesFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return runCommand(ctx, "os.runBytes", args, true)
}

// runCommand is os.run (asBytes false) and os.runBytes (asBytes true).
// task.cancel kills the child, which no handle would reach, and throws.
func runCommand(ctx runtime.BuiltinCtx, fnName string, args []runtime.Value, asBytes bool) (runtime.Value, error) {
	if !execSupported() {
		return runtime.Null(), execUnsupportedErr(fnName)
	}
	if len(args) < 1 || len(args) > 2 {
		return runtime.Null(), fmt.Errorf(
			"%s expects 1 argument (argv list) or 2 (argv, stdin), got %d", fnName, len(args))
	}
	argv, err := argvFromList(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	life, stop := context.WithCancel(context.Background())
	defer stop()
	if cancelled := cancelOf(ctx); cancelled != nil {
		select {
		case <-cancelled:
			return runtime.Null(), runtime.ErrTaskCancelled()
		default:
		}
		go func() {
			select {
			case <-cancelled:
				stop()
			case <-life.Done():
			}
		}()
	}
	cmd := exec.CommandContext(life, argv[0], argv[1:]...)
	if len(args) == 2 {
		in, serr := stdinBytes(fnName, args[1])
		if serr != nil {
			return runtime.Null(), serr
		}
		cmd.Stdin = bytes.NewReader(in)
	}
	var outBuf, errBuf capBuffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	cmd.WaitDelay = procWaitDelay
	result := func(code int) (runtime.Value, error) {
		return captureResult(fnName, asBytes, int64(code), outBuf.buf.String(), errBuf.buf.String(), outBuf.truncated, errBuf.truncated)
	}
	if err := cmd.Run(); err != nil {
		if life.Err() != nil {
			return runtime.Null(), runtime.ErrTaskCancelled()
		}
		// ExitError means the process ran and reported non-zero exit;
		// that's a result, not a boundary error.
		if exitErr, ok := err.(*exec.ExitError); ok {
			return result(exitCode(exitErr.ProcessState))
		}
		// WaitDelay fired: the process exited and reported a code, but a
		// backgrounded descendant kept the pipes open past the grace. The
		// process's own result is valid - return it rather than a boundary error.
		if cmd.ProcessState != nil && errors.Is(err, exec.ErrWaitDelay) {
			return result(exitCode(cmd.ProcessState))
		}
		return runtime.Null(), fmt.Errorf("%s: %v", fnName, err)
	}
	return result(exitCode(cmd.ProcessState))
}

// checkSpawnMode accepts the stream keywords and a file path (isSpawnPath).
func checkSpawnMode(fn, which, mode string) error {
	switch mode {
	case "capture", "inherit", "discard":
		return nil
	}
	if !isSpawnPath(mode) {
		return fmt.Errorf("%s: unknown %s mode %q; known: capture, inherit, discard, or a file path containing /%s", fn, which, mode, pathHint(mode))
	}
	return nil
}

// isSpawnPath reports whether a stream mode names a file: it must contain a
// path separator ("./out.log", "/tmp/out"), so a mistyped keyword such as
// "inhert" is an error instead of a file in the working directory.
func isSpawnPath(mode string) bool {
	return strings.ContainsRune(mode, '/') || strings.ContainsRune(mode, filepath.Separator)
}

// resolveSpawnStream wires one child stream per its mode: "capture" -> an
// in-memory capture buffer (returned later by os.wait), "inherit" -> the parent's
// own stream (live on the terminal / the parent's redirect), "discard" ->
// the null device, a file path (checked by checkSpawnMode) -> that file (created,
// truncated). Returns the writer to hand exec.Cmd
// plus the capture buffer or the open file to record on the state (at most one
// of the two is non-nil).
func resolveSpawnStream(fn, which, mode string, inherit *stdos.File) (io.Writer, *capBuffer, *stdos.File, error) {
	switch mode {
	case "capture":
		b := &capBuffer{}
		return b, b, nil, nil
	case "inherit":
		return inherit, nil, nil, nil
	case "discard":
		// nil makes exec open the null device. Any other writer but a file
		// gets a pipe, which breaks when this program ends or, for what the
		// child left running, when the child does.
		return nil, nil, nil, nil
	}
	f, err := stdos.OpenFile(mode, stdos.O_WRONLY|stdos.O_CREATE|stdos.O_TRUNC, 0644)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: cannot open %s redirect file %q: %v", fn, which, mode, err)
	}
	return f, nil, f, nil
}

// sameSpawnFile reports whether path names the file f is open on, so stdout
// and stderr redirected to one file share a single descriptor (one offset)
// instead of truncating and overwriting each other.
func sameSpawnFile(f *stdos.File, path string) bool {
	if f == nil || !isSpawnPath(path) {
		return false
	}
	a, err := f.Stat()
	if err != nil {
		return false
	}
	b, err := stdos.Stat(path)
	return err == nil && stdos.SameFile(a, b)
}

// spawnFn implements `os.spawn(argv[, os.SpawnOptions]) -> os.Process`.
// Non-blocking: starts the child and returns immediately with a handle. A
// background goroutine calls cmd.Wait() and records the result; `os.wait` /
// `os.poll` consult it. Without options both streams are captured.
func spawnFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if !execSupported() {
		return runtime.Null(), execUnsupportedErr("os.spawn")
	}
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("os.spawn expects 1 or 2 arguments (argv list, os.SpawnOptions), got %d", len(args))
	}
	return spawnAs("os.spawn", args)
}

// spawnConfig is what os.spawn hands spawnProcess: each stream's mode
// (checked by checkSpawnMode and checkStdinMode) and, from os.SpawnOptions
// only, the input, the working directory, the environment and the
// process-group flag. defaultSpawnConfig is os.spawn(argv) without options:
// stdin from the null device, capture both output streams, inherit the
// parent's directory and environment, no new group.
type spawnConfig struct {
	inMode           string // "null", "inherit" or a file path
	input            []byte // fed to stdin through a pipe when non-empty (inMode "null")
	outMode, errMode string
	dir              string
	env              []string // "KEY=value" pairs set on top of the base environment
	cleanEnv         bool     // the base environment is empty instead of the parent's
	group            bool     // the child leads a new process group (Unix)
	conn             bool     // stdin and stdout are one socket, the other end os.Process.conn
}

// defaultSpawnConfig is os.SpawnOptions' defaults: stdout and stderr declare
// "capture", every other field is its zero value.
func defaultSpawnConfig() spawnConfig {
	return spawnConfig{inMode: "null", outMode: "capture", errMode: "capture"}
}

// checkStdinMode accepts os.SpawnOptions.stdin's keywords and a file path
// (isSpawnPath), as checkSpawnMode does for the output streams.
func checkStdinMode(fn, mode string) error {
	switch mode {
	case "null", "inherit":
		return nil
	}
	if !isSpawnPath(mode) {
		return fmt.Errorf("%s: unknown stdin mode %q; known: null, inherit, or a file path containing /%s", fn, mode, pathHint(mode))
	}
	return nil
}

// pathHint suggests the file-path spelling of an unknown stream mode
// (" (./out.log)"); an empty mode has none.
func pathHint(mode string) string {
	if mode == "" {
		return ""
	}
	return " (./" + mode + ")"
}

// checkInheritStdin refuses stdin "inherit" while this program holds input it
// read ahead from a pipe or a file: the child would silently start after it.
// What was typed ahead on a terminal stays with this program instead, since
// refusing would make starting an editor fail whenever a key came early.
func checkInheritStdin(fn string) error {
	n := stdinbuf.Buffered(stdos.Stdin)
	if n == 0 || isTerminalFile(stdos.Stdin) {
		return nil
	}
	return fmt.Errorf("%s: stdin \"inherit\": this program has read %d bytes of its stdin ahead, which the child would miss; start the child before the first read, or read the rest and pass it as os.SpawnOptions.input", fn, n)
}

// openSpawnStdin opens a stdin path (checked by checkStdinMode) for reading.
// A missing or unreadable file, or a directory, is an error before anything
// starts.
func openSpawnStdin(fn, path string) (*stdos.File, error) {
	f, err := stdos.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot open stdin file %q: %v", fn, path, err)
	}
	if info, serr := f.Stat(); serr != nil || info.IsDir() {
		_ = f.Close()
		if serr != nil {
			return nil, fmt.Errorf("%s: cannot open stdin file %q: %v", fn, path, serr)
		}
		return nil, fmt.Errorf("%s: stdin file %q is a directory", fn, path)
	}
	return f, nil
}

// spawnAs is spawn named fn: args holds the argv list and, optionally, an
// os.SpawnOptions: each stream's mode, the working directory, the environment
// and the process group. os.SpawnOptions{} captures both streams and inherits
// the rest, as no options do.
func spawnAs(fn string, args []runtime.Value) (runtime.Value, error) {
	argv, err := argvFromList(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if len(args) == 1 {
		return spawnProcess(fn, argv, defaultSpawnConfig())
	}
	o := args[1]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "SpawnOptions" {
		return runtime.Null(), fmt.Errorf("%s: options must be an os.SpawnOptions, got %s", fn, o.Kind)
	}
	cfg, err := spawnConfigFrom(fn, o)
	if err != nil {
		return runtime.Null(), err
	}
	return spawnProcess(fn, argv, cfg)
}

// spawnConfigFrom reads and validates an os.SpawnOptions value. A field left
// out of the literal holds its declared default ("capture" for stdout and
// stderr) or zero value, which keeps os.spawn's behaviour; an explicit ""
// stream mode is unknown.
func spawnConfigFrom(fn string, o runtime.Value) (spawnConfig, error) {
	cfg := defaultSpawnConfig()
	for _, f := range o.Fields() {
		switch f.Name {
		case "stdin", "stdout", "stderr", "dir", "stdio":
			if f.Value.Kind != runtime.KindString {
				return cfg, fmt.Errorf("%s: os.SpawnOptions.%s must be string, got %s", fn, f.Name, f.Value.Kind)
			}
			switch f.Name {
			case "stdin":
				cfg.inMode = f.Value.Str()
			case "stdout":
				cfg.outMode = f.Value.Str()
			case "stderr":
				cfg.errMode = f.Value.Str()
			case "stdio":
				switch mode := f.Value.Str(); mode {
				case "", "conn":
					cfg.conn = mode == "conn"
				default:
					return cfg, fmt.Errorf("%s: unknown stdio mode %q; known: conn", fn, mode)
				}
			default:
				cfg.dir = f.Value.Str()
			}
		case "cleanEnv", "group":
			if f.Value.Kind != runtime.KindBool {
				return cfg, fmt.Errorf("%s: os.SpawnOptions.%s must be bool, got %s", fn, f.Name, f.Value.Kind)
			}
			if f.Name == "cleanEnv" {
				cfg.cleanEnv = f.Value.Bool()
			} else {
				cfg.group = f.Value.Bool()
			}
		case "input":
			if f.Value.Kind != runtime.KindBytes {
				return cfg, fmt.Errorf("%s: os.SpawnOptions.input must be bytes, got %s", fn, f.Value.Kind)
			}
			// A copy: the child reads it after os.spawn has returned.
			cfg.input = bytes.Clone(f.Value.Bytes())
		case "env":
			env, err := spawnEnvPairs(fn, f.Value)
			if err != nil {
				return cfg, err
			}
			cfg.env = env
		}
	}
	if cfg.conn {
		def := defaultSpawnConfig()
		switch {
		case cfg.inMode != def.inMode:
			return cfg, fmt.Errorf("%s: os.SpawnOptions.stdin %q: stdio \"conn\" already sets the child's stdin", fn, cfg.inMode)
		case cfg.outMode != def.outMode:
			return cfg, fmt.Errorf("%s: os.SpawnOptions.stdout %q: stdio \"conn\" already sets the child's stdout", fn, cfg.outMode)
		case len(cfg.input) > 0:
			return cfg, fmt.Errorf("%s: os.SpawnOptions.input: with stdio \"conn\", write to the process's conn", fn)
		}
	}
	if err := checkStdinMode(fn, cfg.inMode); err != nil {
		return cfg, err
	}
	if len(cfg.input) > 0 && cfg.inMode != "null" {
		return cfg, fmt.Errorf("%s: os.SpawnOptions.input needs stdin \"null\", got stdin %q", fn, cfg.inMode)
	}
	// A child in a new process group is not the terminal's foreground group:
	// its first read from an inherited terminal stdin stops it (SIGTTIN), and
	// handing it the terminal would take it from this program. Refused always,
	// not only when stdin is a terminal, so a script behaves the same anywhere.
	if cfg.group && cfg.inMode == "inherit" {
		return cfg, fmt.Errorf("%s: os.SpawnOptions{group: true} cannot take stdin \"inherit\": a child in its own process group stops (SIGTTIN) when it reads the terminal; use stdin \"null\", a file or input", fn)
	}
	if err := checkSpawnMode(fn, "stdout", cfg.outMode); err != nil {
		return cfg, err
	}
	if err := checkSpawnMode(fn, "stderr", cfg.errMode); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// spawnEnvPairs turns os.SpawnOptions.env into "KEY=value" pairs. A key must be
// non-empty and hold no '=' or NUL; a value holds no NUL. Either would be cut or
// misread by the OS, so it is an error, not a silent truncation.
func spawnEnvPairs(fn string, m runtime.Value) ([]string, error) {
	if m.Kind == runtime.KindNull {
		return nil, nil
	}
	if m.Kind != runtime.KindMap {
		return nil, fmt.Errorf("%s: os.SpawnOptions.env must be a map of string to string, got %s", fn, m.Kind)
	}
	entries := m.Map()
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.Key.Kind != runtime.KindString || e.Value.Kind != runtime.KindString {
			return nil, fmt.Errorf("%s: os.SpawnOptions.env must be a map of string to string, got a %s key with a %s value", fn, e.Key.Kind, e.Value.Kind)
		}
		k, v := e.Key.Str(), e.Value.Str()
		switch {
		case k == "":
			return nil, fmt.Errorf("%s: os.SpawnOptions.env: empty variable name", fn)
		case strings.ContainsAny(k, "=\x00"):
			return nil, fmt.Errorf("%s: os.SpawnOptions.env: variable name %q contains '=' or NUL", fn, k)
		case strings.ContainsRune(v, 0):
			return nil, fmt.Errorf("%s: os.SpawnOptions.env: the value of %q contains NUL", fn, k)
		}
		out = append(out, k+"="+v)
	}
	return out, nil
}

// spawnProcess starts argv as cfg says and registers the handle. Everything that
// can be checked is checked before a redirect file is created, so a bad dir
// leaves no empty log file behind.
func spawnProcess(fn string, argv []string, cfg spawnConfig) (runtime.Value, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.WaitDelay = procWaitDelay
	state := &processState{cmd: cmd, done: make(chan struct{}), group: cfg.group}
	if cfg.dir != "" {
		info, serr := stdos.Stat(cfg.dir)
		switch {
		case errors.Is(serr, stdos.ErrNotExist):
			return runtime.Null(), fmt.Errorf("%s: dir %q does not exist", fn, cfg.dir)
		case serr != nil:
			return runtime.Null(), fmt.Errorf("%s: dir %q: %v", fn, cfg.dir, serr)
		case !info.IsDir():
			return runtime.Null(), fmt.Errorf("%s: dir %q is not a directory", fn, cfg.dir)
		}
		cmd.Dir = cfg.dir
	}
	if cfg.cleanEnv || len(cfg.env) > 0 {
		// A non-nil Env replaces the inherited one; exec keeps the last of
		// duplicate keys, so the env pairs appended after the base win.
		base := []string{}
		if !cfg.cleanEnv {
			base = stdos.Environ()
		}
		cmd.Env = append(base, cfg.env...)
	}
	if cfg.group {
		if err := setProcessGroup(cmd); err != nil {
			return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
		}
	}
	outMode, errMode := cfg.outMode, cfg.errMode

	// stdin first, so a missing input file leaves no output file behind. A nil
	// cmd.Stdin is the null device. A non-empty input goes through a pipe that
	// exec.Cmd fills from its own goroutine and then closes: the child may fill
	// its stdout before it reads all of its input without a deadlock, a child
	// that exits or closes stdin early ends the write without an error (exec
	// drops the EPIPE), and cmd.Wait, which the reaper runs, waits for that
	// goroutine (bounded by WaitDelay when a descendant keeps the pipe open), so
	// none is left behind and os.kill / os.waitTimeout behave as without input.
	var inFile *stdos.File
	switch {
	case len(cfg.input) > 0:
		cmd.Stdin = bytes.NewReader(cfg.input)
	case cfg.inMode == "inherit":
		if err := checkInheritStdin(fn); err != nil {
			return runtime.Null(), err
		}
		cmd.Stdin = stdos.Stdin
	case cfg.inMode != "null":
		f, ferr := openSpawnStdin(fn, cfg.inMode)
		if ferr != nil {
			return runtime.Null(), ferr
		}
		cmd.Stdin = f
		inFile = f
	}

	// Resolve each stream's destination (default: capture). On a file-open error
	// close any file already opened for the other stream, so no fd leaks.
	var outW io.Writer
	var outBuf *capBuffer
	var outFile *stdos.File
	var err error
	if !cfg.conn {
		outW, outBuf, outFile, err = resolveSpawnStream(fn, "stdout", outMode, stdos.Stdout)
		if err != nil {
			closeSpawnFiles(inFile)
			return runtime.Null(), err
		}
	}
	var errW io.Writer
	var errBuf *capBuffer
	var errFile *stdos.File
	if sameSpawnFile(outFile, errMode) {
		// One descriptor for both: exec passes the same *os.File as fd 1 and 2.
		errW = outW
	} else {
		errW, errBuf, errFile, err = resolveSpawnStream(fn, "stderr", errMode, stdos.Stderr)
		if err != nil {
			closeSpawnFiles(inFile, outFile)
			return runtime.Null(), err
		}
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	state.stdout, state.stderr = outBuf, errBuf
	state.outFile, state.errFile = outFile, errFile

	// Bound the process registry before starting the child, so a script that
	// leaks os.Process handles (spawns without os.release) fails with a
	// catchable error instead of forking without limit. Checked before Start so no
	// orphan child is left behind on overflow.
	handlesMu.Lock()
	tooMany := len(handles) >= maxProcHandles
	handlesMu.Unlock()
	if tooMany {
		closeSpawnFiles(inFile, outFile, errFile)
		return runtime.Null(), limits.Capf("%s: too many unreleased process handles (limit %d); os.release each handle once its result is read (os.wait keeps it)", fn, maxProcHandles)
	}
	conn, dropConn := netlib.NoConn(), func() {}
	if cfg.conn {
		conn, inFile, dropConn, err = netlib.ChildConn(fn)
		if err != nil {
			closeSpawnFiles(errFile)
			return runtime.Null(), err
		}
		cmd.Stdin, cmd.Stdout = inFile, inFile
	}
	if err := cmd.Start(); err != nil {
		dropConn()
		closeSpawnFiles(inFile, outFile, errFile)
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	// The child holds its own copy of the descriptor. Closing ours matters for a
	// socket: the program would not see the child close its end otherwise.
	closeSpawnFiles(inFile)
	// The real OS pid, captured now (cmd.Process is set once Start succeeds). It is
	// informational only; os.wait / poll / kill / release use the registry handle.
	pid := int64(cmd.Process.Pid)
	state.pid = cmd.Process.Pid
	handlesMu.Lock()
	nextID++
	id := nextID
	handles[id] = state
	handlesMu.Unlock()
	go func() {
		err := cmd.Wait()
		handlesMu.Lock()
		if cmd.ProcessState != nil {
			state.exitCode = int64(exitCode(cmd.ProcessState))
			// WaitDelay fired because a descendant held the pipes open past the
			// grace; the process itself exited and reported a code, so this is a
			// clean result, not a wait failure (os.wait must not report it as one).
			if errors.Is(err, exec.ErrWaitDelay) {
				err = nil
			}
		}
		state.waitErr = err
		// Drain any capture buffers into strings and drop them (idempotent
		// os.wait / waitBytes return these); close any redirect files. A nil buffer means that stream
		// was inherited / discarded / file-redirected, so its os.wait field is "".
		// Ordered before close(done) under the lock, so a waiter that unblocks on
		// <-done sees the drained strings.
		if state.stdout != nil {
			state.outRaw, state.outTrunc = state.stdout.buf.String(), state.stdout.truncated
			state.stdout = nil
		}
		if state.stderr != nil {
			state.errRaw, state.errTrunc = state.stderr.buf.String(), state.stderr.truncated
			state.stderr = nil
		}
		// The Cmd stays for os.kill; its streams would keep the input and a
		// second copy of the output alive until os.release.
		cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
		closeSpawnFiles(state.outFile, state.errFile)
		state.outFile = nil
		state.errFile = nil
		close(state.done)
		handlesMu.Unlock()
	}()
	return makeProcess(id, pid, conn), nil
}

// closeSpawnFiles closes any non-nil redirect files (ignoring errors - the child
// is done or never started, and a close error on a log file is not worth failing
// the call over).
func closeSpawnFiles(files ...*stdos.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

// waitFn implements `os.wait(p) -> os.Result`. Blocks until the
// process terminates, then returns the captured streams and exit
// code. Subsequent calls on the same handle return the same result
// (idempotent). task.cancel wakes it with "task cancelled"; the process and
// its handle stay.
func waitFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return waitProcess(ctx, "os.wait", args, false, false)
}

// waitBytesFn implements `os.waitBytes(p) -> os.BytesResult`: os.wait with
// the captured streams as bytes. Either form may read the same handle.
func waitBytesFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return waitProcess(ctx, "os.waitBytes", args, true, false)
}

// waitTimeoutFn implements `os.waitTimeout(p, ms) -> os.Result`: os.wait
// bounded by a millisecond deadline. When the process has not exited in time
// it throws kind "timeout" and leaves the process running; a later wait (or
// os.kill) still works. ms 0 polls. task.cancel wakes it with "task cancelled".
func waitTimeoutFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return waitProcess(ctx, "os.waitTimeout", args, false, true)
}

// waitBytesTimeoutFn implements `os.waitBytesTimeout(p, ms) ->
// os.BytesResult`: os.waitTimeout with the captured streams as bytes.
func waitBytesTimeoutFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return waitProcess(ctx, "os.waitBytesTimeout", args, true, true)
}

// maxTimeoutMillis is the largest ms a time.Duration holds.
const maxTimeoutMillis = int64(math.MaxInt64) / int64(time.Millisecond)

// waitProcess is os.wait / os.waitBytes and, with bounded, their xTimeout
// forms, which take a second argument ms (0 to maxTimeoutMillis; 0 polls).
func waitProcess(ctx runtime.BuiltinCtx, fnName string, args []runtime.Value, asBytes, bounded bool) (runtime.Value, error) {
	if !bounded && len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (process handle), got %d", fnName, len(args))
	}
	if bounded && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (process handle, ms), got %d", fnName, len(args))
	}
	handle, err := extractHandle(fnName, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	ms := int64(-1)
	if bounded {
		if args[1].Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("%s: ms must be int, got %s", fnName, args[1].Kind)
		}
		ms = args[1].Int()
		if ms < 0 || ms > maxTimeoutMillis {
			return runtime.Null(), fmt.Errorf("%s: ms must be 0 to %d, got %d", fnName, maxTimeoutMillis, ms)
		}
	}
	handlesMu.Lock()
	state, ok := handles[handle]
	handlesMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("%s: unknown process handle (%d): already released, or never spawned", fnName, handle))
	}
	if err := awaitExit(ctx, fnName, state, ms); err != nil {
		return runtime.Null(), err
	}
	// A non-ExitError from cmd.Wait (a stdout/stderr pipe-copy failure, say)
	// means the process didn't cleanly report an exit code - surfacing exit 0
	// with partial output would be reporting success where there was none.
	handlesMu.Lock()
	werr := state.waitErr
	handlesMu.Unlock()
	if werr != nil {
		if _, isExit := werr.(*exec.ExitError); !isExit {
			return runtime.Null(), fmt.Errorf("%s: process did not complete cleanly: %v", fnName, werr)
		}
	}
	// The reaper has drained the buffers into outRaw / errRaw by the time
	// done is closed, so read those (stdout / stderr are now nil). The handle
	// stays in the registry so os.wait / os.poll remain idempotent; a
	// long-running spawner drops handles it is done with via os.release.
	return captureResult(fnName, asBytes, state.exitCode, state.outRaw, state.errRaw, state.outTrunc, state.errTrunc)
}

// cancelOf is the caller's cancel signal, nil (which never fires) in a deferred
// call: the cleanup of a cancelled task runs to its end.
func cancelOf(ctx runtime.BuiltinCtx) <-chan struct{} {
	if ctx.Deferring {
		return nil
	}
	return ctx.Cancel.CancelSignal()
}

// awaitExit waits up to ms (-1: without a limit) for the process to exit: nil
// once it has, a "timeout" error when ms pass first (the process keeps
// running), "task cancelled" when task.cancel fires first. An exited process
// wins over a ready timer or cancel, so ms 0 on a finished process always
// returns it. A cancel does not end the wait for a process that was asked to end:
// that is the cleanup of a cancelled task, which has to see it gone before
// os.release.
func awaitExit(ctx runtime.BuiltinCtx, fnName string, state *processState, ms int64) error {
	select {
	case <-state.done:
		return nil
	default:
	}
	var passed <-chan time.Time
	if ms >= 0 {
		timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer timer.Stop()
		passed = timer.C
	}
	select {
	case <-state.done:
		return nil
	case <-passed:
	case <-cancelOf(ctx):
		if state.ending.Load() {
			select {
			case <-state.done:
				return nil
			case <-passed:
			}
			break
		}
		select {
		case <-state.done:
			return nil
		default:
		}
		return runtime.ErrTaskCancelled()
	}
	select {
	case <-state.done:
		return nil
	default:
	}
	return runtime.KindedError("timeout", fmt.Sprintf("%s: the process did not exit within %d ms", fnName, ms))
}

// releaseFn implements `os.release(p) -> bool`. Drops the process handle from
// the registry, freeing its captured output. The process must have finished
// (os.wait / os.poll true); releasing a live handle is an error. Returns
// whether the handle existed. A server spawning a child per job calls this once
// it has read the result, so the registry does not grow without bound.
func releaseFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.release expects 1 argument (process handle), got %d", len(args))
	}
	handle, err := extractHandle("os.release", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	handlesMu.Lock()
	defer handlesMu.Unlock()
	state, ok := handles[handle]
	if !ok {
		return runtime.BoolVal(false), nil
	}
	select {
	case <-state.done:
		delete(handles, handle)
		return runtime.BoolVal(true), nil
	default:
		return runtime.Null(), fmt.Errorf("os.release: process is still running (wait or kill it first)")
	}
}

// pollFn implements `os.poll(p) -> bool`. Pure predicate, no side
// effects: true if and only if a following `os.wait` would return
// immediately.
func pollFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.poll expects 1 argument (process handle), got %d", len(args))
	}
	handle, err := extractHandle("os.poll", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	handlesMu.Lock()
	state, ok := handles[handle]
	handlesMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("os.poll: unknown process handle (%d): already released, or never spawned", handle))
	}
	select {
	case <-state.done:
		return runtime.BoolVal(true), nil
	default:
		return runtime.BoolVal(false), nil
	}
}

// killFn implements `os.kill(p)`. Sends SIGTERM to the child only, even for a
// child that leads a process group; it is os.signal(p, "term") for a child
// spawned without group. A subsequent `os.wait` returns whatever the OS reports
// for the terminated process.
func killFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.kill expects 1 argument (process handle), got %d", len(args))
	}
	handle, err := extractHandle("os.kill", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	handlesMu.Lock()
	state, ok := handles[handle]
	handlesMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("os.kill: unknown process handle (%d): already released, or never spawned", handle))
	}
	if state.cmd.Process == nil {
		return runtime.Null(), fmt.Errorf("os.kill: process has no live OS handle")
	}
	if err := terminateProcess(state.cmd.Process); err != nil {
		// "process already finished" is a benign race - the wait
		// goroutine just hasn't recorded yet. Surface as a no-op.
		if err != stdos.ErrProcessDone {
			return runtime.Null(), fmt.Errorf("os.kill: %v", err)
		}
	}
	state.ending.Store(true)
	return runtime.Null(), nil
}

// sendSignalNames are the names os.signal accepts, in the lowercase,
// SIG-less spelling of os.catchSignal. Which of them a platform can deliver is
// up to signalChild / signalGroup (procgroup_*.go).
var sendSignalNames = []string{"term", "kill", "int", "hup", "quit", "usr1", "usr2"}

// signalFn implements `os.signal(p, name)`: send a signal to a spawned child.
// For a child spawned with os.SpawnOptions{group: true} it goes to the whole
// process group (kill(-pgid)), so a shell's background children receive it
// too; otherwise to the child alone. A child that has exited is not signalled
// and that is no error. A group is signalled even after its leader exited,
// since other members keep the group alive; a group with no member left is no
// error either.
func signalFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "os.signal"
	if !execSupported() {
		return runtime.Null(), execUnsupportedErr(fn)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (os.Process, signal name), got %d", fn, len(args))
	}
	handle, err := extractHandle(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: signal name must be string, got %s", fn, args[1].Kind)
	}
	name := args[1].Str()
	known := false
	for _, n := range sendSignalNames {
		known = known || n == name
	}
	if !known {
		return runtime.Null(), fmt.Errorf("%s: unknown signal %q; known: \"%s\"", fn, name, strings.Join(sendSignalNames, `", "`))
	}
	handlesMu.Lock()
	state, ok := handles[handle]
	handlesMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("%s: unknown process handle (%d): already released, or never spawned", fn, handle))
	}
	if state.group {
		if err := signalGroup(state.pid, name); err != nil {
			return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
		}
		if name == "kill" || name == "term" {
			state.ending.Store(true)
		}
		return runtime.Null(), nil
	}
	select {
	case <-state.done:
		return runtime.Null(), nil
	default:
	}
	if err := signalChild(state.cmd.Process, name); err != nil && !errors.Is(err, stdos.ErrProcessDone) {
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	if name == "kill" || name == "term" {
		state.ending.Store(true)
	}
	return runtime.Null(), nil
}

// terminateProcess asks a child to stop, portably. On Unix it sends SIGTERM
// and then SIGCONT, so a stopped child (SIGTSTP, SIGTTIN) acts on it;
// on Windows, which supports only Kill/Interrupt through Process.Signal, it
// falls back to Process.Kill so os.kill isn't a silent no-op.
func terminateProcess(p *stdos.Process) error {
	if goruntime.GOOS == "windows" {
		return p.Kill()
	}
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	return continueChild(p)
}

// parser import for the package - used in oslib.go's Install for
// struct field types. Re-exported here so go build doesn't drop the
// import when oslib.go is the only consumer.
var _ = types.PrimitiveType
