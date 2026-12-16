// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package protobuflib is the `protobuf` library: the Protocol Buffers binary
// wire format, schema-free and addressed by field number. `decode` turns one
// message level into a `list of protobuf.Field` in wire order (repeated and
// unknown fields stay visible), `encode` writes such a list back, and typed
// readers / makers cover the scalar mappings (zigzag, fixed, float, packed) so
// a caller never twiddles bits. A nested message is `decode(field.data)`, so
// there is no recursion here to bound. Hand-rolled, no dependency, TinyGo-clean.
//
// The byte codec is in wire.go; this file is the Jennifer-facing surface.
package protobuflib

import (
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`protobuf.`) and the `use` name.
const LibraryName = "protobuf"

// ErrorKind is the kind of every error raised for malformed wire data.
const ErrorKind = "protobuf"

type Value = runtime.Value

var (
	intType   = types.PrimitiveType(types.TypeInt)
	floatType = types.PrimitiveType(types.TypeFloat)
	boolType  = types.PrimitiveType(types.TypeBool)
	fieldType = types.NamespacedStructType(LibraryName, "Field")
)

// Install registers the protobuf surface.
func Install(in runtime.Registry) {
	// One field occurrence: value holds a varint or a fixed32 / fixed64's raw
	// bits, data a length-delimited payload; the other is 0 / empty.
	in.RegisterNamespacedStruct(LibraryName, "Field", []types.Field{
		{Name: "number", Type: intType},
		{Name: "wire", Type: types.PrimitiveType(types.TypeString)},
		{Name: "value", Type: intType},
		{Name: "data", Type: types.PrimitiveType(types.TypeBytes)},
	})
	in.RegisterNamespacedStruct(LibraryName, "VarintRead", []types.Field{
		{Name: "value", Type: intType},
		{Name: "next", Type: intType},
	})
	in.RegisterNamespacedStruct(LibraryName, "DelimitedRead", []types.Field{
		{Name: "data", Type: types.PrimitiveType(types.TypeBytes)},
		{Name: "next", Type: intType},
	})
	// Malformed wire data, kind "protobuf" (a reached cap is a plain
	// Error{kind: "limit"}); offset is the byte offset of the failing field,
	// -1 where no input offset applies (a typed reader given a Field).
	in.RegisterNamespacedStruct(LibraryName, "ProtobufError", []types.Field{
		{Name: "kind", Type: types.PrimitiveType(types.TypeString)},
		{Name: "message", Type: types.PrimitiveType(types.TypeString)},
		{Name: "offset", Type: intType},
	})

	// decode's options (and decodeWith's, its deprecated alias): maxFields lowers the field budget (0 keeps it).
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", []types.Field{
		{Name: "maxFields", Type: intType},
	})

	in.RegisterNamespacedOwned(LibraryName, "decode", decodeFn)
	in.RegisterNamespacedOwned(LibraryName, "decodeWith", decodeWithFn)
	in.RegisterNamespacedOwned(LibraryName, "encode", encodeFn)
	in.RegisterNamespaced(LibraryName, "find", findFn)
	in.RegisterNamespaced(LibraryName, "first", firstFn)

	in.RegisterNamespaced(LibraryName, "asSint", asSintFn)
	in.RegisterNamespaced(LibraryName, "asUint64", asUint64Fn)
	in.RegisterNamespaced(LibraryName, "asBool", asBoolFn)
	in.RegisterNamespaced(LibraryName, "asFloat", asFloatFn)
	in.RegisterNamespaced(LibraryName, "asDouble", asDoubleFn)
	in.RegisterNamespaced(LibraryName, "asString", asStringFn)
	in.RegisterNamespacedOwned(LibraryName, "asPacked", asPackedFn)
	in.RegisterNamespacedOwned(LibraryName, "asPackedText", asPackedTextFn)
	in.RegisterNamespaced(LibraryName, "asText", asTextFn)

	in.RegisterNamespaced(LibraryName, "varintField", varintFieldFn)
	in.RegisterNamespaced(LibraryName, "sintField", sintFieldFn)
	in.RegisterNamespaced(LibraryName, "fixed32Field", fixed32FieldFn)
	in.RegisterNamespaced(LibraryName, "fixed64Field", fixed64FieldFn)
	in.RegisterNamespaced(LibraryName, "floatField", floatFieldFn)
	in.RegisterNamespaced(LibraryName, "doubleField", doubleFieldFn)
	in.RegisterNamespaced(LibraryName, "boolField", boolFieldFn)
	in.RegisterNamespacedOwned(LibraryName, "stringField", stringFieldFn)
	in.RegisterNamespacedOwned(LibraryName, "bytesField", bytesFieldFn)
	in.RegisterNamespacedOwned(LibraryName, "messageField", messageFieldFn)
	in.RegisterNamespacedOwned(LibraryName, "packedField", packedFieldFn)

	in.RegisterNamespacedOwned(LibraryName, "varintBytes", varintBytesFn)
	in.RegisterNamespaced(LibraryName, "readVarint", readVarintFn)
	in.RegisterNamespacedOwned(LibraryName, "readDelimited", readDelimitedFn)
	in.RegisterNamespacedOwned(LibraryName, "delimited", delimitedFn)
}

