// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package fslib implements Jennifer's `fs` library: blocking
// whole-file reads and writes, filesystem metadata, directory
// operations, and buffered file handles for line-oriented reads.
//
// The library is blocking on purpose - non-blocking use composes with
// `spawn` rather than duplicating each call as a `*Async`
// variant. See docs/libraries/fs.md.
//
// Two-verbs pattern for recursion: `mkdir` / `mkdirAll` and `remove` /
// `removeAll` each ship as two names. The safe default keeps the same
// verb; the recursive form gets its own name so a code review can
// grep for it.
//
// File handles (fs.open / fs.readLine / fs.close) use the
// integer-handle pattern: `fs.File{id as int}` on the Jennifer side
// indexes into a package-scope registry of Go `*os.File` state. See
// handles.go for the registry implementation.
package fslib

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix and `use` name.
const LibraryName = "fs"

// dataKind is the kind of text read from a file that is not valid UTF-8
// (M29.21), the same kind as a refused secret (secretKind).
const dataKind = "fs"

// Install registers the fs surface with the interpreter.
func Install(in runtime.Registry) {
	// fs.Stat mirrors the fields most callers want without dragging in
	// `time.Time` (fs stays decoupled from time at the Go-package
	// level). Callers who want a time.Time for the mtime write
	// `time.fromUnixNanos($stat.mtimeNanos)` explicitly.
	in.RegisterNamespacedStruct(LibraryName, "Stat", []types.Field{
		{Name: "path", Type: types.PrimitiveType(types.TypeString)},
		{Name: "size", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "isDir", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "mtimeNanos", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "mode", Type: types.PrimitiveType(types.TypeInt)},
	})
	// fs.StatBytes is fs.Stat with the path as bytes, for fs.walkBytes: a
	// name the filesystem holds need not be UTF-8 (M29.50).
	in.RegisterNamespacedStruct(LibraryName, "StatBytes", []types.Field{
		{Name: "path", Type: types.PrimitiveType(types.TypeBytes)},
		{Name: "size", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "isDir", Type: types.PrimitiveType(types.TypeBool)},
		{Name: "mtimeNanos", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "mode", Type: types.PrimitiveType(types.TypeInt)},
	})

	// fs.File wraps an integer id into the handle registry. See
	// handles.go for the open/close/read/write/eof machinery.
	in.RegisterNamespacedStruct(LibraryName, "File", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Watcher", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Event", []types.Field{
		{Name: "path", Type: types.PrimitiveType(types.TypeString)},
		{Name: "kind", Type: types.PrimitiveType(types.TypeString)},
		{Name: "isDir", Type: types.PrimitiveType(types.TypeBool)},
	})

	// One-shot ops. Several verbs (writeString, writeBytes, readBytes)
	// are polymorphic on argument shape - the dispatcher versions live
	// in handles.go and route to the one-shot helpers below when the
	// call matches the path-based form. Only the strictly-one-shot
	// verbs (readString, appendString, appendBytes) register directly
	// here.
	in.RegisterNamespaced(LibraryName, "readString", readStringFn)
	in.RegisterNamespaced(LibraryName, "appendString", appendStringFn)
	in.RegisterNamespaced(LibraryName, "appendBytes", appendBytesFn)
	in.RegisterNamespaced(LibraryName, "writeNew", writeNewFn)
	// A key, token or password: refused unless owner-only (readsecret.go).
	in.RegisterNamespacedOwned(LibraryName, "readSecretBytes", readSecretFn)
	in.RegisterNamespaced(LibraryName, "readSecretString", readSecretStringFn)

	// Metadata.
	in.RegisterNamespaced(LibraryName, "exists", existsFn)
	in.RegisterNamespaced(LibraryName, "isFile", isFileFn)
	in.RegisterNamespaced(LibraryName, "isDir", isDirFn)
	in.RegisterNamespacedOwned(LibraryName, "stat", statFn)
	in.RegisterNamespaced(LibraryName, "realpath", realpathFn)
	in.RegisterNamespaced(LibraryName, "symlink", symlinkFn)
	in.RegisterNamespaced(LibraryName, "mkfifo", mkfifoFn)
	in.RegisterNamespaced(LibraryName, "readlink", readlinkFn)
	in.RegisterNamespaced(LibraryName, "chmod", chmodFn)
	in.RegisterNamespaced(LibraryName, "chown", chownFn)

	// Directory operations. Two verbs each for create + delete; the
	// recursive form is the second name so a code review sees which
	// call sites do the risky thing.
	in.RegisterNamespaced(LibraryName, "mkdir", mkdirFn)
	in.RegisterNamespaced(LibraryName, "mkdirAll", mkdirAllFn)
	in.RegisterNamespaced(LibraryName, "remove", removeFn)
	in.RegisterNamespaced(LibraryName, "removeAll", removeAllFn)
	in.RegisterNamespaced(LibraryName, "rename", renameFn)
	in.RegisterNamespaced(LibraryName, "syncDir", syncDirFn)
	in.RegisterNamespacedOwned(LibraryName, "list", listFn)
	in.RegisterNamespacedOwned(LibraryName, "walk", walkFn)
	in.RegisterNamespacedOwned(LibraryName, "listBytes", listBytesFn)
	in.RegisterNamespacedOwned(LibraryName, "walkBytes", walkBytesFn)

	// Temporary-entry creation (temp.go): unique name, atomic create, path
	// returned. Strict - any OS failure is a catchable error.
	in.RegisterNamespaced(LibraryName, "makeTempFile", makeTempFileFn)
	in.RegisterNamespaced(LibraryName, "makeTempDir", makeTempDirFn)

	// File-handle surface lives in handles.go.
	installHandles(in)

	// Polling filesystem watch (watch.go): fs.watch -> fs.Watcher, fs.next /
	// fs.hasEvent pull events, fs.close stops it.
	installWatch(in)
}

