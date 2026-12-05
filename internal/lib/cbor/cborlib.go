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
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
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
func timeNode(v interpreter.Value) (node, bool, error) {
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
func Install(in *interpreter.Interpreter) {
	lib.Install(in)
	// Malformed CBOR, kind "cbor" (a reached cap is a plain Error{kind:
	// "limit"}); offset is the byte offset of the failing data item, -1 where
	// no input offset applies (an accessor reading a decoded value).
	in.RegisterNamespacedStruct(LibraryName, "CborError", []parser.StructField{
		{Name: "kind", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "message", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "offset", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decode", decodeFn)
	in.RegisterNamespaced(LibraryName, "decodeWith", decodeWithFn)
	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)
}

// throwErr raises a cbor.CborError anchored at the call site.
func throwErr(ctx interpreter.BuiltinCtx, message string, offset int) error {
	v := interpreter.NamespacedStructVal(LibraryName, "CborError", []interpreter.StructField{
		{Name: "kind", Value: interpreter.StringVal(ErrorKind)},
		{Name: "message", Value: interpreter.StringVal(message)},
		{Name: "offset", Value: interpreter.IntVal(int64(offset))},
	})
	return &interpreter.ErrorSignal{Value: v, File: ctx.File, Line: ctx.Line, Col: ctx.Col}
}

// throwCodec raises a decode failure, its message prefixed with the call.
func throwCodec(ctx interpreter.BuiltinCtx, fn string, e *codecError) error {
	if e.limit {
		return limits.Capf("%s: %s", fn, e.msg)
	}
	return throwErr(ctx, fn+": "+e.msg, e.offset)
}

// throwShared turns a shared accessor's data error of kind "cbor" (an integer
// asFloat cannot hold exactly) into a CborError, so every "cbor" error is one.
func throwShared(ctx interpreter.BuiltinCtx, err error) error {
	if dataerr.KindOf(err) == ErrorKind {
		return throwErr(ctx, err.Error(), -1)
	}
	return err
}

func decodeFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "cbor.decode"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (bytes), got %d", fn, len(args))
	}
	if args[0].Kind != interpreter.KindBytes {
		return interpreter.Null(), fmt.Errorf("%s: argument must be bytes, got %s", fn, args[0].Kind)
	}
	return decodeBytes(ctx, fn, args[0].Bytes(), defaultCaps())
}

// decodeWithFn is `cbor.decodeWith(bytes, cbor.DecodeOptions)`: decode under
// lower caps than decode's.
func decodeWithFn(ctx interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "cbor.decodeWith"
	if len(args) != 2 {
		return interpreter.Null(), fmt.Errorf("%s expects 2 arguments (bytes, cbor.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != interpreter.KindBytes {
		return interpreter.Null(), fmt.Errorf("%s: argument 1 must be bytes, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return interpreter.Null(), err
	}
	return decodeBytes(ctx, fn, args[0].Bytes(), caps)
}

func decodeBytes(ctx interpreter.BuiltinCtx, fn string, b []byte, caps doctree.DecodeCaps) (interpreter.Value, error) {
	n, cerr := decodeAll(b, caps)
	if cerr != nil {
		return interpreter.Null(), throwCodec(ctx, fn, cerr)
	}
	return lib.Wrap(n), nil
}

// encodeFn is `cbor.encode(value) -> bytes`: a cbor.Value, or any value that
// converts to one (bytes stay a byte string, a time.Time becomes tag 0, a
// map with int keys keeps them).
func encodeFn(_ interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "cbor.encode"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (value), got %d", fn, len(args))
	}
	n, err := lib.ToNode(args[0], true)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	out, err := encodeNode(n)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	return interpreter.BytesVal(out), nil
}