// ---- errors and argument helpers ----

// throwErr raises a protobuf.ProtobufError anchored at the call site.
func throwErr(ctx runtime.BuiltinCtx, kind, message string, offset int) error {
	v := runtime.NamespacedStructVal(LibraryName, "ProtobufError", []runtime.StructField{
		{Name: "kind", Value: runtime.StringVal(kind)},
		{Name: "message", Value: runtime.StringVal(message)},
		{Name: "offset", Value: runtime.IntVal(int64(offset))},
	})
	return &runtime.ErrorSignal{Value: v, File: ctx.File, Line: ctx.Line, Col: ctx.Col}
}

// throwWire raises a codec failure, its message prefixed with the call.
// A reached cap is a plain Error{kind: "limit"}, as every generic kind is.
func throwWire(ctx runtime.BuiltinCtx, fn string, e *wireError) error {
	if e.kind == "limit" {
		return limits.Capf("%s: %s", fn, e.msg)
	}
	return throwErr(ctx, e.kind, fn+": "+e.msg, e.offset)
}

func arity(fn string, args []Value, n int, shape string) error {
	if len(args) != n {
		return fmt.Errorf("%s expects %d argument(s) (%s), got %d", fn, n, shape, len(args))
	}
	return nil
}

func takeInt(fn string, args []Value, i int, role string) (int64, error) {
	if args[i].Kind != runtime.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fn, role, args[i].Kind)
	}
	return args[i].Int(), nil
}

func takeBytes(fn string, args []Value, i int, role string) ([]byte, error) {
	if args[i].Kind != runtime.KindBytes {
		return nil, fmt.Errorf("%s: %s must be bytes, got %s", fn, role, args[i].Kind)
	}
	return args[i].Bytes(), nil
}

func takeString(fn string, args []Value, i int, role string) (string, error) {
	if args[i].Kind != runtime.KindString {
		return "", fmt.Errorf("%s: %s must be string, got %s", fn, role, args[i].Kind)
	}
	return args[i].Str(), nil
}

// takeNumber reads a field number argument: 1 to 2^29 - 1.
func takeNumber(fn string, args []Value, i int) (int64, error) {
	n, err := takeInt(fn, args, i, "field number")
	if err != nil {
		return 0, err
	}
	if n < 1 || n > maxFieldNumber {
		return 0, fmt.Errorf("%s: field number %d is outside [1, %d]", fn, n, maxFieldNumber)
	}
	return n, nil
}

// float32Overflow is the smallest magnitude IEEE round-to-nearest-even takes
// to a float32 infinity: MaxFloat32 (2^128 - 2^104) plus half its ulp. A value
// below it rounds to a finite float32 (3.4028235e38, as protoc writes
// FLT_MAX, rounds to MaxFloat32); the midpoint itself ties to the even
// neighbour, which is the infinity.
const float32Overflow = 0x1p128 - 0x1p103

// checkFinite refuses NaN / infinity and, for a float32, a magnitude beyond
// its range: one that rounds to a float32 infinity (below that the conversion
// rounds to nearest).
func checkFinite(fn, what string, x float64, float32Range bool) error {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return fmt.Errorf("%s: %s is not a finite number (NaN or infinity)", fn, what)
	}
	if float32Range && math.Abs(x) >= float32Overflow {
		return fmt.Errorf("%s: %s %v is outside the float32 range", fn, what, x)
	}
	return nil
}

// takeField reads a protobuf.Field argument and checks it is one encode can
// write as is: a field number in range, a known wire, value 0 for "bytes",
// empty data for the others and a fixed32 value within 32 bits.
func takeField(fn string, v Value) (field, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Field" {
		return field{}, fmt.Errorf("%s: argument must be a protobuf.Field, got %s", fn, v.Kind)
	}
	var f field
	var wire string
	var value int64
	for _, sf := range v.Fields() {
		switch sf.Name {
		case "number":
			f.number = sf.Value.Int()
		case "wire":
			wire = sf.Value.Str()
		case "value":
			value = sf.Value.Int()
		case "data":
			f.data = sf.Value.Bytes()
		}
	}
	if f.number < 1 || f.number > maxFieldNumber {
		return field{}, fmt.Errorf("%s: field number %d is outside [1, %d]", fn, f.number, maxFieldNumber)
	}
	w, ok := wireByName(wire)
	if !ok {
		return field{}, fmt.Errorf(`%s: field %d: unknown wire %q; known: "varint", "fixed64", "bytes", "fixed32"`, fn, f.number, wire)
	}
	f.wire = w
	f.value = uint64(value)
	switch {
	case w == wireBytes && value != 0:
		return field{}, fmt.Errorf("%s: field %d: a \"bytes\" field has value 0, got %d", fn, f.number, value)
	case w != wireBytes && len(f.data) != 0:
		return field{}, fmt.Errorf("%s: field %d: a %q field has empty data, got %d bytes", fn, f.number, wire, len(f.data))
	case w == wireFixed32 && (value < 0 || value > math.MaxUint32):
		return field{}, fmt.Errorf("%s: field %d: a \"fixed32\" value is in [0, %d], got %d", fn, f.number, uint32(math.MaxUint32), value)
	}
	return f, nil
}