// takeStringArg is the boundary check for a positional string argument.
func takeStringArg(fnName string, args []Value, idx int, role string) (string, error) {
	if args[idx].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fnName, role, args[idx].Kind)
	}
	return args[idx].Str(), nil
}

// osErr is the text of an os error for a message that already names the
// path(s): Go's *os.PathError and *os.LinkError repeat the operation and the
// paths (`rename a b: permission denied`), so when every path they carry is
// one the message names, only the cause is kept (`permission denied`). An
// error about another path (an entry below a walked root, a symlink
// component) keeps its full text.
func osErr(err error, named ...string) string {
	isNamed := func(p string) bool {
		for _, n := range named {
			if p == n {
				return true
			}
		}
		return false
	}
	var pe *os.PathError
	if errors.As(err, &pe) && isNamed(pe.Path) {
		return pe.Err.Error()
	}
	var le *os.LinkError
	if errors.As(err, &le) && isNamed(le.Old) && isNamed(le.New) {
		return le.Err.Error()
	}
	return err.Error()
}

// Value type-alias keeps signatures short.
type Value = runtime.Value

// -------- One-shot reads --------

func readStringFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.readString expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.readString", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	data, err := readWhole("fs.readString", path)
	if err != nil {
		return runtime.Null(), err
	}
	s := string(data)
	if err := dataerr.Wrap(dataKind, limits.CheckUTF8("fs.readString: "+path, s)); err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(s), nil
}

func readBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.readBytes expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.readBytes", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	data, err := readWhole("fs.readBytes", path)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BytesVal(data), nil
}

