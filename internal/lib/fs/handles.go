// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// maxHandleRead caps a single caller-requested fs.readBytes so a huge `n` cannot
// force a multi-gigabyte up-front allocation. Read in chunks for more.
const maxHandleRead = limits.MaxAllocBytes

// maxLineBytes caps one fs.readLine line (terminator included), so a file or
// FIFO without newlines is a catchable error rather than an unbounded buffer.
const maxLineBytes = limits.MaxAllocBytes

// maxReadChars caps fs.readChars' n: at up to 4 bytes per character the
// result stays within limits.MaxAllocBytes.
const maxReadChars = limits.MaxAllocBytes / 4

// handleState holds one live file's read/write state. Line-oriented
// reads go through a bufio.Reader; writes go direct. `mode` records
// the open mode so read ops on a write-mode handle (and vice versa)
// error at the boundary rather than crashing at the syscall.
type handleState struct {
	// mu guards sticky and the bufio.Reader / *os.File I/O state against
	// concurrent use from spawned tasks (bufio.Reader is not goroutine-safe;
	// even eof's Peek races a concurrent read). Held across whole operations
	// - file I/O is short-blocking, so no deadline-interrupt concern.
	mu     sync.Mutex
	f      *os.File
	reader *bufio.Reader // populated for read/append; nil for write-only
	mode   string        // "read" | "write" | "append"
	sticky bool          // sticky EOF flag; matches io.eof semantics
	path   string        // for error messages
}

// The registry: integer id -> live state. Guarded by handlesMu so
// concurrent spawn tasks can share the map safely (though sharing a
// handle across spawns is discouraged; each spawn should open its own).
// maxOpenHandles bounds the live handle registry so a script that leaks file
// handles (opens without a matching fs.close) surfaces a catchable error instead
// of growing the registry - and hitting the OS fd limit - without bound.
const maxOpenHandles = 4096

var (
	handlesMu sync.Mutex
	handles   = map[int64]*handleState{}
	nextID    int64
)

// ResetForTest lets tests wipe the handle registry between runs so
// leaked handles from an earlier test don't leak ids into the next.
// Exported so the `_test` package can drive it; not part of the
// user-facing library surface.
func ResetForTest() {
	handlesMu.Lock()
	defer handlesMu.Unlock()
	for _, h := range handles {
		if h != nil && h.f != nil {
			_ = h.f.Close()
		}
	}
	handles = map[int64]*handleState{}
	nextID = 0
}

