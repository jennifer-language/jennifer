// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package msgpacklib is the `msgpack` library: MessagePack decode / encode
// onto the opaque `msgpack.Value` that `json`, `toml`, `yaml` and `cbor` share
// (the compact tree of internal/lib/doctree), so the read / walk / write
// surface addressed by JSON Pointer is theirs, with `cbor`'s integer map keys
// (`keyKinds` / `setIntKey`).
//
// Strict at the boundary: a uint 64 above int64, a str that is not valid
// UTF-8, an extension type other than the timestamp (-1), duplicate map keys
// and keys other than str and integers are decode errors. `encode` writes
// each value in its smallest format (float 32 only when it holds the value
// exactly) and keeps map order as given. Hand-rolled, no dependency,
// TinyGo-clean. The codec is in codec.go.
package msgpacklib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`msgpack.`) and the `use` name.
const LibraryName = "msgpack"

// ErrorKind is the kind of every error raised for malformed MessagePack.
const ErrorKind = "msgpack"

// lib is msgpack's handle on the shared surface: MessagePack has nil, bin,
// integer map keys, and the timestamp extension.
var lib = &doctree.Lib{
	Name:      LibraryName,
	HasNull:   true,
	Display:   display,
	TimeNode:  timeNode,
	AsTime:    asTime,
	IntKeys:   true,
	KeepBytes: true,
	Throw:     throwShared,
}

// display renders a msgpack.Value in CBOR's diagnostic notation (RFC 8949
// section 8), a timestamp as `timestamp("2013-03-21T20:04:00Z")`.
func display(n node) (string, error) {
	return doctree.Diag(n, diagTimestamp), nil
}

// timeNode stores a time.Time as a timestamp: the instant, its offset
// dropped (a MessagePack timestamp has none).
func timeNode(v runtime.Value) (node, bool, error) {
	nanos, _, ok := doctree.TimeParts(v)
	if !ok {
		return node{}, false, nil
	}
	sec, nsec := nanos/1e9, nanos%1e9
	if nsec < 0 {
		sec, nsec = sec-1, nsec+1e9
	}
	return timestamp(sec, uint32(nsec)), true, nil
}

// defaultCaps are decode's caps; decodeWith may lower them.
func defaultCaps() doctree.DecodeCaps {
	return doctree.DecodeCaps{Depth: limits.MaxNestingDepth, Nodes: limits.MaxDecodedNodes}
}

// Install registers the msgpack surface.
func Install(in runtime.Registry) {
	lib.Install(in)
	// Malformed MessagePack, kind "msgpack" (a reached cap is a plain
	// Error{kind: "limit"}); offset is the byte offset of the failing object,
	// -1 where no input offset applies (an accessor reading a decoded value).
	in.RegisterNamespacedStruct(LibraryName, "MsgpackError", []types.Field{
		{Name: "kind", Type: types.PrimitiveType(types.TypeString)},
		{Name: "message", Type: types.PrimitiveType(types.TypeString)},
		{Name: "offset", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decode", decodeFn)
	in.RegisterNamespaced(LibraryName, "decodeWith", decodeWithFn)
	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)
}

// throwErr raises a msgpack.MsgpackError anchored at the call site.
func throwErr(ctx runtime.BuiltinCtx, message string, offset int) error {
	v := runtime.NamespacedStructVal(LibraryName, "MsgpackError", []runtime.StructField{
		{Name: "kind", Value: runtime.StringVal(ErrorKind)},
		{Name: "message", Value: runtime.StringVal(message)},
		{Name: "offset", Value: runtime.IntVal(int64(offset))},
	})
	return &runtime.ErrorSignal{Value: v, File: ctx.File, Line: ctx.Line, Col: ctx.Col}
}

// throwCodec raises a decode failure, its message prefixed with the call.
func throwCodec(ctx runtime.BuiltinCtx, fn string, e *codecError) error {
	if e.limit {
		return limits.Capf("%s: %s", fn, e.msg)
	}
	return throwErr(ctx, fn+": "+e.msg, e.offset)
}

// throwShared turns a shared accessor's data error of kind "msgpack" (an
// integer asFloat cannot hold exactly) into a MsgpackError, so every
// "msgpack" error is one.
func throwShared(ctx runtime.BuiltinCtx, err error) error {
	if dataerr.KindOf(err) == ErrorKind {
		return throwErr(ctx, err.Error(), -1)
	}
	return err
}

func decodeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "msgpack.decode"
	if len(args) == 2 {
		return decodeOpts(ctx, fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (bytes, msgpack.DecodeOptions?), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: argument must be bytes, got %s", fn, args[0].Kind)
	}
	return decodeBytes(ctx, fn, args[0].Bytes(), defaultCaps())
}

// decodeWithFn is `msgpack.decodeWith`, the deprecated alias of decode with
// options.
func decodeWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return decodeOpts(ctx, "msgpack.decodeWith", args)
}

// decodeOpts is `msgpack.decode(bytes, msgpack.DecodeOptions)` (fn names the call):
// decode under lower caps than decode's.
func decodeOpts(ctx runtime.BuiltinCtx, fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (bytes, msgpack.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: argument 1 must be bytes, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return runtime.Null(), err
	}
	return decodeBytes(ctx, fn, args[0].Bytes(), caps)
}

func decodeBytes(ctx runtime.BuiltinCtx, fn string, b []byte, caps doctree.DecodeCaps) (runtime.Value, error) {
	n, cerr := decodeAll(b, caps)
	if cerr != nil {
		return runtime.Null(), throwCodec(ctx, fn, cerr)
	}
	return lib.Wrap(n), nil
}

// encodeFn is `msgpack.encode(value) -> bytes`: a msgpack.Value, or any value
// that converts to one (bytes stay bin, a time.Time becomes a timestamp, a map
// with int keys keeps them).
func encodeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "msgpack.encode"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (value), got %d", fn, len(args))
	}
	n, err := lib.ToNode(args[0], true)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	out, err := encodeNode(n)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	return runtime.BytesVal(out), nil
}
