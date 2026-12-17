// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package compresslib is the `compress` library: byte-stream compression
// (gzip / zlib / raw DEFLATE), `bytes` in / `bytes` out, plus streaming
// compression via the integer-handle pattern `hash` uses (`compress.Stream
// {id}`). The algorithm is a string first argument, matching
// `hash.compute("sha256", b)` / `crc.compute("crc32", b)`; the `pack` /
// `unpack` verbs pair with `archive`'s (streams here, file bundles there).
// Distinct from `encoding` (reversible representation like base64); this is
// entropy-based size reduction. Backed by Go's TinyGo-clean compress/*
// packages.
package compresslib

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// dataKind is the error kind for input unpack cannot decompress: a bad
// header, corrupt or truncated data, a checksum mismatch. Misuse (wrong
// arguments, an unknown algorithm or level) stays "runtime".
const dataKind = "compress"

// maxDecompressed is unpack's default output cap, so a small "zip bomb" input
// cannot expand to gigabytes in memory: limits.MaxAllocBytes (256 MiB, 32 MiB
// on jennifer-tiny). A caller lowers (or raises) it with unpack's
// UnpackOptions.maxBytes.
const maxDecompressed = limits.MaxAllocBytes

// maxDeflateRatio bounds how far DEFLATE can expand its input (about 1032:1), so
// a forged gzip size trailer cannot make unpack preallocate more than the input
// could produce.
const maxDeflateRatio = 1032

// capError marks an output-cap breach so unpack can raise it as
// Error{kind: "limit"}, as archive does, rather than a generic runtime error.
type capError struct{ limit int64 }

func (e *capError) Error() string {
	return fmt.Sprintf("decompressed size exceeds the %d-byte limit", e.limit)
}

// readCapped reads r fully but stops one byte past limit and errors rather
// than allocating without bound.
// A limit of MaxInt64 reads to EOF (limits.ReadAll saturates the +1). hint is
// the expected output size (0 = unknown): the first min(hint, limit) bytes go
// into one buffer of that size, avoiding io.ReadAll's doubling copies; a wrong
// hint costs only that allocation.
func readCapped(r io.Reader, limit, hint int64) ([]byte, error) {
	var head []byte
	if hint > 0 {
		head = make([]byte, min(hint, limit))
		k := 0
		for k < len(head) {
			m, err := r.Read(head[k:])
			k += m
			if err == io.EOF {
				return head[:k], nil
			}
			if err != nil {
				return nil, err
			}
		}
		limit -= int64(k)
	}
	data, err := limits.ReadAll(r, limit)
	if errors.Is(err, limits.ErrTooLarge) {
		return nil, &capError{limit + int64(len(head))}
	}
	if err != nil {
		return nil, err
	}
	if head == nil {
		return data, nil
	}
	return append(head, data...), nil
}

// gzipSizeHint reads the ISIZE trailer of a gzip member (the uncompressed size
// mod 2^32) as a preallocation hint, bounded by what the input can expand to.
// 0 when unknown.
func gzipSizeHint(b []byte) int64 {
	if len(b) < 18 { // 10-byte header + 8-byte trailer
		return 0
	}
	n := int64(binary.LittleEndian.Uint32(b[len(b)-4:]))
	return min(n, int64(len(b))*maxDeflateRatio, limits.MaxAllocBytes)
}

// LibraryName is the namespace prefix (`compress.`) and the `use` name.
const LibraryName = "compress"

// levelList / algoList are the rendered known-value strings for error messages.
const (
	levelList = `"fast", "default", "best"`
	algoList  = `"gzip", "zlib", "deflate", "lzw"`
)

// compStream is one live streaming compressor: the algorithm's writer feeding
// an in-memory buffer. finalize closes the writer (flushing the trailer) and
// returns the buffer.
type compStream struct {
	mu  sync.Mutex // guards w/buf: spawned tasks sharing one handle must not race
	w   io.WriteCloser
	buf *bytes.Buffer
}

// streams holds live streaming state keyed by integer handle; finalize removes
// the entry so a later call errors. Mirrors hash's registry; a mutex guards it
// so two spawned tasks opening streams don't corrupt the map.
// maxStreams bounds the live stream registry so a script that leaks streams
// (opens without a matching finalize / discard) surfaces a catchable error
// instead of growing the in-memory registry without limit. Each stream holds a
// DEFLATE compressor of up to about streamCost bytes, so the cap keeps leaked
// compressors within limits.MaxAllocBytes: 256 streams, 32 on jennifer-tiny.
const (
	streamCost = 1 << 20
	maxStreams = limits.MaxAllocBytes / streamCost
)