// takeFieldList reads a `list of protobuf.Field` argument.
func takeFieldList(fn string, v Value) ([]field, error) {
	if v.Kind != runtime.KindList {
		return nil, fmt.Errorf("%s: fields must be a list of protobuf.Field, got %s", fn, v.Kind)
	}
	items := v.List()
	out := make([]field, len(items))
	for i, it := range items {
		f, err := takeField(fn, it)
		if err != nil {
			return nil, fmt.Errorf("element %d: %w", i, err)
		}
		out[i] = f
	}
	return out, nil
}

// makeField builds a protobuf.Field value; data is taken by reference (the
// callers pass a fresh slice or nil).
func makeField(f field) Value {
	return makeFieldOf(runtime.InternIdentity(LibraryName, "", "Field", ""), f)
}

// makeFieldOf is makeField with the Field type's identity already interned,
// for a caller that builds many.
func makeFieldOf(t *runtime.Identity, f field) Value {
	return runtime.StructValOf(t, []runtime.StructField{
		{Name: "number", Value: runtime.IntVal(f.number)},
		{Name: "wire", Value: runtime.StringVal(wireName(f.wire))},
		{Name: "value", Value: runtime.IntVal(int64(f.value))},
		{Name: "data", Value: runtime.BytesVal(f.data)},
	})
}

func fresh(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// ---- decode / encode / lookup ----

func decodeFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.decode"
	if len(args) == 2 {
		return decodeOpts(ctx, fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (bytes, protobuf.DecodeOptions?), got %d", fn, len(args))
	}
	b, err := takeBytes(fn, args, 0, "argument")
	if err != nil {
		return runtime.Null(), err
	}
	return decodeFields(ctx, fn, b, maxFields)
}

// decodeWithFn is `protobuf.decodeWith`, the deprecated alias of decode with
// options.
func decodeWithFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return decodeOpts(ctx, "protobuf.decodeWith", args)
}

// decodeOpts is `protobuf.decode(bytes, protobuf.DecodeOptions)` (fn names
// the call): decode under a lower field budget than decode's.
func decodeOpts(ctx runtime.BuiltinCtx, fn string, args []Value) (Value, error) {
	if err := arity(fn, args, 2, "bytes, protobuf.DecodeOptions"); err != nil {
		return runtime.Null(), err
	}
	b, err := takeBytes(fn, args, 0, "argument 1")
	if err != nil {
		return runtime.Null(), err
	}
	budget, err := readDecodeOptions(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	return decodeFields(ctx, fn, b, budget)
}

// readDecodeOptions reads a protobuf.DecodeOptions over the default field
// budget. It only lowers the budget: 0 keeps the default, a value above it or
// a negative one is an error ("runtime") naming the allowed range.
func readDecodeOptions(fn string, o Value) (int, error) {
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "DecodeOptions" {
		return 0, fmt.Errorf("%s: argument 2 must be a protobuf.DecodeOptions, got %s", fn, o.Kind)
	}
	budget := maxFields
	for _, f := range o.Fields() {
		if f.Name != "maxFields" {
			continue
		}
		if f.Value.Kind != runtime.KindInt {
			return 0, fmt.Errorf("%s: maxFields must be int, got %s", fn, f.Value.Kind)
		}
		v := f.Value.Int()
		if v < 0 || v > int64(maxFields) {
			return 0, fmt.Errorf("%s: maxFields must be 0 (the default) to %d, got %d", fn, maxFields, v)
		}
		if v > 0 {
			budget = int(v)
		}
	}
	return budget, nil
}

// decodeFields decodes one message level under a field budget. The input is
// checked and counted first, then built straight into the result list: no
// intermediate []field.
func decodeFields(ctx runtime.BuiltinCtx, fn string, b []byte, budget int) (Value, error) {
	n, werr := walkMessage(b, budget, nil)
	if werr != nil {
		return runtime.Null(), throwWire(ctx, fn, werr)
	}
	out := make([]Value, 0, n)
	t := runtime.InternIdentity(LibraryName, "", "Field", "")
	walkMessage(b, budget, func(f field) { out = append(out, makeFieldOf(t, f)) })
	return runtime.ListVal(fieldType, out), nil
}

func encodeFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.encode"
	if err := arity(fn, args, 1, "list of protobuf.Field"); err != nil {
		return runtime.Null(), err
	}
	fs, err := takeFieldList(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BytesVal(encodeMessage(fs)), nil
}

// matching returns the elements of a field list with the given number,
// checking each is a protobuf.Field.
func matching(fn string, args []Value) ([]Value, int64, error) {
	if err := arity(fn, args, 2, "list of protobuf.Field, number"); err != nil {
		return nil, 0, err
	}
	if args[0].Kind != runtime.KindList {
		return nil, 0, fmt.Errorf("%s: fields must be a list of protobuf.Field, got %s", fn, args[0].Kind)
	}
	num, err := takeNumber(fn, args, 1)
	if err != nil {
		return nil, 0, err
	}
	var out []Value
	for i, it := range args[0].List() {
		if it.Kind != runtime.KindStruct || it.StructNS() != LibraryName || it.StructName() != "Field" {
			return nil, 0, fmt.Errorf("%s: element %d must be a protobuf.Field, got %s", fn, i, it.Kind)
		}
		for _, sf := range it.Fields() {
			if sf.Name == "number" && sf.Value.Int() == num {
				out = append(out, it)
			}
		}
	}
	return out, num, nil
}

func findFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	out, _, err := matching("protobuf.find", args)
	if err != nil {
		return runtime.Null(), err
	}
	if out == nil {
		out = []Value{}
	}
	return runtime.ListVal(fieldType, out), nil
}

func firstFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.first"
	out, num, err := matching(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if len(out) == 0 {
		return runtime.Null(), fmt.Errorf("%s: no field %d", fn, num)
	}
	return out[0], nil
}

// ---- typed readers ----

// oneField reads the single protobuf.Field argument of a typed reader.
func oneField(fn string, args []Value) (field, error) {
	if err := arity(fn, args, 1, "protobuf.Field"); err != nil {
		return field{}, err
	}
	return takeField(fn, args[0])
}

// wrongWire is the error of a typed reader given a field of another wire:
// misuse (kind "runtime"), as asn1's extractor on another element type.
func wrongWire(fn string, f field, want string) error {
	return fmt.Errorf("%s: field %d is %q, not %s", fn, f.number, wireName(f.wire), want)
}

// asSintFn is the signed reading of a field: sint32 / sint64 for a varint
// (zigzag), sfixed32 for a fixed32 (sign-extended), sfixed64 for a fixed64.
func asSintFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asSint"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	switch f.wire {
	case wireVarint:
		return runtime.IntVal(unzigzag(f.value)), nil
	case wireFixed32:
		return runtime.IntVal(int64(int32(uint32(f.value)))), nil
	case wireFixed64:
		return runtime.IntVal(int64(f.value)), nil
	}
	return runtime.Null(), wrongWire(fn, f, `"varint", "fixed32" or "fixed64"`)
}

// asUint64Fn reads a uint64 / fixed64 (or uint32 / fixed32): a value above the
// int64 range is an error, as Jennifer has no unsigned 64-bit int.
func asUint64Fn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asUint64"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire == wireBytes {
		return runtime.Null(), wrongWire(fn, f, `"varint", "fixed32" or "fixed64"`)
	}
	if f.value > math.MaxInt64 {
		return runtime.Null(), fmt.Errorf("%s: field %d: %d is above the int range", fn, f.number, f.value)
	}
	return runtime.IntVal(int64(f.value)), nil
}

// asBoolFn reads a bool: a varint of 0 or 1, anything else an error.
func asBoolFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asBool"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire != wireVarint {
		return runtime.Null(), wrongWire(fn, f, `"varint"`)
	}
	if f.value > 1 {
		return runtime.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: field %d: a bool is 0 or 1, got %d", fn, f.number, f.value), -1)
	}
	return runtime.BoolVal(f.value == 1), nil
}

func asFloatFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asFloat"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire != wireFixed32 {
		return runtime.Null(), wrongWire(fn, f, `"fixed32"`)
	}
	x := float64(math.Float32frombits(uint32(f.value)))
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return runtime.Null(), fmt.Errorf("%s: field %d is not a finite number (NaN or infinity)", fn, f.number)
	}
	return runtime.FloatVal(x), nil
}

func asDoubleFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asDouble"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire != wireFixed64 {
		return runtime.Null(), wrongWire(fn, f, `"fixed64"`)
	}
	x := math.Float64frombits(f.value)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return runtime.Null(), fmt.Errorf("%s: field %d is not a finite number (NaN or infinity)", fn, f.number)
	}
	return runtime.FloatVal(x), nil
}

func asStringFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asString"
	f, err := oneField(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire != wireBytes {
		return runtime.Null(), wrongWire(fn, f, `"bytes"`)
	}
	if !utf8.Valid(f.data) {
		return runtime.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: field %d is not valid UTF-8", fn, f.number), -1)
	}
	return runtime.StringVal(string(f.data)), nil
}

// ---- packed scalars ----

// scalar is one packable scalar type: its element wire type and the Jennifer
// type of its values.
type scalar struct {
	wire   int
	result string // "int", "float" or "bool"
}

var scalars = map[string]scalar{
	"int32":    {wireVarint, "int"},
	"int64":    {wireVarint, "int"},
	"uint32":   {wireVarint, "int"},
	"uint64":   {wireVarint, "int"},
	"sint32":   {wireVarint, "int"},
	"sint64":   {wireVarint, "int"},
	"enum":     {wireVarint, "int"},
	"bool":     {wireVarint, "bool"},
	"fixed32":  {wireFixed32, "int"},
	"sfixed32": {wireFixed32, "int"},
	"float":    {wireFixed32, "float"},
	"fixed64":  {wireFixed64, "int"},
	"sfixed64": {wireFixed64, "int"},
	"double":   {wireFixed64, "float"},
}

const scalarList = `"int32", "int64", "uint32", "uint64", "sint32", "sint64", "enum", "bool", "fixed32", "sfixed32", "float", "fixed64", "sfixed64", "double"`

func takeScalar(fn string, args []Value, i int) (string, scalar, error) {
	kind, err := takeString(fn, args, i, "kind")
	if err != nil {
		return "", scalar{}, err
	}
	s, ok := scalars[kind]
	if !ok {
		return "", scalar{}, fmt.Errorf("%s: unknown kind %q; known: %s", fn, kind, scalarList)
	}
	return kind, s, nil
}

// fitsInt32 reports whether n is in the int32 range.
func fitsInt32(n int64) bool { return n >= math.MinInt32 && n <= math.MaxInt32 }

// readScalar turns one element's wire value into a Jennifer value of kind. A
// value malformed for its kind (an int32 / uint32 / sint32 out of range, a
// bool not 0 or 1) is data (kind "protobuf"); a well-formed one Jennifer
// cannot hold (a uint64 / fixed64 above the int range, a NaN or infinity) is
// misuse ("runtime"), as asUint64 / asFloat report it.
func readScalar(kind string, u uint64) (v Value, msg string, data bool) {
	switch kind {
	case "int64", "sfixed64":
		return runtime.IntVal(int64(u)), "", false
	case "int32", "enum":
		if !fitsInt32(int64(u)) {
			return Value{}, fmt.Sprintf("%d is outside the int32 range", int64(u)), true
		}
		return runtime.IntVal(int64(u)), "", false
	case "uint32":
		if u > math.MaxUint32 {
			return Value{}, fmt.Sprintf("%d is outside the uint32 range", u), true
		}
		return runtime.IntVal(int64(u)), "", false
	case "uint64", "fixed64":
		if u > math.MaxInt64 {
			return Value{}, fmt.Sprintf("%d is above the int range", u), false
		}
		return runtime.IntVal(int64(u)), "", false
	case "sint32":
		n := unzigzag(u)
		if !fitsInt32(n) {
			return Value{}, fmt.Sprintf("%d is outside the int32 range", n), true
		}
		return runtime.IntVal(n), "", false
	case "sint64":
		return runtime.IntVal(unzigzag(u)), "", false
	case "bool":
		if u > 1 {
			return Value{}, fmt.Sprintf("a bool is 0 or 1, got %d", u), true
		}
		return runtime.BoolVal(u == 1), "", false
	case "fixed32":
		return runtime.IntVal(int64(u)), "", false
	case "sfixed32":
		return runtime.IntVal(int64(int32(uint32(u)))), "", false
	case "float":
		x := float64(math.Float32frombits(uint32(u)))
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Value{}, "not a finite number (NaN or infinity)", false
		}
		return runtime.FloatVal(x), "", false
	default: // "double"
		x := math.Float64frombits(u)
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Value{}, "not a finite number (NaN or infinity)", false
		}
		return runtime.FloatVal(x), "", false
	}
}

