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
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// LibraryName is the namespace prefix (`protobuf.`) and the `use` name.
const LibraryName = "protobuf"

// ErrorKind is the kind of every error raised for malformed wire data.
const ErrorKind = "protobuf"

type Value = interpreter.Value

var (
	intType   = parser.PrimitiveType(parser.TypeInt)
	floatType = parser.PrimitiveType(parser.TypeFloat)
	boolType  = parser.PrimitiveType(parser.TypeBool)
	fieldType = parser.NamespacedStructType(LibraryName, "Field")
)

// Install registers the protobuf surface.
func Install(in *interpreter.Interpreter) {
	// One field occurrence: value holds a varint or a fixed32 / fixed64's raw
	// bits, data a length-delimited payload; the other is 0 / empty.
	in.RegisterNamespacedStruct(LibraryName, "Field", []parser.StructField{
		{Name: "number", Type: intType},
		{Name: "wire", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "value", Type: intType},
		{Name: "data", Type: parser.PrimitiveType(parser.TypeBytes)},
	})
	in.RegisterNamespacedStruct(LibraryName, "VarintRead", []parser.StructField{
		{Name: "value", Type: intType},
		{Name: "next", Type: intType},
	})
	in.RegisterNamespacedStruct(LibraryName, "DelimitedRead", []parser.StructField{
		{Name: "data", Type: parser.PrimitiveType(parser.TypeBytes)},
		{Name: "next", Type: intType},
	})
	// Malformed wire data, kind "protobuf" (a reached cap is a plain
	// Error{kind: "limit"}); offset is the byte offset of the failing field,
	// -1 where no input offset applies (a typed reader given a Field).
	in.RegisterNamespacedStruct(LibraryName, "ProtobufError", []parser.StructField{
		{Name: "kind", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "message", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "offset", Type: intType},
	})

	in.RegisterNamespacedOwned(LibraryName, "decode", decodeFn)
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
func throwErr(ctx interpreter.BuiltinCtx, kind, message string, offset int) error {
	v := interpreter.NamespacedStructVal(LibraryName, "ProtobufError", []interpreter.StructField{
		{Name: "kind", Value: interpreter.StringVal(kind)},
		{Name: "message", Value: interpreter.StringVal(message)},
		{Name: "offset", Value: interpreter.IntVal(int64(offset))},
	})
	return &interpreter.ErrorSignal{Value: v, File: ctx.File, Line: ctx.Line, Col: ctx.Col}
}

// throwWire raises a codec failure, its message prefixed with the call.
// A reached cap is a plain Error{kind: "limit"}, as every generic kind is.
func throwWire(ctx interpreter.BuiltinCtx, fn string, e *wireError) error {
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
	if args[i].Kind != interpreter.KindInt {
		return 0, fmt.Errorf("%s: %s must be int, got %s", fn, role, args[i].Kind)
	}
	return args[i].Int(), nil
}

func takeBytes(fn string, args []Value, i int, role string) ([]byte, error) {
	if args[i].Kind != interpreter.KindBytes {
		return nil, fmt.Errorf("%s: %s must be bytes, got %s", fn, role, args[i].Kind)
	}
	return args[i].Bytes(), nil
}

func takeString(fn string, args []Value, i int, role string) (string, error) {
	if args[i].Kind != interpreter.KindString {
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

// checkFinite refuses NaN / infinity and, for a float32, a magnitude beyond
// its range (within it the conversion rounds to nearest).
func checkFinite(fn, what string, x float64, float32Range bool) error {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return fmt.Errorf("%s: %s is not a finite number (NaN or infinity)", fn, what)
	}
	if float32Range && math.Abs(x) > math.MaxFloat32 {
		return fmt.Errorf("%s: %s %v is outside the float32 range", fn, what, x)
	}
	return nil
}

// takeField reads a protobuf.Field argument and checks it is one encode can
// write as is: a field number in range, a known wire, value 0 for "bytes",
// empty data for the others and a fixed32 value within 32 bits.
func takeField(fn string, v Value) (field, error) {
	if v.Kind != interpreter.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Field" {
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
	if v.Kind != interpreter.KindList {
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
	return interpreter.NamespacedStructVal(LibraryName, "Field", []interpreter.StructField{
		{Name: "number", Value: interpreter.IntVal(f.number)},
		{Name: "wire", Value: interpreter.StringVal(wireName(f.wire))},
		{Name: "value", Value: interpreter.IntVal(int64(f.value))},
		{Name: "data", Value: interpreter.BytesVal(f.data)},
	})
}

func fieldList(fs []field) Value {
	out := make([]Value, len(fs))
	for i, f := range fs {
		out[i] = makeField(f)
	}
	return interpreter.ListVal(fieldType, out)
}

func fresh(b []byte) []byte {
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// ---- decode / encode / lookup ----

func decodeFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.decode"
	if err := arity(fn, args, 1, "bytes"); err != nil {
		return interpreter.Null(), err
	}
	b, err := takeBytes(fn, args, 0, "argument")
	if err != nil {
		return interpreter.Null(), err
	}
	fs, werr := decodeMessage(b)
	if werr != nil {
		return interpreter.Null(), throwWire(ctx, fn, werr)
	}
	return fieldList(fs), nil
}

func encodeFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.encode"
	if err := arity(fn, args, 1, "list of protobuf.Field"); err != nil {
		return interpreter.Null(), err
	}
	fs, err := takeFieldList(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.BytesVal(encodeMessage(fs)), nil
}

// matching returns the elements of a field list with the given number,
// checking each is a protobuf.Field.
func matching(fn string, args []Value) ([]Value, int64, error) {
	if err := arity(fn, args, 2, "list of protobuf.Field, number"); err != nil {
		return nil, 0, err
	}
	if args[0].Kind != interpreter.KindList {
		return nil, 0, fmt.Errorf("%s: fields must be a list of protobuf.Field, got %s", fn, args[0].Kind)
	}
	num, err := takeNumber(fn, args, 1)
	if err != nil {
		return nil, 0, err
	}
	var out []Value
	for i, it := range args[0].List() {
		if it.Kind != interpreter.KindStruct || it.StructNS() != LibraryName || it.StructName() != "Field" {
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

func findFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	out, _, err := matching("protobuf.find", args)
	if err != nil {
		return interpreter.Null(), err
	}
	if out == nil {
		out = []Value{}
	}
	return interpreter.ListVal(fieldType, out), nil
}

func firstFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.first"
	out, num, err := matching(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if len(out) == 0 {
		return interpreter.Null(), fmt.Errorf("%s: no field %d", fn, num)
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
func asSintFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asSint"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	switch f.wire {
	case wireVarint:
		return interpreter.IntVal(unzigzag(f.value)), nil
	case wireFixed32:
		return interpreter.IntVal(int64(int32(uint32(f.value)))), nil
	case wireFixed64:
		return interpreter.IntVal(int64(f.value)), nil
	}
	return interpreter.Null(), wrongWire(fn, f, `"varint", "fixed32" or "fixed64"`)
}

// asUint64Fn reads a uint64 / fixed64 (or uint32 / fixed32): a value above the
// int64 range is an error, as Jennifer has no unsigned 64-bit int.
func asUint64Fn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asUint64"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if f.wire == wireBytes {
		return interpreter.Null(), wrongWire(fn, f, `"varint", "fixed32" or "fixed64"`)
	}
	if f.value > math.MaxInt64 {
		return interpreter.Null(), fmt.Errorf("%s: field %d: %d is above the int range", fn, f.number, f.value)
	}
	return interpreter.IntVal(int64(f.value)), nil
}

// asBoolFn reads a bool: a varint of 0 or 1, anything else an error.
func asBoolFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asBool"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if f.wire != wireVarint {
		return interpreter.Null(), wrongWire(fn, f, `"varint"`)
	}
	if f.value > 1 {
		return interpreter.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: field %d: a bool is 0 or 1, got %d", fn, f.number, f.value), -1)
	}
	return interpreter.BoolVal(f.value == 1), nil
}

func asFloatFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asFloat"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if f.wire != wireFixed32 {
		return interpreter.Null(), wrongWire(fn, f, `"fixed32"`)
	}
	x := float64(math.Float32frombits(uint32(f.value)))
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return interpreter.Null(), fmt.Errorf("%s: field %d is not a finite number (NaN or infinity)", fn, f.number)
	}
	return interpreter.FloatVal(x), nil
}

func asDoubleFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asDouble"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if f.wire != wireFixed64 {
		return interpreter.Null(), wrongWire(fn, f, `"fixed64"`)
	}
	x := math.Float64frombits(f.value)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return interpreter.Null(), fmt.Errorf("%s: field %d is not a finite number (NaN or infinity)", fn, f.number)
	}
	return interpreter.FloatVal(x), nil
}

func asStringFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asString"
	f, err := oneField(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	if f.wire != wireBytes {
		return interpreter.Null(), wrongWire(fn, f, `"bytes"`)
	}
	if !utf8.Valid(f.data) {
		return interpreter.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: field %d is not valid UTF-8", fn, f.number), -1)
	}
	return interpreter.StringVal(string(f.data)), nil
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
		return interpreter.IntVal(int64(u)), "", false
	case "int32", "enum":
		if !fitsInt32(int64(u)) {
			return Value{}, fmt.Sprintf("%d is outside the int32 range", int64(u)), true
		}
		return interpreter.IntVal(int64(u)), "", false
	case "uint32":
		if u > math.MaxUint32 {
			return Value{}, fmt.Sprintf("%d is outside the uint32 range", u), true
		}
		return interpreter.IntVal(int64(u)), "", false
	case "uint64", "fixed64":
		if u > math.MaxInt64 {
			return Value{}, fmt.Sprintf("%d is above the int range", u), false
		}
		return interpreter.IntVal(int64(u)), "", false
	case "sint32":
		n := unzigzag(u)
		if !fitsInt32(n) {
			return Value{}, fmt.Sprintf("%d is outside the int32 range", n), true
		}
		return interpreter.IntVal(n), "", false
	case "sint64":
		return interpreter.IntVal(unzigzag(u)), "", false
	case "bool":
		if u > 1 {
			return Value{}, fmt.Sprintf("a bool is 0 or 1, got %d", u), true
		}
		return interpreter.BoolVal(u == 1), "", false
	case "fixed32":
		return interpreter.IntVal(int64(u)), "", false
	case "sfixed32":
		return interpreter.IntVal(int64(int32(uint32(u)))), "", false
	case "float":
		x := float64(math.Float32frombits(uint32(u)))
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Value{}, "not a finite number (NaN or infinity)", false
		}
		return interpreter.FloatVal(x), "", false
	default: // "double"
		x := math.Float64frombits(u)
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Value{}, "not a finite number (NaN or infinity)", false
		}
		return interpreter.FloatVal(x), "", false
	}
}