var (
	streamsMu sync.Mutex
	streams   = map[int64]*compStream{}
	nextID    int64
)

// Install registers the compress surface.
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Stream", []types.Field{
		{Name: "id", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedOwned(LibraryName, "pack", packFn)
	in.RegisterNamespacedOwned(LibraryName, "unpack", unpackFn)
	// The output cap of unpack's options: 0 is the default, math.MAX_INT none.
	// lateChange reads LZW without early change (PDF's /EarlyChange 0).
	in.RegisterNamespacedStruct(LibraryName, "UnpackOptions", []types.Field{
		{Name: "maxBytes", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "lateChange", Type: types.PrimitiveType(types.TypeBool)},
	})
	in.RegisterNamespacedOwned(LibraryName, "unpackWith", unpackWithFn)
	// The level of pack / stream options: "fast", "default" (the default) or
	// "best"; lzw has only "default".
	in.RegisterNamespacedStruct(LibraryName, "PackOptions", []types.Field{
		{Name: "level", Type: types.PrimitiveType(types.TypeString), Default: `"default"`},
	})
	in.RegisterNamespacedOwned(LibraryName, "packWith", packWithFn)
	in.RegisterNamespaced(LibraryName, "stream", streamFn)
	in.RegisterNamespaced(LibraryName, "streamWith", streamWithFn)
	in.RegisterNamespaced(LibraryName, "update", updateFn)
	in.RegisterNamespacedOwned(LibraryName, "finalize", finalizeFn)
	in.RegisterNamespaced(LibraryName, "discard", discardFn)
}

// writerFor builds a leveled compressor for algo over w.
func writerFor(algo string, w io.Writer, level int) (io.WriteCloser, error) {
	switch algo {
	case "gzip":
		return gzip.NewWriterLevel(w, level)
	case "zlib":
		return zlib.NewWriterLevel(w, level)
	case "deflate":
		return flate.NewWriter(w, level)
	}
	return nil, fmt.Errorf("unknown algorithm %q; known: %s", algo, algoList)
}

// readerPools holds idle decompressors for unpack, one pool per algorithm:
// a flate decompressor carries ~40 KB of state that Reset keeps.
var readerPools = map[string]*sync.Pool{"gzip": {}, "zlib": {}, "deflate": {}}

// acquireReader returns a decompressor for algo over r, reusing an idle one
// from its pool when there is one.
func acquireReader(algo string, r io.Reader) (io.ReadCloser, error) {
	p := readerPools[algo]
	if p == nil {
		return nil, fmt.Errorf("unknown algorithm %q; known: %s", algo, algoList)
	}
	if pooled := p.Get(); pooled != nil {
		var err error
		switch d := pooled.(type) {
		case *gzip.Reader:
			err = d.Reset(r)
		case flate.Resetter:
			err = d.Reset(r, nil)
		}
		if err != nil {
			return nil, dataerr.Wrap(dataKind, err)
		}
		return pooled.(io.ReadCloser), nil
	}
	switch algo {
	case "gzip":
		zr, err := gzip.NewReader(r)
		if err != nil {
			return nil, dataerr.Wrap(dataKind, err)
		}
		return zr, nil
	case "zlib":
		zr, err := zlib.NewReader(r)
		if err != nil {
			return nil, dataerr.Wrap(dataKind, err)
		}
		return zr, nil
	default:
		return flate.NewReader(r), nil
	}
}

// releaseReader closes a decompressor and returns it to its pool, pointed at an
// empty reader so the pool does not keep the caller's input alive.
func releaseReader(algo string, rc io.ReadCloser) {
	_ = rc.Close()
	switch d := rc.(type) {
	case *gzip.Reader:
		_ = d.Reset(bytes.NewReader(nil))
	case flate.Resetter:
		_ = d.Reset(bytes.NewReader(nil), nil)
	}
	if p := readerPools[algo]; p != nil {
		p.Put(rc)
	}
}

// levelNamed maps a level name to its flate level.
func levelNamed(fnName, name string) (int, error) {
	switch name {
	case "fast":
		return flate.BestSpeed, nil
	case "default":
		return flate.DefaultCompression, nil
	case "best":
		return flate.BestCompression, nil
	}
	return 0, fmt.Errorf("%s: unknown level %q; known: %s", fnName, name, levelList)
}

