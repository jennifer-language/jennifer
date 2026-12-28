// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package oslib implements Jennifer's `os` library: host-environment
// glue. Holds constants describing the host (platform, architecture,
// line ending, argv) and a handful of functions for environment-variable
// lookup and mutation and command-line flag inspection.
//
// External programs (`os.run` / `runBytes`, `os.spawn` / `wait` /
// `waitBytes` / `poll` / `kill` / `release`) live in exec.go; signal polling in signal_unix.go.
//
// Everything here is namespaced - the user writes `os.PLATFORM`,
// `os.getEnv("HOME")`, `os.ARGS`, etc. None of these
// names are reachable bare.
//
// The Go package is named oslib to avoid colliding with Go's standard
// `os` package, which this implementation depends on.
package oslib

import (
	"fmt"
	stdos "os"
	goruntime "runtime"
	"strings"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	netlib "jennifer-lang.dev/jennifer/internal/lib/net"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the Jennifer name programs `use` to enable these names,
// and doubles as the namespace prefix.
const LibraryName = "os"

// dataKind is the kind of outside text that is not valid UTF-8: a child's
// captured output (M29.21), an environment variable, an argument (M29.50).
const dataKind = "os"

// userArgs holds the command-line arguments the user program sees. By
// convention (matches Python sys.argv, Go os.Args), index 0 is the
// script path and the rest are user-supplied arguments. The CLI sets
// this before calling Install; if it's nil at Install time we fall
// back to the interpreter's own argv so library tests work without
// any setup.
var userArgs []string

// SetUserArgs lets the CLI hand the user program's argv to the
// library before Install registers the `os.ARGS` constant. Subsequent
// calls overwrite the previous value (the CLI calls this once per
// run; tests that need a clean slate can re-set it).
func SetUserArgs(args []string) {
	userArgs = append([]string(nil), args...)
}

// Install registers the `os` library. Constants describe immutable
// per-run host facts; functions cover the operations that genuinely
// take arguments.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "getEnv", getEnvFn)
	in.RegisterNamespacedOwned(LibraryName, "getEnvBytes", getEnvBytesFn)
	in.RegisterNamespacedOwned(LibraryName, "argsBytes", argsBytesFn)
	in.RegisterNamespaced(LibraryName, "setEnv", setEnvFn)
	in.RegisterNamespaced(LibraryName, "unsetEnv", unsetEnvFn)
	in.RegisterNamespaced(LibraryName, "hasEnv", hasEnvFn)
	in.RegisterNamespaced(LibraryName, "listEnv", listEnvFn)
	in.RegisterNamespacedOwned(LibraryName, "run", runFn)
	in.RegisterNamespacedOwned(LibraryName, "runBytes", runBytesFn)
	in.RegisterNamespaced(LibraryName, "spawn", spawnFn)
	in.RegisterNamespacedOwned(LibraryName, "wait", waitFn)
	in.RegisterNamespacedOwned(LibraryName, "waitBytes", waitBytesFn)
	in.RegisterNamespacedOwned(LibraryName, "waitTimeout", waitTimeoutFn)
	in.RegisterNamespacedOwned(LibraryName, "waitBytesTimeout", waitBytesTimeoutFn)
	in.RegisterNamespaced(LibraryName, "poll", pollFn)
	in.RegisterNamespaced(LibraryName, "kill", killFn)
	in.RegisterNamespaced(LibraryName, "signal", signalFn)
	in.RegisterNamespaced(LibraryName, "release", releaseFn)
	in.RegisterNamespaced(LibraryName, "isTerminal", isTerminalFn)
	in.RegisterNamespaced(LibraryName, "cwd", cwdFn)
	in.RegisterNamespaced(LibraryName, "homeDir", homeDirFn)
	in.RegisterNamespaced(LibraryName, "tempDir", tempDirFn)
	in.RegisterNamespaced(LibraryName, "catchSignal", catchSignalFn)
	in.RegisterNamespaced(LibraryName, "gotSignal", gotSignalFn)

	in.RegisterNamespacedConst(LibraryName, "PLATFORM", runtime.StringVal(goruntime.GOOS))
	in.RegisterNamespacedConst(LibraryName, "ARCH", runtime.StringVal(goruntime.GOARCH))
	in.RegisterNamespacedConst(LibraryName, "NCPU", runtime.IntVal(int64(goruntime.NumCPU())))
	in.RegisterNamespacedConst(LibraryName, "EOL", runtime.StringVal(platformLineEnding()))
	in.RegisterNamespacedConst(LibraryName, "DIRSEP", runtime.StringVal(string(stdos.PathSeparator)))
	in.RegisterNamespacedConst(LibraryName, "PATHSEP", runtime.StringVal(string(stdos.PathListSeparator)))
	if args, err := argsConstant(); err != nil {
		in.RegisterNamespacedConstError(LibraryName, "ARGS", err)
	} else {
		in.RegisterNamespacedConst(LibraryName, "ARGS", args)
	}

	// External-program execution result/handle types.
	str := types.PrimitiveType(types.TypeString)
	in.RegisterNamespacedStruct(LibraryName, "Result", []types.Field{
		{Name: "exitCode", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "stdout", Type: str},
		{Name: "stderr", Type: str},
	})
	byt := types.PrimitiveType(types.TypeBytes)
	in.RegisterNamespacedStruct(LibraryName, "BytesResult", []types.Field{
		{Name: "exitCode", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "stdout", Type: byt},
		{Name: "stderr", Type: byt},
		{Name: "truncated", Type: types.PrimitiveType(types.TypeBool)},
	})
	// Options of spawn: where each child stream comes from or goes. stdin
	// is "null" (the default), "inherit" or a file path containing a
	// separator; a non-empty input is fed to it through a pipe instead (stdin
	// "null" only). For stdout and stderr "capture" (the
	// default) captures it for os.wait; "inherit", "discard", or a file path
	// containing a separator; "" is refused. dir is the child's working
	// directory ("" the parent's); env is set on top of the inherited
	// environment, or of an empty one with cleanEnv; group starts the child
	// as the leader of a new process group (Unix), which os.signal then
	// addresses as a whole. stdio "conn" makes stdin and stdout one socket whose
	// other end is os.Process.conn. os.SpawnOptions{} keeps os.spawn's behaviour.
	in.RegisterNamespacedStruct(LibraryName, "SpawnOptions", []types.Field{
		{Name: "stdout", Type: str, Default: `"capture"`},
		{Name: "stderr", Type: str, Default: `"capture"`},
		{Name: "dir", Type: str},
		{Name: "env", Type: types.MapType(str, str)},
		{Name: "cleanEnv", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "group", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "stdin", Type: str, Default: `"null"`},
		{Name: "input", Type: byt},
		{Name: "stdio", Type: str},
	})
	in.RegisterNamespacedStruct(LibraryName, "Process", []types.Field{
		{Name: "handle", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "pid", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "conn", Type: types.Type{Kind: types.TypeStruct, StructNS: netlib.LibraryName, StructName: "Conn"}},
	})
}

