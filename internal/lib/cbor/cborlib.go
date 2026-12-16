// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package cborlib is the `cbor` library: CBOR (RFC 8949) decode / encode onto
// the opaque `cbor.Value` that `json`, `toml` and `yaml` share (the compact
// tree of internal/lib/doctree), so the read / walk / write surface addressed
// by JSON Pointer is theirs. CBOR maps may use integer keys (COSE): the tree
// records a key kind per member, an integer key is addressed by its decimal
// pointer token, and `keyKinds` / `setIntKey` read and write the kinds.
//
// Strict at the boundary: integers outside int64 (and bignums that do not fit
// it), tags other than 0 / 1 (datetimes) and 2 / 3 (bignums within int64),
// undefined and the other simple values, duplicate map keys and keys other
// than text and integers are decode errors. `encode` writes the core
// deterministic encoding (RFC 8949 section 4.2.1). Hand-rolled, no dependency,
// TinyGo-clean. The codec is in codec.go.
package cborlib

import (
	"fmt"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`cbor.`) and the `use` name.
const LibraryName = "cbor"

// ErrorKind is the kind of every error raised for malformed CBOR.
const ErrorKind = "cbor"

// lib is cbor's handle on the shared surface: CBOR has null, a binary string
// type, integer map keys, and datetimes (tags 0 / 1).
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

// display renders a cbor.Value in diagnostic notation (RFC 8949 section 8).
func display(n node) (string, error) {
	return doctree.Diag(n, diagDatetime), nil
}

// timeNode stores a time.Time as a tag 0 datetime: RFC 3339 text in its own
// offset.
func timeNode(v runtime.Value) (node, bool, error) {
	text, ok, err := doctree.TimeRFC3339(v)
	if !ok || err != nil {
		return node{}, ok, err
	}
	return doctree.Datetime(text, formRFC3339), true, nil
}

// defaultCaps are decode's caps; decodeWith may lower them.
func defaultCaps() doctree.DecodeCaps {
	return doctree.DecodeCaps{Depth: limits.MaxNestingDepth, Nodes: limits.MaxDecodedNodes}
}

// Install registers the cbor surface.
func Install(in runtime.Registry) {
	lib.Install(in)
	// Malformed CBOR, kind "cbor" (a reached cap is a plain Error{kind:
	// "limit"}); offset is the byte offset of the failing data item, -1 where
	// no input offset applies (an accessor reading a decoded value).
	in.RegisterNamespacedStruct(LibraryName, "CborError", []types.Field{
		{Name: "kind", Type: types.PrimitiveType(types.TypeString)},
		{Name: "message", Type: types.PrimitiveType(types.TypeString)},
		{Name: "offset", Type: types.PrimitiveType(types.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decode", decodeFn)
	in.RegisterNamespaced(LibraryName, "decodeWith", decodeWithFn)
	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)
}

// throwErr raises a cbor.CborError anchored at the call site.
func throwErr(ctx runtime.BuiltinCtx, message string, offset int) error {
	v := runtime.NamespacedStructVal(LibraryName, "CborError", []runtime.StructField{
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

// throwShared turns a shared accessor's data error of kind "cbor" (an integer
// asFloat cannot hold exactly) into a CborError, so every "cbor" error is one.
func throwShared(ctx runtime.BuiltinCtx, err error) error {
	if dataerr.KindOf(err) == ErrorKind {
		return throwErr(ctx, err.Error(), -1)
	}
	return err
}

func decodeFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "cbor.decode"
	if len(args) == 2 {
		return decodeOpts(ctx, fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (bytes, cbor.DecodeOptions?), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: argument must be bytes, got %s", fn, args[0].Kind)
	}
	return decodeBytes(ctx, fn, args[0].Bytes(), defaultCaps())
}

// decodeWithFn is `cbor.decodeWith`, the deprecated alias of decode with
// options.
func decodeWithFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return decodeOpts(ctx, "cbor.decodeWith", args)
}

// decodeOpts is `cbor.decode(bytes, cbor.DecodeOptions)` (fn names the call):
// decode under lower caps than decode's.
func decodeOpts(ctx runtime.BuiltinCtx, fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (bytes, cbor.DecodeOptions), got %d", fn, len(args))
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

// encodeFn is `cbor.encode(value) -> bytes`: a cbor.Value, or any value that
// converts to one (bytes stay a byte string, a time.Time becomes tag 0, a
// map with int keys keeps them).
func encodeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "cbor.encode"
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