// readWhole reads a whole file for readString / readBytes, capped at
// limits.MaxAllocBytes so /dev/zero, a FIFO or a multi-GB file is a catchable
// error rather than a fatal OOM. A regular file over the cap fails on its
// stat size before any read; other files fail once the cap is passed.
func readWhole(fn, path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(err, path))
	}
	defer f.Close()
	st, serr := f.Stat()
	if serr != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		// No size to go by (a FIFO, a device, a /proc file): collect in blocks,
		// so running into the cap costs the cap and not a multiple of it.
		data, err := limits.ReadAll(f, limits.MaxAllocBytes)
		if errors.Is(err, limits.ErrTooLarge) {
			return nil, wholeTooLarge(fn, path)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(err, path))
		}
		return data, nil
	}
	if st.Size() > limits.MaxAllocBytes {
		return nil, wholeTooLarge(fn, path)
	}
	// Size from the stat, with MinRead spare so ReadFrom sees EOF without
	// doubling the buffer; the cap still applies if the file grew since.
	var buf bytes.Buffer
	buf.Grow(int(st.Size()) + bytes.MinRead)
	if _, err := buf.ReadFrom(io.LimitReader(f, limits.LimitPlusOne(limits.MaxAllocBytes))); err != nil {
		return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(err, path))
	}
	if buf.Len() > limits.MaxAllocBytes {
		return nil, wholeTooLarge(fn, path)
	}
	return buf.Bytes(), nil
}

func wholeTooLarge(fn, path string) error {
	return limits.Capf("%s: %s exceeds the %d-byte limit; read it in chunks with fs.open and fs.readBytes($f, n)", fn, path, limits.MaxAllocBytes)
}

// -------- One-shot writes --------

// writePayload writes a file's content; a test seam for write failures.
var writePayload = func(f *os.File, payload []byte) error {
	_, err := f.Write(payload)
	return err
}

// writeCommon is the shared "open with these flags + write payload"
// path for the four write / append verbs. Kept in one place so the
// error strings and modes stay consistent.
func writeCommon(fnName string, path string, payload []byte, flags int) error {
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return fmt.Errorf("%s: %s: %s", fnName, path, osErr(err, path))
	}
	// what an exclusive create made, to remove it if the write fails
	made, serr := f.Stat()
	werr := writePayload(f, payload)
	// Propagate the Close error explicitly: on NFS / quota volumes the write
	// can succeed into a buffer and the flush-on-close fail, so a deferred
	// Close that dropped the error would report a truncated file as written.
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		if flags&os.O_EXCL != 0 && serr == nil {
			removeCreated(made, path)
		}
		return fmt.Errorf("%s: %s: %s", fnName, path, osErr(werr, path))
	}
	return nil
}

// removeCreated removes a file an exclusive create made when writing it
// failed, so a truncated file is not left behind to block the next try - but
// only while `path` is still that file, not one put there since.
func removeCreated(made os.FileInfo, path string) {
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(made, now) {
		return
	}
	os.Remove(path)
}

func writeStringFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.writeString expects 2 arguments (path, content), got %d", len(args))
	}
	path, err := takeStringArg("fs.writeString", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("fs.writeString: content must be string, got %s", args[1].Kind)
	}
	if err := writeCommon("fs.writeString", path, []byte(args[1].Str()), os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

// writeNewFn implements `fs.writeNew(path, content) -> null`: create `path` with
// `content` (a string or bytes), failing with a catchable error if it already
// exists. O_EXCL also refuses a symbolic link at `path` instead of following
// it, so the bytes form writes a file that cannot already be someone's link -
// one call, no window between the create and the write. The create is
// O_EXCL, so it is atomic against concurrent creators - the primitive for a
// file-based advisory lock (the winner creates the file; every other creator's
// call errors, and that error IS the lock test). Unlike a symlink lock the result
// is a normal file, so `fs.exists` / `fs.readString` see it without the
// symlink-follow surprise `fs.exists` has on a link whose target is a label.
// A write that fails (disk full, file size limit) removes the file it created,
// so no truncated file is left to block the next try.
func writeNewFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.writeNew expects 2 arguments (path, content), got %d", len(args))
	}
	path, err := takeStringArg("fs.writeNew", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	var payload []byte
	switch args[1].Kind {
	case runtime.KindString:
		payload = []byte(args[1].Str())
	case runtime.KindBytes:
		payload = args[1].Bytes()
	default:
		return runtime.Null(), fmt.Errorf("fs.writeNew: content must be string or bytes, got %s", args[1].Kind)
	}
	if err := writeCommon("fs.writeNew", path, payload, os.O_WRONLY|os.O_CREATE|os.O_EXCL); err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

func writeBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.writeBytes expects 2 arguments (path, content), got %d", len(args))
	}
	path, err := takeStringArg("fs.writeBytes", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("fs.writeBytes: content must be bytes, got %s", args[1].Kind)
	}
	if err := writeCommon("fs.writeBytes", path, args[1].Bytes(), os.O_WRONLY|os.O_CREATE|os.O_TRUNC); err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

func appendStringFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.appendString expects 2 arguments (path, content), got %d", len(args))
	}
	path, err := takeStringArg("fs.appendString", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("fs.appendString: content must be string, got %s", args[1].Kind)
	}
	if err := writeCommon("fs.appendString", path, []byte(args[1].Str()), os.O_WRONLY|os.O_CREATE|os.O_APPEND); err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

func appendBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.appendBytes expects 2 arguments (path, content), got %d", len(args))
	}
	path, err := takeStringArg("fs.appendBytes", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("fs.appendBytes: content must be bytes, got %s", args[1].Kind)
	}
	if err := writeCommon("fs.appendBytes", path, args[1].Bytes(), os.O_WRONLY|os.O_CREATE|os.O_APPEND); err != nil {
		return runtime.Null(), err
	}
	return runtime.Null(), nil
}

// -------- Metadata --------

// realpathFn resolves a path to its canonical form: made absolute (against the
// working directory) and with every symlink in the chain followed. It is the
// userland companion to the entry-script resolution the interpreter does for
// module imports, and names the file every other fs function opens for that
// path (`link/..` is the parent of the link's target) - a program locates data files beside its *real* file by
// resolving `os.ARGS[0]`, whose raw value is the invocation path (a symlink when
// the tool was installed by symlinking its entry point onto PATH). Unlike the
// interpreter's internal base-dir resolution, which falls back on error, this
// throws a catchable error when the path does not exist or cannot be resolved -
// a data-file locator wants to know.
func realpathFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.realpath expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.realpath", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	resolved, evalErr := module.EvalPath(path)
	if evalErr != nil {
		return runtime.Null(), fmt.Errorf("fs.realpath: %s: %s", path, osErr(evalErr, path))
	}
	if err := checkName("fs.realpath", path, "resolved path", resolved, ""); err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(resolved), nil
}

// symlinkFn creates a symbolic link at `linkPath` that points to `target`:
// fs.symlink(target, linkPath). The argument order mirrors `ln -s TARGET LINK`.
// `target` is stored verbatim - a relative target is resolved (by the OS) against
// the link's own directory, not the current working directory. Creating a link
// whose `linkPath` already exists is an error (os.Symlink does not replace);
// remove it first (fs.remove) to re-point. Symlinks are a Unix concept; on a
// platform or filesystem without them the OS error surfaces as a catchable error.
func symlinkFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.symlink expects 2 arguments (target, linkPath), got %d", len(args))
	}
	target, err := takeStringArg("fs.symlink", args, 0, "target")
	if err != nil {
		return runtime.Null(), err
	}
	linkPath, err := takeStringArg("fs.symlink", args, 1, "link path")
	if err != nil {
		return runtime.Null(), err
	}
	if slErr := os.Symlink(target, linkPath); slErr != nil {
		return runtime.Null(), fmt.Errorf("fs.symlink: %s -> %s: %s", linkPath, target, osErr(slErr, linkPath, target))
	}
	return runtime.Null(), nil
}

// readlinkFn returns the target a symbolic link points to, verbatim (the stored
// link text, not a fully-resolved absolute path - use fs.realpath for that):
// fs.readlink(path). A `path` that is not a symlink, or that does not exist, is a
// catchable error.
func readlinkFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.readlink expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.readlink", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	target, rlErr := os.Readlink(path)
	if rlErr != nil {
		return runtime.Null(), fmt.Errorf("fs.readlink: %s: %s", path, osErr(rlErr, path))
	}
	if err := checkName("fs.readlink", path, "link target", target, ""); err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(target), nil
}

func existsFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.exists expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.exists", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	_, statErr := os.Stat(path)
	if statErr == nil {
		return runtime.BoolVal(true), nil
	}
	if missing(statErr) {
		return runtime.BoolVal(false), nil
	}
	// Permission denied and other unusual errors get surfaced. Users
	// who want "true/false only, never error" can wrap with try/catch.
	return runtime.Null(), fmt.Errorf("fs.exists: %s: %s", path, osErr(statErr, path))
}

func isFileFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.isFile expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.isFile", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		if missing(statErr) {
			return runtime.BoolVal(false), nil
		}
		return runtime.Null(), fmt.Errorf("fs.isFile: %s: %s", path, osErr(statErr, path))
	}
	return runtime.BoolVal(info.Mode().IsRegular()), nil
}

func isDirFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.isDir expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.isDir", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		if missing(statErr) {
			return runtime.BoolVal(false), nil
		}
		return runtime.Null(), fmt.Errorf("fs.isDir: %s: %s", path, osErr(statErr, path))
	}
	return runtime.BoolVal(info.IsDir()), nil
}

// makeStat is the shared "os.FileInfo -> fs.Stat Value" conversion.
// `path` is what the caller passed in (or, for walk entries, the joined
// absolute-ish path used to reach the entry). Size is -1 for directories
// so callers can't accidentally interpret it as "empty directory."
func makeStat(fn, path string, info os.FileInfo) (Value, error) {
	// UnixNano is undefined outside about 1678..2262 and wraps silently.
	mt := info.ModTime()
	if mt.Before(minNanoTime) || mt.After(maxNanoTime) {
		return runtime.Null(), dataerr.New(dataKind, "%s: %s: modification time %s is outside the range mtimeNanos holds (years 1678 to 2262)", fn, path, mt.UTC().Format(time.RFC3339))
	}
	size := info.Size()
	if info.IsDir() {
		size = -1
	}
	return runtime.NamespacedStructVal(LibraryName, "Stat", []runtime.StructField{
		{Name: "path", Value: runtime.StringVal(path)},
		{Name: "size", Value: runtime.IntVal(size)},
		{Name: "isDir", Value: runtime.BoolVal(info.IsDir())},
		{Name: "mtimeNanos", Value: runtime.IntVal(mt.UnixNano())},
		{Name: "mode", Value: runtime.IntVal(unixMode(info.Mode()))},
	}), nil
}

// The modification times an int64 of nanoseconds since 1970 holds.
var (
	minNanoTime = time.Unix(0, math.MinInt64)
	maxNanoTime = time.Unix(0, math.MaxInt64)
)

// missing reports whether a stat error means the path does not resolve: no
// such entry, or a component of it that is not a directory (`file.txt/x`).
func missing(err error) bool {
	return os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)
}

func statFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.stat expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.stat", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		return runtime.Null(), fmt.Errorf("fs.stat: %s: %s", path, osErr(statErr, path))
	}
	return makeStat("fs.stat", path, info)
}

// chmodFn sets a file's permission bits: fs.chmod(path, mode). mode is the
// low 12 bits (rwx + setuid/setgid/sticky), e.g. 0o600 for an owner-only
// secret file - the piece the write verbs (fixed 0o644) can't express, so a
// token / key store can be tightened after writing. Rejects a mode outside
// [0, 0o7777]; any OS failure is a catchable error. Unix/Linux semantics: on
// Windows only the read-only bit is honoured (the platform target is Linux).
func chmodFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.chmod expects 2 arguments (path, mode), got %d", len(args))
	}
	path, err := takeStringArg("fs.chmod", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("fs.chmod: mode must be int, got %s", args[1].Kind)
	}
	mode := args[1].Int()
	if mode < 0 || mode > 0o7777 {
		return runtime.Null(), fmt.Errorf("fs.chmod: mode %d out of range [0, 0o7777]", mode)
	}
	if cerr := os.Chmod(path, toGoFileMode(mode)); cerr != nil {
		return runtime.Null(), fmt.Errorf("fs.chmod: %s: %s", path, osErr(cerr, path))
	}
	return runtime.Null(), nil
}