// packOptions reads a compress.PackOptions argument: the level and its name
// (lzw has only "default"). A struct built without the field takes the
// declared default, "default"; "" is an unknown level.
func packOptions(fnName string, o runtime.Value) (level int, name string, err error) {
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "PackOptions" {
		return 0, "", fmt.Errorf("%s: options must be a compress.PackOptions, got %s", fnName, o.Kind)
	}
	name = "default"
	for _, f := range o.Fields() {
		if f.Name != "level" {
			continue
		}
		if f.Value.Kind != runtime.KindString {
			return 0, "", fmt.Errorf("%s: compress.PackOptions.level must be string, got %s", fnName, f.Value.Kind)
		}
		name = f.Value.Str()
	}
	level, err = levelNamed(fnName, name)
	return level, name, err
}

// packFn implements `compress.pack(algo, bytes[, compress.PackOptions]) ->
// bytes`, at the default level without options.
func packFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "compress.pack"
	if len(args) == 3 {
		return packOptsFn(fn, args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 or 3 arguments (algo, bytes[, compress.PackOptions]), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: algo must be string, got %s", fn, args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: second argument must be bytes, got %s", fn, args[1].Kind)
	}
	return packBytes(fn, args[0].Str(), args[1].Bytes(), flate.DefaultCompression, "default")
}

// packWithFn implements `compress.packWith`, the deprecated alias of
// compress.pack with options (removed in 0.32.0).
func packWithFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return packOptsFn("compress.packWith", args)
}

// packOptsFn is pack with a compress.PackOptions, errors naming fn.
func packOptsFn(fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 3 arguments (algo, bytes, compress.PackOptions), got %d", fn, len(args))
	}
	if err := unpackArgs(fn, args); err != nil {
		return runtime.Null(), err
	}
	level, name, err := packOptions(fn, args[2])
	if err != nil {
		return runtime.Null(), err
	}
	return packBytes(fn, args[0].Str(), args[1].Bytes(), level, name)
}

// packBytes compresses data at level; name is the level's name, of which lzw
// has only "default".
func packBytes(fn, algo string, data []byte, level int, name string) (runtime.Value, error) {
	var buf bytes.Buffer
	if algo == "lzw" {
		if name != "default" {
			return runtime.Null(), fmt.Errorf("%s: lzw has only the level \"default\", got %q", fn, name)
		}
		return runtime.BytesVal(lzwEncode(data)), nil
	}
	w, err := acquireWriter(algo, &buf, level)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	if _, err := w.Write(data); err != nil {
		w.Close()
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	if err := w.Close(); err != nil {
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	releaseWriter(algo, level, w)
	return runtime.BytesVal(buf.Bytes()), nil
}

// resetWriter is a compressor that can be pointed at a new destination and
// reused: gzip.Writer, zlib.Writer and flate.Writer all are.
type resetWriter interface {
	io.WriteCloser
	Reset(w io.Writer)
}

// poolKey selects one writer pool: compressor state depends on the algorithm and
// the level, so writers are only reused for the same pair.
type poolKey struct {
	algo  string
	level int
}

// writerPools holds idle compressors for pack. Building a DEFLATE compressor
// allocates its whole window and hash tables (several hundred KiB), which
// dominated a small pack; Reset keeps those buffers. Every (algo, level) pair
// writerFor accepts has a pool, so the map is read-only after init.
var writerPools = func() map[poolKey]*sync.Pool {
	m := map[poolKey]*sync.Pool{}
	for _, algo := range []string{"gzip", "zlib", "deflate"} {
		for _, level := range []int{flate.BestSpeed, flate.DefaultCompression, flate.BestCompression} {
			m[poolKey{algo, level}] = &sync.Pool{}
		}
	}
	return m
}()

// acquireWriter returns a compressor for algo at level writing to w, reusing an
// idle one from its pool when there is one.
func acquireWriter(algo string, w io.Writer, level int) (resetWriter, error) {
	if p := writerPools[poolKey{algo, level}]; p != nil {
		if rw, ok := p.Get().(resetWriter); ok {
			rw.Reset(w)
			return rw, nil
		}
	}
	wc, err := writerFor(algo, w, level)
	if err != nil {
		return nil, err
	}
	return wc.(resetWriter), nil
}

// releaseWriter returns a compressor to its pool after a successful Close. A
// writer that failed is dropped instead, since its state is not known to reset.
func releaseWriter(algo string, level int, rw resetWriter) {
	rw.Reset(io.Discard)
	if p := writerPools[poolKey{algo, level}]; p != nil {
		p.Put(rw)
	}
}

// unpackFn implements `compress.unpack(algo, bytes[,
// compress.UnpackOptions]) -> bytes`, under the default output cap without
// options.
func unpackFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "compress.unpack"
	if len(args) == 3 {
		return unpackOptsFn(ctx, fn, args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 or 3 arguments (algo, bytes[, compress.UnpackOptions]), got %d", fn, len(args))
	}
	if err := unpackArgs(fn, args); err != nil {
		return runtime.Null(), err
	}
	return unpackBytes(ctx, fn, args[0].Str(), args[1].Bytes(), int64(maxDecompressed), false)
}

// unpackWithFn implements `compress.unpackWith`, the deprecated alias of
// compress.unpack with options (removed in 0.32.0).
func unpackWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return unpackOptsFn(ctx, "compress.unpackWith", args)
}

// unpackOptsFn is unpack with a compress.UnpackOptions, errors naming fn:
// maxBytes 0 is the default cap, a negative value throws, math.MAX_INT reads
// without a cap.
func unpackOptsFn(ctx runtime.BuiltinCtx, fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 3 arguments (algo, bytes, compress.UnpackOptions), got %d", fn, len(args))
	}
	if err := unpackArgs(fn, args); err != nil {
		return runtime.Null(), err
	}
	o := args[2]
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "UnpackOptions" {
		return runtime.Null(), fmt.Errorf("%s: options must be a compress.UnpackOptions, got %s", fn, o.Kind)
	}
	limit := int64(maxDecompressed)
	late := false
	for _, f := range o.Fields() {
		if f.Name == "lateChange" {
			if f.Value.Kind != runtime.KindBool {
				return runtime.Null(), fmt.Errorf("%s: lateChange must be bool, got %s", fn, f.Value.Kind)
			}
			late = f.Value.Bool()
			continue
		}
		if f.Name != "maxBytes" {
			continue
		}
		if f.Value.Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("%s: maxBytes must be int, got %s", fn, f.Value.Kind)
		}
		if f.Value.Int() < 0 {
			return runtime.Null(), fmt.Errorf("%s: maxBytes must be 0 (the default), positive, or math.MAX_INT (no cap), got %d", fn, f.Value.Int())
		}
		if f.Value.Int() > 0 {
			limit = f.Value.Int()
		}
	}
	if late && args[0].Str() != "lzw" {
		return runtime.Null(), fmt.Errorf("%s: lateChange is an lzw option, not one of %q", fn, args[0].Str())
	}
	return unpackBytes(ctx, fn, args[0].Str(), args[1].Bytes(), limit, late)
}