// writeScalar turns a Jennifer value into the wire value of kind; a value of
// the wrong type or outside the kind's range is an error message.
func writeScalar(fn, kind string, s scalar, v Value) (uint64, string) {
	switch s.result {
	case "bool":
		if v.Kind != runtime.KindBool {
			return 0, fmt.Sprintf("must be bool, got %s", v.Kind)
		}
		if v.Bool() {
			return 1, ""
		}
		return 0, ""
	case "float":
		if v.Kind != runtime.KindFloat {
			return 0, fmt.Sprintf("must be float, got %s", v.Kind)
		}
		x := v.Float()
		if err := checkFinite(fn, "value", x, kind == "float"); err != nil {
			return 0, fmt.Sprintf("%v is not a finite %s value", x, kind)
		}
		if kind == "float" {
			return uint64(math.Float32bits(float32(x))), ""
		}
		return math.Float64bits(x), ""
	}
	if v.Kind != runtime.KindInt {
		return 0, fmt.Sprintf("must be int, got %s", v.Kind)
	}
	n := v.Int()
	switch kind {
	case "int32", "enum", "sfixed32", "sint32":
		if !fitsInt32(n) {
			return 0, fmt.Sprintf("%d is outside the int32 range", n)
		}
	case "uint32", "fixed32":
		if n < 0 || n > math.MaxUint32 {
			return 0, fmt.Sprintf("%d is outside the uint32 range", n)
		}
	case "uint64", "fixed64":
		if n < 0 {
			return 0, fmt.Sprintf("%d is negative", n)
		}
	}
	switch kind {
	case "sint32", "sint64":
		return zigzag(n), ""
	case "sfixed32":
		return uint64(uint32(int32(n))), ""
	}
	return uint64(n), ""
}

// asPackedFn reads a packed repeated scalar (a "bytes" field) as a list. A
// field of the scalar's own wire type (the unpacked form, which a parser must
// also accept) reads as a one-element list. The error offset is the byte
// offset in the field's data.
func asPackedFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return readPacked(ctx, "protobuf.asPacked", args, false)
}

// asPackedTextFn reads a packed repeated scalar as a list of the values'
// exact text (textScalar): the form that holds every uint64 and every NaN or
// infinity, which asPacked refuses.
func asPackedTextFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return readPacked(ctx, "protobuf.asPackedText", args, true)
}

// asTextFn reads one scalar field of kind as its exact text (textScalar).
func asTextFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asText"
	if err := arity(fn, args, 2, "kind, protobuf.Field"); err != nil {
		return runtime.Null(), err
	}
	kind, s, err := takeScalar(fn, args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	f, err := takeField(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	if f.wire != s.wire {
		return runtime.Null(), wrongWire(fn, f, fmt.Sprintf("%q", wireName(s.wire)))
	}
	v, msg, _ := textScalar(kind, f.value)
	if msg != "" {
		return runtime.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: field %d (%s): %s", fn, f.number, kind, msg), -1)
	}
	return v, nil
}

// textScalar is one element's wire value as the text of a value of kind:
// decimal digits for the integer kinds (a uint64 / fixed64 over its whole
// range), "true" / "false", and for float / double the shortest digits that
// read back as the same float32 / float64 (`0.1`, `1e+30`, `-0`), with NaN and
// the infinities as "NaN", "Infinity" and "-Infinity" (ProtoJSON's spelling).
// Every value well-formed for its kind has a text, so the only message is a
// malformed one (data).
func textScalar(kind string, u uint64) (v Value, msg string, data bool) {
	switch kind {
	case "uint64", "fixed64":
		return runtime.StringVal(strconv.FormatUint(u, 10)), "", false
	case "float":
		return runtime.StringVal(floatText(float64(math.Float32frombits(uint32(u))), 32)), "", false
	case "double":
		return runtime.StringVal(floatText(math.Float64frombits(u), 64)), "", false
	}
	x, msg, data := readScalar(kind, u)
	if msg != "" {
		return Value{}, msg, data
	}
	if x.Kind == runtime.KindBool {
		return runtime.StringVal(strconv.FormatBool(x.Bool())), "", false
	}
	return runtime.StringVal(strconv.FormatInt(x.Int(), 10)), "", false
}

// floatText is x's shortest round-trip text at bitSize 32 or 64.
func floatText(x float64, bitSize int) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	}
	return strconv.FormatFloat(x, 'g', -1, bitSize)
}