// writeScalar turns a Jennifer value into the wire value of kind; a value of
// the wrong type or outside the kind's range is an error message.
func writeScalar(fn, kind string, s scalar, v Value) (uint64, string) {
	switch s.result {
	case "bool":
		if v.Kind != interpreter.KindBool {
			return 0, fmt.Sprintf("must be bool, got %s", v.Kind)
		}
		if v.Bool() {
			return 1, ""
		}
		return 0, ""
	case "float":
		if v.Kind != interpreter.KindFloat {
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
	if v.Kind != interpreter.KindInt {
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
func asPackedFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.asPacked"
	if err := arity(fn, args, 2, "protobuf.Field, kind"); err != nil {
		return interpreter.Null(), err
	}
	f, err := takeField(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	kind, s, err := takeScalar(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	elemType := intType
	switch s.result {
	case "float":
		elemType = floatType
	case "bool":
		elemType = boolType
	}
	bad := func(off int, msg string, data bool) error {
		msg = fmt.Sprintf("%s: field %d (%s): %s", fn, f.number, kind, msg)
		if !data {
			return fmt.Errorf("%s", msg)
		}
		return throwErr(ctx, ErrorKind, msg, off)
	}
	if f.wire == s.wire {
		v, msg, data := readScalar(kind, f.value)
		if msg != "" {
			return interpreter.Null(), bad(-1, msg, data)
		}
		return interpreter.ListVal(elemType, []Value{v}), nil
	}
	if f.wire != wireBytes {
		return interpreter.Null(), wrongWire(fn, f, fmt.Sprintf(`"bytes" (packed) or %q`, wireName(s.wire)))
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
			return interpreter.Null(), bad(len(b)-len(b)%size, fmt.Sprintf("%d bytes is not a whole number of %d-byte values", len(b), size), true)
		}
		if len(b)/size > maxFields {
			return interpreter.Null(), limits.Capf("%s: more than %d values", fn, maxFields)
		}
		out = make([]Value, 0, len(b)/size)
		for off := 0; off < len(b); off += size {
			var u uint64
			if size == 4 {
				u = uint64(le32(b[off:]))
			} else {
				u = le64(b[off:])
			}
			v, msg, data := readScalar(kind, u)
			if msg != "" {
				return interpreter.Null(), bad(off, fmt.Sprintf("value at offset %d: %s", off, msg), data)
			}
			out = append(out, v)
		}
	default:
		for off := 0; off < len(b); {
			if len(out) >= maxFields {
				return interpreter.Null(), limits.Capf("%s: more than %d values", fn, maxFields)
			}
			u, next, werr := readVarint(b, off)
			if werr != nil {
				return interpreter.Null(), bad(off, werr.msg, true)
			}
			v, msg, data := readScalar(kind, u)
			if msg != "" {
				return interpreter.Null(), bad(off, fmt.Sprintf("value at offset %d: %s", off, msg), data)
			}
			out = append(out, v)
			off = next
		}
	}
	if out == nil {
		out = []Value{}
	}
	return interpreter.ListVal(elemType, out), nil
}

// ---- makers ----

// numberAnd reads (n, <one value>) for a maker.
func numberAnd(fn string, args []Value, shape string) (int64, error) {
	if err := arity(fn, args, 2, shape); err != nil {
		return 0, err
	}
	return takeNumber(fn, args, 0)
}

func varintFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.varintField"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return interpreter.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireVarint, value: uint64(v)}), nil
}

func sintFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.sintField"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return interpreter.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireVarint, value: zigzag(v)}), nil
}

// fixed32FieldFn takes a fixed32 (0 to 2^32 - 1) or an sfixed32 (-2^31 up).
func fixed32FieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.fixed32Field"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return interpreter.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	if v < math.MinInt32 || v > math.MaxUint32 {
		return interpreter.Null(), fmt.Errorf("%s: value %d is outside [%d, %d]", fn, v, math.MinInt32, uint32(math.MaxUint32))
	}
	return makeField(field{number: n, wire: wireFixed32, value: uint64(uint32(v))}), nil
}