// unpackArgs checks the (algo, bytes, ...) arguments of pack and unpack.
func unpackArgs(fn string, args []runtime.Value) error {
	if args[0].Kind != runtime.KindString {
		return fmt.Errorf("%s: algo must be string, got %s", fn, args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return fmt.Errorf("%s: second argument must be bytes, got %s", fn, args[1].Kind)
	}
	return nil
}

// unpackBytes decompresses data under the output cap limit (math.MaxInt64 reads
// to the end). zlib and deflate data is one stream, so any byte after it is a
// data error; gzip reads every member (RFC 1952 allows concatenated members)
// and refuses trailing bytes that are not one.
func unpackBytes(ctx runtime.BuiltinCtx, fn, algo string, data []byte, limit int64, late bool) (runtime.Value, error) {
	if algo == "lzw" {
		early := 1
		if late {
			early = 0
		}
		out, err := lzwDecode(data, early, limit)
		if err != nil {
			var ce *capError
			if errors.As(err, &ce) {
				return runtime.Null(), runtime.RaiseError("limit", fn+": "+ce.Error(), ctx.File, ctx.Line, ctx.Col)
			}
			return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
		}
		return runtime.BytesVal(out), nil
	}
	src := bytes.NewReader(data)
	r, err := acquireReader(algo, src)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	var hint int64
	if algo == "gzip" {
		hint = gzipSizeHint(data)
	}
	out, err := readCapped(r, limit, hint)
	releaseReader(algo, r)
	if err != nil {
		var ce *capError
		if errors.As(err, &ce) {
			return runtime.Null(), runtime.RaiseError("limit", fn+": "+ce.Error(), ctx.File, ctx.Line, ctx.Col)
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return runtime.Null(), dataerr.New(dataKind, "%s: the %s data ends inside a stream: truncated, or followed by bytes that are not another stream", fn, algo)
		}
		return runtime.Null(), fmt.Errorf("%s: %w", fn, dataerr.Wrap(dataKind, err))
	}
	// The decompressors read a bytes.Reader byte by byte (it is an
	// io.ByteReader), so what is left is exactly what follows the stream.
	if algo != "gzip" && src.Len() > 0 {
		return runtime.Null(), dataerr.New(dataKind, "%s: %d byte(s) after the end of the %s stream", fn, src.Len(), algo)
	}
	return runtime.BytesVal(out), nil
}

// makeStream / extractStreamID mirror hash's handle helpers.
func makeStream(id int64) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "Stream", []runtime.StructField{
		{Name: "id", Value: runtime.IntVal(id)},
	})
}