func installHandles(in *interpreter.Interpreter) {
	in.RegisterNamespaced(LibraryName, "open", openFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
	in.RegisterNamespaced(LibraryName, "readLine", readLineFn)
	in.RegisterNamespaced(LibraryName, "readChars", readCharsFn)
	in.RegisterNamespacedOwned(LibraryName, "readBytes", readBytesDispatchFn)
	in.RegisterNamespaced(LibraryName, "writeString", writeHandleStringFn)
	in.RegisterNamespaced(LibraryName, "writeBytes", writeHandleBytesFn)
	in.RegisterNamespaced(LibraryName, "sync", syncFn)
	in.RegisterNamespaced(LibraryName, "eof", eofFn)
	in.RegisterNamespaced(LibraryName, "seek", seekFn)
	in.RegisterNamespaced(LibraryName, "tell", tellFn)
}

// makeFile builds the Jennifer-side `fs.File{id}` value.
func makeFile(id int64) Value {
	return interpreter.NamespacedStructVal(LibraryName, "File", []interpreter.StructField{
		{Name: "id", Value: interpreter.IntVal(id)},
	})
}

// extractFileID pulls the integer id out of an `fs.File{...}` value.
// Every handle-consuming builtin routes through this to keep the
// boundary errors uniform.
func extractFileID(fnName string, v Value) (int64, error) {
	if v.Kind != interpreter.KindStruct || v.StructNS() != LibraryName || v.StructName() != "File" {
		return 0, fmt.Errorf("%s: argument must be an fs.File, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != interpreter.KindInt {
				return 0, fmt.Errorf("%s: fs.File.id is not int (got %s)", fnName, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: fs.File has no id field", fnName)
}

// resolveHandle returns the live state for an id, or a positioned
// error if the id is unknown (typical cause: use after close).
func resolveHandle(fnName string, id int64) (*handleState, error) {
	handlesMu.Lock()
	defer handlesMu.Unlock()
	h, ok := handles[id]
	if !ok {
		return nil, interpreter.KindedError("closed", fmt.Sprintf("%s: fs.File id %d is not open (already closed, or never opened)", fnName, id))
	}
	return h, nil
}

// -------- open / close --------

func openFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.open expects 2 arguments (path, mode), got %d", len(args))
	}
	path, err := takeStringArg("fs.open", args, 0, "path")
	if err != nil {
		return interpreter.Null(), err
	}
	mode, err := takeStringArg("fs.open", args, 1, "mode")
	if err != nil {
		return interpreter.Null(), err
	}
	var flag int
	switch mode {
	case "read":
		flag = os.O_RDONLY
	case "write":
		flag = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	case "append":
		flag = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	default:
		return interpreter.Null(), fmt.Errorf(`fs.open: unknown mode %q; known: "read", "write", "append"`, mode)
	}
	f, opErr := os.OpenFile(path, flag, 0o644)
	if opErr != nil {
		return interpreter.Null(), fmt.Errorf("fs.open: %s: %s", path, osErr(opErr, path))
	}
	state := &handleState{
		f:    f,
		mode: mode,
		path: path,
	}
	if mode == "read" {
		state.reader = bufio.NewReader(f)
	}
	handlesMu.Lock()
	if len(handles) >= maxOpenHandles {
		handlesMu.Unlock()
		_ = f.Close()
		return interpreter.Null(), limits.Capf("fs.open: too many open file handles (limit %d); each fs.open needs a matching fs.close", maxOpenHandles)
	}
	nextID++
	id := nextID
	handles[id] = state
	handlesMu.Unlock()
	return makeFile(id), nil
}

func closeFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("fs.close expects 1 argument (fs.File or fs.Watcher), got %d", len(args))
	}
	// Polymorphic: fs.close stops a watcher too (dispatch on the struct).
	if isWatcher(args[0]) {
		id, err := extractWatcherID("fs.close", args[0])
		if err != nil {
			return interpreter.Null(), err
		}
		if cerr := closeWatcher(id); cerr != nil {
			return interpreter.Null(), cerr
		}
		return interpreter.Null(), nil
	}
	id, err := extractFileID("fs.close", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	handlesMu.Lock()
	h, ok := handles[id]
	if !ok {
		// A second close does nothing (M29.46), so a deferred close and an
		// explicit one can both run.
		handlesMu.Unlock()
		return interpreter.Null(), nil
	}
	delete(handles, id)
	handlesMu.Unlock()
	// Closed without h.mu: a read blocked on a pipe holds it for as long as it
	// waits, and closing the file is what wakes that read (it then fails with
	// kind "closed"). os.File.Close is safe beside a read in progress.
	if h.f != nil {
		if cerr := h.f.Close(); cerr != nil {
			return interpreter.Null(), fmt.Errorf("fs.close: %s: %s", h.path, osErr(cerr, h.path))
		}
	}
	return interpreter.Null(), nil
}

// handleErr is the error of an I/O call on h: kind "closed" when fs.close
// closed the file while the call was in progress, else the OS error.
func handleErr(fn string, h *handleState, err error) error {
	if errors.Is(err, os.ErrClosed) {
		return interpreter.KindedError("closed", fmt.Sprintf("%s: %s: the file was closed", fn, h.path))
	}
	return fmt.Errorf("%s: %s: %s", fn, h.path, osErr(err, h.path))
}

// syncFn implements fs.sync(fs.File): flush the file's written data all the way
// to the storage device (fsync), not just to the OS. `close` only guarantees the
// bytes reach the kernel; `sync` is what makes them durable - the "safe to remove
// the USB stick" step. Handle stays open afterwards. Write/append handles only
// (a read handle has nothing to flush).
func syncFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("fs.sync expects 1 argument (fs.File), got %d", len(args))
	}
	id, err := extractFileID("fs.sync", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	h, err := resolveHandle("fs.sync", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireWriteMode("fs.sync", h); err != nil {
		return interpreter.Null(), err
	}
	if serr := h.f.Sync(); serr != nil {
		return interpreter.Null(), handleErr("fs.sync", h, serr)
	}
	return interpreter.Null(), nil
}

// -------- reads --------

// requireReadMode is the boundary check for the read-side handle ops.
// Write and append modes are rejected; the friendly message points at
// the corrective open call.
func requireReadMode(fnName string, h *handleState) error {
	if h.mode != "read" {
		return fmt.Errorf(`%s: fs.File %q was opened in mode %q; open with mode "read" to read`, fnName, h.path, h.mode)
	}
	return nil
}

func readLineFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("fs.readLine expects 1 argument (fs.File), got %d", len(args))
	}
	id, err := extractFileID("fs.readLine", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	h, err := resolveHandle("fs.readLine", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireReadMode("fs.readLine", h); err != nil {
		return interpreter.Null(), err
	}
	if h.sticky {
		return interpreter.Null(), fmt.Errorf("fs.readLine: %s: end of input", h.path)
	}
	raw, rerr := limits.ReadDelim(h.reader, '\n', maxLineBytes)
	if errors.Is(rerr, limits.ErrTooLarge) {
		return interpreter.Null(), limits.Capf("fs.readLine: %s: line exceeds the %d-byte limit", h.path, maxLineBytes)
	}
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return interpreter.Null(), handleErr("fs.readLine", h, rerr)
	}
	line := string(raw)
	if errors.Is(rerr, io.EOF) {
		h.sticky = true
		if line == "" {
			return interpreter.Null(), fmt.Errorf("fs.readLine: %s: end of input", h.path)
		}
		// Trailing unterminated line: return normally; next call errors.
	}
	// The line is consumed either way; the offset is within the line.
	if err := dataerr.Wrap(dataKind, limits.CheckUTF8("fs.readLine: "+h.path, line)); err != nil {
		return interpreter.Null(), err
	}
	return interpreter.StringVal(stripTrailingNewline(line)), nil
}