// argsConstant materialises a Jennifer `list of string` for `os.ARGS`
// from argvSource. An argument that is not valid UTF-8 makes it an error
// (kind "os", naming the argument index and byte offset), which every read of
// `os.ARGS` throws; `os.argsBytes()` returns the raw arguments.
func argsConstant() (runtime.Value, error) {
	src := argvSource()
	data := make([]runtime.Value, len(src))
	for i, a := range src {
		if off := limits.InvalidUTF8At(a); off >= 0 {
			return runtime.Null(), dataerr.New(dataKind, "os.ARGS: argument %d: invalid UTF-8 at byte %d; use os.argsBytes()", i, off)
		}
		data[i] = runtime.StringVal(a)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), data), nil
}

// argsBytesFn implements `os.argsBytes() -> list of bytes`: the arguments of
// os.ARGS as raw bytes, for a program that must take any argument.
func argsBytesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("os.argsBytes expects 0 arguments, got %d", len(args))
	}
	src := argvSource()
	data := make([]runtime.Value, len(src))
	for i, a := range src {
		data[i] = runtime.BytesVal([]byte(a))
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeBytes), data), nil
}

// getEnvFn reads an environment variable. Unset variables produce the
// empty string (no error) so callers can use `==`/`!=` against `""` to
// branch. A value that is not valid UTF-8 throws kind "os" naming the
// variable and the byte offset; os.getEnvBytes returns it raw.
func getEnvFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.getEnv expects 1 argument, got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("os.getEnv: variable name must be string, got %s", args[0].Kind)
	}
	v := stdos.Getenv(args[0].Str())
	if off := limits.InvalidUTF8At(v); off >= 0 {
		return runtime.Null(), dataerr.New(dataKind, "os.getEnv: %s: invalid UTF-8 at byte %d; use os.getEnvBytes", args[0].Str(), off)
	}
	return runtime.StringVal(v), nil
}

// getEnvBytesFn implements `os.getEnvBytes(name) -> bytes`: the variable's
// raw value, empty when it is unset (like os.getEnv; os.hasEnv tells the two
// apart).
func getEnvBytesFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.getEnvBytes expects 1 argument, got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("os.getEnvBytes: variable name must be string, got %s", args[0].Kind)
	}
	return runtime.BytesVal([]byte(stdos.Getenv(args[0].Str()))), nil
}

// setEnvFn sets an environment variable for the current process (and any
// child process it later spawns via `os.run` / `os.spawn`). Mirrors Go's
// `os.Setenv`; an invalid name (empty, or containing '=' or a NUL byte) is a
// positioned error. Returns null.
func setEnvFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("os.setEnv expects 2 arguments (name, value), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("os.setEnv: variable name must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("os.setEnv: value must be string, got %s", args[1].Kind)
	}
	if err := stdos.Setenv(args[0].Str(), args[1].Str()); err != nil {
		return runtime.Null(), fmt.Errorf("os.setEnv: %v", err)
	}
	return runtime.Null(), nil
}