func extractStreamID(fnName string, v runtime.Value) (int64, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Stream" {
		return 0, fmt.Errorf("%s: argument must be a compress.Stream, got %s", fnName, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" {
			if f.Value.Kind != runtime.KindInt {
				return 0, fmt.Errorf("%s: compress.Stream.id is not int (got %s)", fnName, f.Value.Kind)
			}
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: compress.Stream has no id field", fnName)
}

// streamFn implements `compress.stream(algo[, compress.PackOptions]) ->
// compress.Stream`, at the default level without options.
func streamFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "compress.stream"
	if len(args) == 2 {
		return streamOptsFn(fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (algo[, compress.PackOptions]), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: algo must be string, got %s", fn, args[0].Kind)
	}
	return openStream(fn, args[0].Str(), flate.DefaultCompression)
}

// streamWithFn implements `compress.streamWith`, the deprecated alias of
// compress.stream with options (removed in 0.32.0).
func streamWithFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return streamOptsFn("compress.streamWith", args)
}

// streamOptsFn is stream with a compress.PackOptions, errors naming fn.
func streamOptsFn(fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (algo, compress.PackOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: algo must be string, got %s", fn, args[0].Kind)
	}
	level, _, err := packOptions(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	return openStream(fn, args[0].Str(), level)
}

// openStream starts a compressing stream at level.
func openStream(fn, algo string, level int) (runtime.Value, error) {
	if algo == "lzw" {
		return runtime.Null(), lzwOptionsError(fn, "streaming form; use compress.pack")
	}
	var buf bytes.Buffer
	w, err := writerFor(algo, &buf, level)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %v", fn, err)
	}
	streamsMu.Lock()
	if len(streams) >= maxStreams {
		streamsMu.Unlock()
		return runtime.Null(), limits.Capf("%s: too many open streams (limit %d); each needs a matching compress.finalize or discard", fn, maxStreams)
	}
	nextID++
	id := nextID
	streams[id] = &compStream{w: w, buf: &buf}
	streamsMu.Unlock()
	return makeStream(id), nil
}

// updateFn feeds one chunk of uncompressed bytes into a live stream.
func updateFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("compress.update expects 2 arguments (stream, bytes), got %d", len(args))
	}
	id, err := extractStreamID("compress.update", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("compress.update: second argument must be bytes, got %s", args[1].Kind)
	}
	streamsMu.Lock()
	st, ok := streams[id]
	streamsMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("compress.update: stream %d has already been finalized or discarded, or never existed", id))
	}
	st.mu.Lock()
	_, werr := st.w.Write(args[1].Bytes())
	st.mu.Unlock()
	if werr != nil {
		return runtime.Null(), fmt.Errorf("compress.update: %v", werr)
	}
	return runtime.Null(), nil
}

// finalizeFn closes the compressor (flushing the trailer), returns the full
// compressed output, and removes the handle.
func finalizeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("compress.finalize expects 1 argument (stream), got %d", len(args))
	}
	id, err := extractStreamID("compress.finalize", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	streamsMu.Lock()
	st, ok := streams[id]
	if ok {
		delete(streams, id)
	}
	streamsMu.Unlock()
	if !ok {
		return runtime.Null(), runtime.KindedError("closed", fmt.Sprintf("compress.finalize: stream %d has already been finalized or discarded, or never existed", id))
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.w.Close(); err != nil {
		return runtime.Null(), fmt.Errorf("compress.finalize: %v", err)
	}
	out := st.buf.Bytes()
	return runtime.BytesVal(out), nil
}

// discardFn drops a live stream without flushing/returning its output, closing
// the underlying writer to release its state. The abort path for a stream
// opened but abandoned before finalize, and safe in a `defer`: on a finalized
// or discarded stream it does nothing.
func discardFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("compress.discard expects 1 argument (stream), got %d", len(args))
	}
	id, err := extractStreamID("compress.discard", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	streamsMu.Lock()
	st, ok := streams[id]
	if ok {
		delete(streams, id)
	}
	streamsMu.Unlock()
	if !ok {
		// Discarding a finalized or discarded stream does nothing (M29.46).
		return runtime.Null(), nil
	}
	st.mu.Lock()
	st.w.Close() // release the writer's buffers; the output is intentionally dropped
	st.mu.Unlock()
	return runtime.Null(), nil
}