// toGoFileMode translates a Unix 12-bit mode (0o7777: rwx + setuid / setgid /
// sticky) into Go's os.FileMode, which carries the special bits as named high-bit
// flags (ModeSetuid / ModeSetgid / ModeSticky), not the raw 0o4000 / 0o2000 /
// 0o1000. os.Chmod honours only the named flags, so a straight cast would
// silently drop the special bits the docs and range check admit.
func toGoFileMode(mode int64) os.FileMode {
	m := os.FileMode(mode & 0o777)
	if mode&0o4000 != 0 {
		m |= os.ModeSetuid
	}
	if mode&0o2000 != 0 {
		m |= os.ModeSetgid
	}
	if mode&0o1000 != 0 {
		m |= os.ModeSticky
	}
	return m
}

// unixMode is the inverse of toGoFileMode: the 0o7777 Unix encoding of a Go
// FileMode's permission and special bits, so fs.stat reports the setuid / setgid
// / sticky bits fs.chmod can set (a straight Perm() masks them off).
func unixMode(m os.FileMode) int64 {
	u := int64(m.Perm())
	if m&os.ModeSetuid != 0 {
		u |= 0o4000
	}
	if m&os.ModeSetgid != 0 {
		u |= 0o2000
	}
	if m&os.ModeSticky != 0 {
		u |= 0o1000
	}
	return u
}

// chownFn sets a file's owner and group: fs.chown(path, uid, gid). A uid or gid
// of -1 leaves that id unchanged (chown(2) semantics). Linux/Unix only - on
// Windows os.Chown always fails (the platform target is Linux); typically needs
// privilege. Any OS failure is a catchable error.
// maxChownID is the largest uid/gid fs.chown accepts: the 32-bit uid_t range,
// further limited by int on 32-bit builds (os.Chown takes int).
const maxChownID = min(int64(math.MaxUint32), int64(math.MaxInt))

// chownID range-checks a uid or gid before it is narrowed to int: -1 (leave
// unchanged) through maxChownID. Without it -2 wraps to uid_t 4294967294 and,
// on 32-bit builds, 5000000000 truncates to an unrelated id.
func chownID(which string, v int64) (int, error) {
	if v < -1 || v > maxChownID {
		return 0, fmt.Errorf("fs.chown: %s %d out of range [-1, %d]", which, v, maxChownID)
	}
	return int(v), nil
}

func chownFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("fs.chown expects 3 arguments (path, uid, gid), got %d", len(args))
	}
	path, err := takeStringArg("fs.chown", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("fs.chown: uid must be int, got %s", args[1].Kind)
	}
	if args[2].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("fs.chown: gid must be int, got %s", args[2].Kind)
	}
	uid, err := chownID("uid", args[1].Int())
	if err != nil {
		return runtime.Null(), err
	}
	gid, err := chownID("gid", args[2].Int())
	if err != nil {
		return runtime.Null(), err
	}
	if cerr := os.Chown(path, uid, gid); cerr != nil {
		return runtime.Null(), fmt.Errorf("fs.chown: %s: %s", path, osErr(cerr, path))
	}
	return runtime.Null(), nil
}

// -------- Directory operations --------

func mkdirFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.mkdir expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.mkdir", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if mkErr := os.Mkdir(path, 0o755); mkErr != nil {
		return runtime.Null(), fmt.Errorf("fs.mkdir: %s: %s", path, osErr(mkErr, path))
	}
	return runtime.Null(), nil
}

func mkdirAllFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.mkdirAll expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.mkdirAll", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if mkErr := os.MkdirAll(path, 0o755); mkErr != nil {
		return runtime.Null(), fmt.Errorf("fs.mkdirAll: %s: %s", path, osErr(mkErr, path))
	}
	return runtime.Null(), nil
}

func removeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.remove expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.remove", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if rmErr := os.Remove(path); rmErr != nil {
		return runtime.Null(), fmt.Errorf("fs.remove: %s: %s", path, osErr(rmErr, path))
	}
	return runtime.Null(), nil
}

func removeAllFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.removeAll expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.removeAll", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	if rmErr := os.RemoveAll(path); rmErr != nil {
		return runtime.Null(), fmt.Errorf("fs.removeAll: %s: %s", path, osErr(rmErr, path))
	}
	return runtime.Null(), nil
}

func renameFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("fs.rename expects 2 arguments (old, new), got %d", len(args))
	}
	oldPath, err := takeStringArg("fs.rename", args, 0, "old path")
	if err != nil {
		return runtime.Null(), err
	}
	newPath, err := takeStringArg("fs.rename", args, 1, "new path")
	if err != nil {
		return runtime.Null(), err
	}
	if rnErr := os.Rename(oldPath, newPath); rnErr != nil {
		return runtime.Null(), fmt.Errorf("fs.rename: %s -> %s: %s", oldPath, newPath, osErr(rnErr, oldPath, newPath))
	}
	return runtime.Null(), nil
}

// checkName refuses a name read from the filesystem that is not valid UTF-8
// (M29.50): kind "fs", naming the entry (escaped) and the byte offset, and the
// bytes form to use instead (none for readlink / realpath).
func checkName(fn, path, what, name, instead string) error {
	off := limits.InvalidUTF8At(name)
	if off < 0 {
		return nil
	}
	hint := ""
	if instead != "" {
		hint = "; " + instead + " returns names as bytes"
	}
	return dataerr.New(dataKind, "%s: %s: %s %q is not valid UTF-8 at byte %d%s", fn, path, what, name, off, hint)
}

// maxDirEntries caps what fs.list, fs.walk and fs.watch hold of a directory or
// tree. A variable so tests can lower it.
var maxDirEntries = limits.MaxSplitParts

const readNamesBatch = 4096

// readNames returns the sorted entry names of the directory at path.
func readNames(fn, path string) ([]string, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(err, path))
	}
	defer dir.Close()
	var names []string
	for {
		// In batches: a huge directory stops at the cap, not after it is read.
		batch, err := dir.Readdirnames(readNamesBatch)
		if len(names)+len(batch) > maxDirEntries {
			return nil, limits.Capf("%s: %s holds more than %d entries", fn, path, maxDirEntries)
		}
		names = append(names, batch...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(err, path))
		}
	}
	sort.Strings(names)
	return names, nil
}

// listFn implements fs.list(path) -> list of string: the sorted entry names.
// A name that is not valid UTF-8 throws kind "fs" (fs.listBytes reads any).
func listFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.list expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.list", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	names, err := readNames("fs.list", path)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]Value, len(names))
	for i, n := range names {
		if err := checkName("fs.list", path, "entry", n, "fs.listBytes"); err != nil {
			return runtime.Null(), err
		}
		out[i] = runtime.StringVal(n)
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeString), out), nil
}

// listBytesFn implements fs.listBytes(path) -> list of bytes: fs.list with
// each name as bytes, whatever the filesystem holds.
func listBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.listBytes expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.listBytes", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	names, err := readNames("fs.listBytes", path)
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]Value, len(names))
	for i, n := range names {
		out[i] = runtime.BytesVal([]byte(n))
	}
	return runtime.ListVal(types.PrimitiveType(types.TypeBytes), out), nil
}

// walkReported maps a path under the resolved walk root back under the
// caller's original path.
func walkReported(path, walkRoot, p string) string {
	if p == walkRoot {
		return path
	}
	// filepath.Walk cleans the path of every entry, so below an unclean root
	// ("./src", ".") p does not start with it.
	if walkRoot == path {
		return p
	}
	// Not by cutting walkRoot off p: below a root of "." or "/", p does not
	// start with the root and a separator.
	rel, err := filepath.Rel(walkRoot, p)
	if err != nil {
		return p
	}
	return strings.TrimSuffix(path, string(filepath.Separator)) + string(filepath.Separator) + rel
}

// resolveRoot returns the directory or file a symlinked root points to, and
// path itself for any other root.
func resolveRoot(path string) (string, error) {
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return path, nil
	}
	return filepath.EvalSymlinks(path)
}

// walkEntry is one entry fs.walk / fs.walkBytes reports.
type walkEntry struct {
	path string
	info os.FileInfo
}