// readPacked is asPacked (asText false: Jennifer values) and asPackedText
// (asText true: textScalar strings).
func readPacked(ctx runtime.BuiltinCtx, fn string, args []Value, asText bool) (Value, error) {
	if err := arity(fn, args, 2, "kind, protobuf.Field"); err != nil {
		return runtime.Null(), err
	}
	kind, s, err := takeScalar(fn, args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	f, err := takeField(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	conv := readScalar
	elemType := intType
	switch s.result {
	case "float":
		elemType = floatType
	case "bool":
		elemType = boolType
	}
	if asText {
		conv = textScalar
		elemType = types.PrimitiveType(types.TypeString)
	}
	bad := func(off int, msg string, data bool) error {
		msg = fmt.Sprintf("%s: field %d (%s): %s", fn, f.number, kind, msg)
		if !data {
			return fmt.Errorf("%s", msg)
		}
		return throwErr(ctx, ErrorKind, msg, off)
	}
	if f.wire == s.wire {
		v, msg, data := conv(kind, f.value)
		if msg != "" {
			return runtime.Null(), bad(-1, msg, data)
		}
		return runtime.ListVal(elemType, []Value{v}), nil
	}
	if f.wire != wireBytes {
		return runtime.Null(), wrongWire(fn, f, fmt.Sprintf(`"bytes" (packed) or %q`, wireName(s.wire)))
	}
	b := f.data
	var out []Value
	switch s.wire {
	case wireFixed32, wireFixed64:
		size := 4
		if s.wire == wireFixed64 {
			size = 8
		}
		if len(b)%size != 0 {
			return runtime.Null(), bad(len(b)-len(b)%size, fmt.Sprintf("%d bytes is not a whole number of %d-byte values", len(b), size), true)
		}
		if len(b)/size > maxPackedValues {
			return runtime.Null(), limits.Capf("%s: more than %d values", fn, maxPackedValues)
		}
		out = make([]Value, 0, len(b)/size)
		for off := 0; off < len(b); off += size {
			var u uint64
			if size == 4 {
				u = uint64(le32(b[off:]))
			} else {
				u = le64(b[off:])
			}
			v, msg, data := conv(kind, u)
			if msg != "" {
				return runtime.Null(), bad(off, fmt.Sprintf("value at offset %d: %s", off, msg), data)
			}
			out = append(out, v)
		}
	default:
		// Every varint ends in one byte below 0x80, so their count bounds the
		// values and the list is allocated once.
		n := 0
		for _, c := range b {
			if c < 0x80 {
				n++
			}
		}
		out = make([]Value, 0, min(n, maxPackedValues))
		for off := 0; off < len(b); {
			if len(out) >= maxPackedValues {
				return runtime.Null(), limits.Capf("%s: more than %d values", fn, maxPackedValues)
			}
			u, next, werr := readVarint(b, off)
			if werr != nil {
				return runtime.Null(), bad(off, werr.msg, true)
			}
			v, msg, data := conv(kind, u)
			if msg != "" {
				return runtime.Null(), bad(off, fmt.Sprintf("value at offset %d: %s", off, msg), data)
			}
			out = append(out, v)
			off = next
		}
	}
	if out == nil {
		out = []Value{}
	}
	return runtime.ListVal(elemType, out), nil
}

// ---- makers ----

// numberAnd reads (n, <one value>) for a maker.
func numberAnd(fn string, args []Value, shape string) (int64, error) {
	if err := arity(fn, args, 2, shape); err != nil {
		return 0, err
	}
	return takeNumber(fn, args, 0)
}

func varintFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.varintField"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return runtime.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireVarint, value: uint64(v)}), nil
}

func sintFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.sintField"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return runtime.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireVarint, value: zigzag(v)}), nil
}

// fixed32FieldFn takes a fixed32 (0 to 2^32 - 1) or an sfixed32 (-2^31 up).
func fixed32FieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.fixed32Field"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return runtime.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	if v < math.MinInt32 || v > math.MaxUint32 {
		return runtime.Null(), fmt.Errorf("%s: value %d is outside [%d, %d]", fn, v, math.MinInt32, uint32(math.MaxUint32))
	}
	return makeField(field{number: n, wire: wireFixed32, value: uint64(uint32(v))}), nil
}

func fixed64FieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.fixed64Field"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return runtime.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed64, value: uint64(v)}), nil
}

func takeFloatArg(fn string, args []Value, float32Range bool) (float64, error) {
	if args[1].Kind != runtime.KindFloat {
		return 0, fmt.Errorf("%s: value must be float, got %s", fn, args[1].Kind)
	}
	x := args[1].Float()
	return x, checkFinite(fn, "value", x, float32Range)
}

func floatFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.floatField"
	n, err := numberAnd(fn, args, "number, float")
	if err != nil {
		return runtime.Null(), err
	}
	x, err := takeFloatArg(fn, args, true)
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed32, value: uint64(math.Float32bits(float32(x)))}), nil
}

func doubleFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.doubleField"
	n, err := numberAnd(fn, args, "number, float")
	if err != nil {
		return runtime.Null(), err
	}
	x, err := takeFloatArg(fn, args, false)
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed64, value: math.Float64bits(x)}), nil
}

func boolFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.boolField"
	n, err := numberAnd(fn, args, "number, bool")
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindBool {
		return runtime.Null(), fmt.Errorf("%s: value must be bool, got %s", fn, args[1].Kind)
	}
	var u uint64
	if args[1].Bool() {
		u = 1
	}
	return makeField(field{number: n, wire: wireVarint, value: u}), nil
}

func stringFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.stringField"
	n, err := numberAnd(fn, args, "number, string")
	if err != nil {
		return runtime.Null(), err
	}
	s, err := takeString(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	if !utf8.ValidString(s) {
		return runtime.Null(), fmt.Errorf("%s: value is not valid UTF-8", fn)
	}
	return makeField(field{number: n, wire: wireBytes, data: []byte(s)}), nil
}

func bytesFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.bytesField"
	n, err := numberAnd(fn, args, "number, bytes")
	if err != nil {
		return runtime.Null(), err
	}
	b, err := takeBytes(fn, args, 1, "value")
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireBytes, data: fresh(b)}), nil
}

func messageFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.messageField"
	n, err := numberAnd(fn, args, "number, list of protobuf.Field")
	if err != nil {
		return runtime.Null(), err
	}
	fs, err := takeFieldList(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	return makeField(field{number: n, wire: wireBytes, data: encodeMessage(fs)}), nil
}

func packedFieldFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.packedField"
	if err := arity(fn, args, 3, "kind, number, list"); err != nil {
		return runtime.Null(), err
	}
	kind, s, err := takeScalar(fn, args, 0)
	if err != nil {
		return runtime.Null(), err
	}
	n, err := takeNumber(fn, args, 1)
	if err != nil {
		return runtime.Null(), err
	}
	if args[2].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("%s: values must be a list, got %s", fn, args[2].Kind)
	}
	items := args[2].List()
	us := make([]uint64, len(items))
	size := 0
	for i, it := range items {
		u, msg := writeScalar(fn, kind, s, it)
		if msg != "" {
			return runtime.Null(), fmt.Errorf("%s: %s element %d: %s", fn, kind, i, msg)
		}
		us[i] = u
		switch s.wire {
		case wireFixed32:
			size += 4
		case wireFixed64:
			size += 8
		default:
			size += varintLen(u)
		}
	}
	data := make([]byte, 0, size)
	for _, u := range us {
		switch s.wire {
		case wireFixed32:
			data = putLE32(data, uint32(u))
		case wireFixed64:
			data = putLE64(data, u)
		default:
			data = appendVarint(data, u)
		}
	}
	return makeField(field{number: n, wire: wireBytes, data: data}), nil
}

// ---- varints and delimited streams ----

func varintBytesFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.varintBytes"
	if err := arity(fn, args, 1, "int"); err != nil {
		return runtime.Null(), err
	}
	v, err := takeInt(fn, args, 0, "value")
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BytesVal(appendVarint(make([]byte, 0, varintLen(uint64(v))), uint64(v))), nil
}

// dataOffset reads the (bytes, offset) pair of the stream readers; offset is
// 0 to len(data).
func dataOffset(fn string, args []Value) ([]byte, int, error) {
	if err := arity(fn, args, 2, "bytes, offset"); err != nil {
		return nil, 0, err
	}
	b, err := takeBytes(fn, args, 0, "data")
	if err != nil {
		return nil, 0, err
	}
	off, err := takeInt(fn, args, 1, "offset")
	if err != nil {
		return nil, 0, err
	}
	if off < 0 || off > int64(len(b)) {
		return nil, 0, fmt.Errorf("%s: offset %d is outside [0, %d]", fn, off, len(b))
	}
	return b, int(off), nil
}

// readVarintFn reads one varint; its value is the raw 64 bits as an int (a
// value at or above 2^63 reads negative, as protobuf's int64 does).
func readVarintFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.readVarint"
	b, off, err := dataOffset(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	v, next, werr := readVarint(b, off)
	if werr != nil {
		return runtime.Null(), throwWire(ctx, fn, werr)
	}
	return runtime.NamespacedStructVal(LibraryName, "VarintRead", []runtime.StructField{
		{Name: "value", Value: runtime.IntVal(int64(v))},
		{Name: "next", Value: runtime.IntVal(int64(next))},
	}), nil
}

// readDelimitedFn reads one varint-length-prefixed message.
func readDelimitedFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.readDelimited"
	b, off, err := dataOffset(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	n, after, werr := readVarint(b, off)
	if werr != nil {
		return runtime.Null(), throwWire(ctx, fn, &wireError{kind: werr.kind, msg: "length " + werr.msg, offset: off})
	}
	if n > uint64(len(b)-after) {
		return runtime.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: length %d at offset %d is past the end of the input (%d bytes left)", fn, n, off, len(b)-after), off)
	}
	end := after + int(n)
	return runtime.NamespacedStructVal(LibraryName, "DelimitedRead", []runtime.StructField{
		{Name: "data", Value: runtime.BytesVal(fresh(b[after:end]))},
		{Name: "next", Value: runtime.IntVal(int64(end))},
	}), nil
}

// delimitedFn prefixes a message with its varint length.
func delimitedFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.delimited"
	if err := arity(fn, args, 1, "bytes"); err != nil {
		return runtime.Null(), err
	}
	b, err := takeBytes(fn, args, 0, "message")
	if err != nil {
		return runtime.Null(), err
	}
	out := make([]byte, 0, varintLen(uint64(len(b)))+len(b))
	out = appendVarint(out, uint64(len(b)))
	return runtime.BytesVal(append(out, b...)), nil
}