// stripTrailingNewline removes an LF or CRLF terminator. A CR without an LF
// after it (an unterminated last line ending in CR) is data and stays.
func stripTrailingNewline(s string) string {
	if t, ok := strings.CutSuffix(s, "\n"); ok {
		return strings.TrimSuffix(t, "\r")
	}
	return s
}

func readCharsFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.readChars expects 2 arguments (fs.File, n), got %d", len(args))
	}
	id, err := extractFileID("fs.readChars", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindInt {
		return interpreter.Null(), fmt.Errorf("fs.readChars: n must be int, got %s", args[1].Kind)
	}
	n := args[1].Int()
	if n < 0 {
		return interpreter.Null(), fmt.Errorf("fs.readChars: n must be non-negative, got %d", n)
	}
	if n > maxReadChars {
		return interpreter.Null(), limits.Capf("fs.readChars: %d exceeds the %d-character per-call limit", n, maxReadChars)
	}
	h, err := resolveHandle("fs.readChars", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireReadMode("fs.readChars", h); err != nil {
		return interpreter.Null(), err
	}
	var sb strings.Builder
	for i := int64(0); i < n; i++ {
		r, size, rerr := h.reader.ReadRune()
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				h.sticky = true
				break
			}
			return interpreter.Null(), handleErr("fs.readChars", h, rerr)
		}
		// U+FFFD with size 1 is an invalid byte; a genuine U+FFFD in the file
		// decodes with size 3 and is valid content.
		if r == utf8.RuneError && size == 1 {
			return interpreter.Null(), dataerr.New(dataKind, "fs.readChars: %s: invalid UTF-8 at byte %d", h.path, sb.Len())
		}
		sb.WriteRune(r)
	}
	return interpreter.StringVal(sb.String()), nil
}

// readBytesDispatchFn routes `fs.readBytes` to either the one-shot
// whole-file read (fslib.go: readBytesFn) or the handle-based partial
// read below, depending on the argument shape. Arity-1 with a string
// arg is the whole-file form; arity-2 with an fs.File then an int is
// the handle form. Anything else surfaces at the boundary.
func readBytesDispatchFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) == 1 {
		return readBytesFn(ctx, args)
	}
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.readBytes expects (path) for whole file or (fs.File, n) for partial read; got %d arguments", len(args))
	}
	id, err := extractFileID("fs.readBytes", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindInt {
		return interpreter.Null(), fmt.Errorf("fs.readBytes: n must be int, got %s", args[1].Kind)
	}
	n := args[1].Int()
	if n < 0 {
		return interpreter.Null(), fmt.Errorf("fs.readBytes: n must be non-negative, got %d", n)
	}
	if n > maxHandleRead {
		return interpreter.Null(), limits.Capf("fs.readBytes: %d exceeds the %d-byte per-call limit", n, maxHandleRead)
	}
	h, err := resolveHandle("fs.readBytes", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireReadMode("fs.readBytes", h); err != nil {
		return interpreter.Null(), err
	}
	// ReadN grows its buffer with the data, so a large n near EOF allocates
	// only what the file delivers.
	buf, rerr := limits.ReadN(h.reader, n, nil)
	if rerr != nil {
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			h.sticky = true
			return interpreter.BytesVal(buf), nil
		}
		return interpreter.Null(), handleErr("fs.readBytes", h, rerr)
	}
	return interpreter.BytesVal(buf), nil
}

// -------- writes --------

// requireWriteMode is the boundary check for the write-side handle ops.
func requireWriteMode(fnName string, h *handleState) error {
	if h.mode != "write" && h.mode != "append" {
		return fmt.Errorf(`%s: fs.File %q was opened in mode %q; open with mode "write" or "append" to write`, fnName, h.path, h.mode)
	}
	return nil
}

func writeHandleStringFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.writeString expects 2 arguments (fs.File or path, content), got %d", len(args))
	}
	// Disambiguate: the one-shot form takes (path, content); the
	// handle form takes (fs.File, content). Route by the first arg's
	// kind so both stay under the same name at the call site.
	if args[0].Kind == interpreter.KindString {
		return writeStringFn(interpreter.BuiltinCtx{}, args)
	}
	id, err := extractFileID("fs.writeString", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindString {
		return interpreter.Null(), fmt.Errorf("fs.writeString: content must be string, got %s", args[1].Kind)
	}
	h, err := resolveHandle("fs.writeString", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireWriteMode("fs.writeString", h); err != nil {
		return interpreter.Null(), err
	}
	if _, werr := h.f.WriteString(args[1].Str()); werr != nil {
		return interpreter.Null(), handleErr("fs.writeString", h, werr)
	}
	return interpreter.Null(), nil
}

func writeHandleBytesFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.writeBytes expects 2 arguments (fs.File or path, content), got %d", len(args))
	}
	if args[0].Kind == interpreter.KindString {
		return writeBytesFn(interpreter.BuiltinCtx{}, args)
	}
	id, err := extractFileID("fs.writeBytes", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindBytes {
		return interpreter.Null(), fmt.Errorf("fs.writeBytes: content must be bytes, got %s", args[1].Kind)
	}
	h, err := resolveHandle("fs.writeBytes", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := requireWriteMode("fs.writeBytes", h); err != nil {
		return interpreter.Null(), err
	}
	if _, werr := h.f.Write(args[1].Bytes()); werr != nil {
		return interpreter.Null(), handleErr("fs.writeBytes", h, werr)
	}
	return interpreter.Null(), nil
}

func eofFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("fs.eof expects 1 argument (fs.File), got %d", len(args))
	}
	id, err := extractFileID("fs.eof", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	h, err := resolveHandle("fs.eof", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sticky {
		return interpreter.BoolVal(true), nil
	}
	// Peek without consuming to see whether the next read would find
	// anything. When the previous read completed exactly at a newline
	// boundary the sticky flag is still false, but the underlying
	// stream has nothing left; the canonical `while (not fs.eof($f))`
	// loop needs this to be visible so it terminates.
	if h.reader != nil {
		if _, peekErr := h.reader.Peek(1); errors.Is(peekErr, io.EOF) {
			h.sticky = true
			return interpreter.BoolVal(true), nil
		}
	}
	return interpreter.BoolVal(false), nil
}

// -------- position --------

// seekFn implements fs.seek(fs.File, offset): set the position to offset bytes
// from the start. A read handle drops its read buffer and the sticky EOF flag,
// so the next readLine / readChars / readBytes / eof sees the bytes at offset;
// past the end the next read finds end of input. A write handle writes at
// offset next (past the end, the gap reads as zero bytes). An append handle
// always writes at the end, so seeking it is refused, as is a handle that
// cannot seek (a FIFO or a terminal).
func seekFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("fs.seek expects 2 arguments (fs.File, offset), got %d", len(args))
	}
	id, err := extractFileID("fs.seek", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindInt {
		return interpreter.Null(), fmt.Errorf("fs.seek: offset must be int, got %s", args[1].Kind)
	}
	off := args[1].Int()
	if off < 0 {
		return interpreter.Null(), fmt.Errorf("fs.seek: offset must be non-negative, got %d", off)
	}
	h, err := resolveHandle("fs.seek", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.mode == "append" {
		return interpreter.Null(), fmt.Errorf(`fs.seek: fs.File %q was opened in mode "append", which always writes at the end; open with mode "write" to write at an offset`, h.path)
	}
	if _, serr := h.f.Seek(off, io.SeekStart); serr != nil {
		return interpreter.Null(), handleErr("fs.seek", h, serr)
	}
	if h.reader != nil {
		h.reader.Reset(h.f)
	}
	h.sticky = false
	return interpreter.Null(), nil
}

// tellFn implements fs.tell(fs.File): the current position in bytes from the
// start. For a read handle that is the position after the bytes already
// returned (the OS offset minus what the read buffer holds); for an append
// handle it is the end of the file, where the next write goes.
func tellFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("fs.tell expects 1 argument (fs.File), got %d", len(args))
	}
	id, err := extractFileID("fs.tell", args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	h, err := resolveHandle("fs.tell", id)
	if err != nil {
		return interpreter.Null(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	whence := io.SeekCurrent
	if h.mode == "append" {
		// O_APPEND moves the offset to the end only on a write; the end is
		// where the next write lands. Writes ignore the offset, so moving
		// it there is harmless.
		whence = io.SeekEnd
	}
	pos, serr := h.f.Seek(0, whence)
	if serr != nil {
		return interpreter.Null(), handleErr("fs.tell", h, serr)
	}
	if h.reader != nil {
		pos -= int64(h.reader.Buffered())
	}
	return interpreter.IntVal(pos), nil
}