// walkTree does a depth-first walk with sorted per-directory entries.
// Skips symlinks (no follow, no report) in v1 to sidestep symlink-loop
// pitfalls. The root itself is included as the first entry so callers
// can inspect it (matches Go's `filepath.Walk` behaviour).
func walkTree(fn, path string) ([]walkEntry, error) {
	// filepath.Walk Lstats the root, so a symlinked root is seen as a symlink
	// and filtered out below, yielding an empty result instead of the tree.
	// Resolve the root (only the root) and walk the target, then report each
	// entry back under the caller's original path so a symlinked current-release
	// directory still walks and the paths read as the caller gave them.
	walkRoot, rerr := resolveRoot(path)
	if rerr != nil {
		return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(rerr, path))
	}
	var results []walkEntry
	walkErr := filepath.Walk(walkRoot, func(p string, info os.FileInfo, werr error) error {
		if werr != nil {
			// Below the root, an unreadable entry does not fail the walk
			// (like fs.watch): Walk calls back once for a directory whose
			// listing failed, with its info, so it is reported and not
			// descended into; an entry whose Lstat failed (info nil) is left
			// out. The root itself must be readable.
			if p == walkRoot {
				return werr
			}
			if info != nil && info.IsDir() {
				if len(results) >= maxDirEntries {
					return errWalkCap
				}
				results = append(results, walkEntry{walkReported(path, walkRoot, p), info})
			}
			return nil
		}
		// Skip symlinks entirely - Walk already dereferences them
		// via Lstat / Stat; we filter the result out. The resolved root is a
		// real directory now, so it is not filtered (it is reported as the first
		// entry, as documented).
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		// A list one entry per file: capped as io.readLines caps its lines,
		// so a huge tree is a catchable "limit", not memory without bound.
		if len(results) >= maxDirEntries {
			return errWalkCap
		}
		results = append(results, walkEntry{walkReported(path, walkRoot, p), info})
		return nil
	})
	if walkErr == errWalkCap {
		return nil, limits.Capf("%s: %s holds more than %d entries", fn, path, maxDirEntries)
	}
	if walkErr != nil {
		return nil, fmt.Errorf("%s: %s: %s", fn, path, osErr(walkErr, path, walkRoot))
	}
	return results, nil
}

// errWalkCap stops the walk of walkTree and scanTree at maxDirEntries entries.
var errWalkCap = errors.New("walk cap")

// walkFn implements fs.walk(path) -> list of fs.Stat. A path that is not
// valid UTF-8 throws kind "fs" (fs.walkBytes reads any).
func walkFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.walk expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.walk", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	entries, err := walkTree("fs.walk", path)
	if err != nil {
		return runtime.Null(), err
	}
	results := make([]Value, len(entries))
	for i, e := range entries {
		if err := checkName("fs.walk", path, "entry", e.path, "fs.walkBytes"); err != nil {
			return runtime.Null(), err
		}
		st, err := makeStat("fs.walk", e.path, e.info)
		if err != nil {
			return runtime.Null(), err
		}
		results[i] = st
	}
	statType := types.NamespacedStructType(LibraryName, "Stat")
	return runtime.ListVal(statType, results), nil
}

// walkBytesFn implements fs.walkBytes(path) -> list of fs.StatBytes: fs.walk
// with each path as bytes, whatever the filesystem holds.
func walkBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("fs.walkBytes expects 1 argument (path), got %d", len(args))
	}
	path, err := takeStringArg("fs.walkBytes", args, 0, "path")
	if err != nil {
		return runtime.Null(), err
	}
	entries, err := walkTree("fs.walkBytes", path)
	if err != nil {
		return runtime.Null(), err
	}
	results := make([]Value, len(entries))
	for i, e := range entries {
		st, err := makeStat("fs.walkBytes", e.path, e.info)
		if err != nil {
			return runtime.Null(), err
		}
		fields := append([]runtime.StructField(nil), st.Fields()...)
		fields[0].Value = runtime.BytesVal([]byte(e.path))
		results[i] = runtime.NamespacedStructVal(LibraryName, "StatBytes", fields)
	}
	return runtime.ListVal(types.NamespacedStructType(LibraryName, "StatBytes"), results), nil
}