// envName checks the name argument of an env builtin: a string that is a legal
// variable name (non-empty, no '=' or NUL byte), the rule os.setEnv enforces.
func envName(fn string, v runtime.Value) (string, error) {
	if v.Kind != runtime.KindString {
		return "", fmt.Errorf("%s: variable name must be string, got %s", fn, v.Kind)
	}
	if v.Str() == "" || strings.ContainsAny(v.Str(), "=\x00") {
		return "", fmt.Errorf("%s: invalid variable name %q", fn, v.Str())
	}
	return v.Str(), nil
}

// unsetEnvFn removes an environment variable from the current process (and so
// from any child it later spawns), unlike `os.setEnv(name, "")`, which leaves
// the variable set to the empty string. Removing a variable that is not set is
// a no-op. Returns null.
func unsetEnvFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.unsetEnv expects 1 argument (name), got %d", len(args))
	}
	name, err := envName("os.unsetEnv", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if err := stdos.Unsetenv(name); err != nil {
		return runtime.Null(), fmt.Errorf("os.unsetEnv: %v", err)
	}
	return runtime.Null(), nil
}

// hasEnvFn reports whether an environment variable is set, even to the empty
// string - the distinction os.getEnv (which returns "" for both) cannot make,
// so a program can save a variable's state and restore it exactly.
func hasEnvFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.hasEnv expects 1 argument (name), got %d", len(args))
	}
	name, err := envName("os.hasEnv", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	_, ok := stdos.LookupEnv(name)
	return runtime.BoolVal(ok), nil
}

// isTerminalFn implements `os.isTerminal(stream) -> bool`: is the named
// standard stream ("stdout" / "stderr" / "stdin") an interactive terminal? The
// default binary answers the real question via golang.org/x/term (already a
// dependency of the term library), so a /dev/null or /dev/zero redirect reads
// false - what an "am I interactive?" guard needs, not just a color gate.
// jennifer-tiny has no x/term and falls back to the character-device mode bit
// (right for a pty, wrong only for a non-terminal character device). Either way
// a stream that can't be introspected conservatively reports false, since the
// point of the check is to suppress a prompt or terminal escapes on anything
// that isn't an interactive terminal.
func isTerminalFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("os.isTerminal expects 1 argument (stream), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("os.isTerminal: stream must be string, got %s", args[0].Kind)
	}
	var f *stdos.File
	switch args[0].Str() {
	case "stdout":
		f = stdos.Stdout
	case "stderr":
		f = stdos.Stderr
	case "stdin":
		f = stdos.Stdin
	default:
		return runtime.Null(), fmt.Errorf("os.isTerminal: unknown stream %q; known: \"stdout\", \"stderr\", \"stdin\"", args[0].Str())
	}
	return runtime.BoolVal(isTerminalFile(f)), nil
}

// pathString returns a path the host gave as a string; one that is not valid
// UTF-8 is a data error, as for os.getEnv.
func pathString(fn, path string) (runtime.Value, error) {
	if off := limits.InvalidUTF8At(path); off >= 0 {
		return runtime.Null(), dataerr.New(dataKind, "%s: the path %q is not valid UTF-8 at byte %d", fn, path, off)
	}
	return runtime.StringVal(path), nil
}

// cwdFn implements os.cwd() -> string: the process's current working
// directory, as an absolute path. Errors only if the directory can't be
// determined (e.g. it was removed out from under the process).
func cwdFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("os.cwd expects 0 arguments, got %d", len(args))
	}
	dir, err := stdos.Getwd()
	if err != nil {
		return runtime.Null(), fmt.Errorf("os.cwd: %v", err)
	}
	return pathString("os.cwd", dir)
}

// homeDirFn implements os.homeDir() -> string: the current user's home
// directory (`$HOME` on Unix, `%USERPROFILE%` on Windows). Errors if it
// can't be resolved (the relevant variable is unset).
func homeDirFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("os.homeDir expects 0 arguments, got %d", len(args))
	}
	dir, err := stdos.UserHomeDir()
	if err != nil {
		return runtime.Null(), fmt.Errorf("os.homeDir: %v", err)
	}
	return pathString("os.homeDir", dir)
}

// tempDirFn implements os.tempDir() -> string: the directory for temporary
// files (`$TMPDIR` or `/tmp` on Unix, the `%TMP%` / `%TEMP%` location on
// Windows). The host returns a platform default when the environment variables
// are unset. The directory is not created or
// checked for existence.
func tempDirFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("os.tempDir expects 0 arguments, got %d", len(args))
	}
	return pathString("os.tempDir", stdos.TempDir())
}

// argvSource returns the arguments os.ARGS reads: the user-args set by
// SetUserArgs when present, the interpreter binary's own argv otherwise.
func argvSource() []string {
	if userArgs != nil {
		return userArgs
	}
	return stdos.Args
}

// platformLineEnding returns the conventional line terminator for the
// host. Today Jennifer is Linux-only so this always resolves to "\n";
// the switch is in place so Windows support (when cross-compile lands)
// just changes one return value.
func platformLineEnding() string {
	if goruntime.GOOS == "windows" {
		return "\r\n"
	}
	return "\n"
}