func fixed64FieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.fixed64Field"
	n, err := numberAnd(fn, args, "number, int")
	if err != nil {
		return interpreter.Null(), err
	}
	v, err := takeInt(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed64, value: uint64(v)}), nil
}

func takeFloatArg(fn string, args []Value, float32Range bool) (float64, error) {
	if args[1].Kind != interpreter.KindFloat {
		return 0, fmt.Errorf("%s: value must be float, got %s", fn, args[1].Kind)
	}
	x := args[1].Float()
	return x, checkFinite(fn, "value", x, float32Range)
}

func floatFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.floatField"
	n, err := numberAnd(fn, args, "number, float")
	if err != nil {
		return interpreter.Null(), err
	}
	x, err := takeFloatArg(fn, args, true)
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed32, value: uint64(math.Float32bits(float32(x)))}), nil
}

func doubleFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.doubleField"
	n, err := numberAnd(fn, args, "number, float")
	if err != nil {
		return interpreter.Null(), err
	}
	x, err := takeFloatArg(fn, args, false)
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireFixed64, value: math.Float64bits(x)}), nil
}

func boolFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.boolField"
	n, err := numberAnd(fn, args, "number, bool")
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindBool {
		return interpreter.Null(), fmt.Errorf("%s: value must be bool, got %s", fn, args[1].Kind)
	}
	var u uint64
	if args[1].Bool() {
		u = 1
	}
	return makeField(field{number: n, wire: wireVarint, value: u}), nil
}

func stringFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.stringField"
	n, err := numberAnd(fn, args, "number, string")
	if err != nil {
		return interpreter.Null(), err
	}
	s, err := takeString(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	if !utf8.ValidString(s) {
		return interpreter.Null(), fmt.Errorf("%s: value is not valid UTF-8", fn)
	}
	return makeField(field{number: n, wire: wireBytes, data: []byte(s)}), nil
}

func bytesFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.bytesField"
	n, err := numberAnd(fn, args, "number, bytes")
	if err != nil {
		return interpreter.Null(), err
	}
	b, err := takeBytes(fn, args, 1, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireBytes, data: fresh(b)}), nil
}

func messageFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.messageField"
	n, err := numberAnd(fn, args, "number, list of protobuf.Field")
	if err != nil {
		return interpreter.Null(), err
	}
	fs, err := takeFieldList(fn, args[1])
	if err != nil {
		return interpreter.Null(), err
	}
	return makeField(field{number: n, wire: wireBytes, data: encodeMessage(fs)}), nil
}

func packedFieldFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.packedField"
	if err := arity(fn, args, 3, "number, kind, list"); err != nil {
		return interpreter.Null(), err
	}
	n, err := takeNumber(fn, args, 0)
	if err != nil {
		return interpreter.Null(), err
	}
	kind, s, err := takeScalar(fn, args, 1)
	if err != nil {
		return interpreter.Null(), err
	}
	if args[2].Kind != interpreter.KindList {
		return interpreter.Null(), fmt.Errorf("%s: values must be a list, got %s", fn, args[2].Kind)
	}
	items := args[2].List()
	us := make([]uint64, len(items))
	size := 0
	for i, it := range items {
		u, msg := writeScalar(fn, kind, s, it)
		if msg != "" {
			return interpreter.Null(), fmt.Errorf("%s: %s element %d: %s", fn, kind, i, msg)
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

func varintBytesFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.varintBytes"
	if err := arity(fn, args, 1, "int"); err != nil {
		return interpreter.Null(), err
	}
	v, err := takeInt(fn, args, 0, "value")
	if err != nil {
		return interpreter.Null(), err
	}
	return interpreter.BytesVal(appendVarint(make([]byte, 0, varintLen(uint64(v))), uint64(v))), nil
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
func readVarintFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.readVarint"
	b, off, err := dataOffset(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	v, next, werr := readVarint(b, off)
	if werr != nil {
		return interpreter.Null(), throwWire(ctx, fn, werr)
	}
	return interpreter.NamespacedStructVal(LibraryName, "VarintRead", []interpreter.StructField{
		{Name: "value", Value: interpreter.IntVal(int64(v))},
		{Name: "next", Value: interpreter.IntVal(int64(next))},
	}), nil
}

// readDelimitedFn reads one varint-length-prefixed message.
func readDelimitedFn(ctx interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.readDelimited"
	b, off, err := dataOffset(fn, args)
	if err != nil {
		return interpreter.Null(), err
	}
	n, after, werr := readVarint(b, off)
	if werr != nil {
		return interpreter.Null(), throwWire(ctx, fn, &wireError{kind: werr.kind, msg: "length " + werr.msg, offset: off})
	}
	if n > uint64(len(b)-after) {
		return interpreter.Null(), throwErr(ctx, ErrorKind, fmt.Sprintf("%s: length %d at offset %d is past the end of the input (%d bytes left)", fn, n, off, len(b)-after), off)
	}
	end := after + int(n)
	return interpreter.NamespacedStructVal(LibraryName, "DelimitedRead", []interpreter.StructField{
		{Name: "data", Value: interpreter.BytesVal(fresh(b[after:end]))},
		{Name: "next", Value: interpreter.IntVal(int64(end))},
	}), nil
}

// delimitedFn prefixes a message with its varint length.
func delimitedFn(_ interpreter.BuiltinCtx, args []Value) (Value, error) {
	const fn = "protobuf.delimited"
	if err := arity(fn, args, 1, "bytes"); err != nil {
		return interpreter.Null(), err
	}
	b, err := takeBytes(fn, args, 0, "message")
	if err != nil {
		return interpreter.Null(), err
	}
	out := make([]byte, 0, varintLen(uint64(len(b)))+len(b))
	out = appendVarint(out, uint64(len(b)))
	return interpreter.BytesVal(append(out, b...)), nil
}
