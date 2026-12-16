// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package jsonlib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// optionsCase is one builtin whose options struct is an optional last
// argument (M32.13): args are the plain arguments, opts an options value
// with a cap the input reaches ("limit"), zero the options made without
// fields, and alias the deprecated xWith name.
type optionsCase struct {
	name, alias string
	args        []runtime.Value
	opts, zero  runtime.Value
}

// checkOptionalOptions calls lib.name with and without the options: the
// options form reaches the cap as alias does (each error naming its own
// call), the zero options succeed like the plain call, a non-struct options
// argument and one argument too many are refused naming lib.name.
func checkOptionalOptions(t *testing.T, c optionsCase) {
	t.Helper()
	in := interpreter.New()
	Install(in)
	x := in.LookupNamespacedBuiltin(LibraryName, c.name)
	w := in.LookupNamespacedBuiltin(LibraryName, c.alias)
	if x == nil || w == nil {
		t.Fatalf("%s.%s or %s.%s is not registered", LibraryName, c.name, LibraryName, c.alias)
	}
	fn, alias := LibraryName+"."+c.name, LibraryName+"."+c.alias
	with := func(o ...runtime.Value) []runtime.Value {
		return append(append([]runtime.Value{}, c.args...), o...)
	}
	if _, err := x(runtime.BuiltinCtx{}, with()); err != nil {
		t.Fatalf("%s without options: %v", fn, err)
	}
	if _, err := x(runtime.BuiltinCtx{}, with(c.zero)); err != nil {
		t.Errorf("%s with zero options: %v", fn, err)
	}
	_, err := x(runtime.BuiltinCtx{}, with(c.opts))
	if dataerr.KindOf(err) != "limit" || !strings.HasPrefix(err.Error(), fn+": ") {
		t.Errorf("%s with a lower cap: %v, want a limit error naming %s", fn, err, fn)
	}
	_, err = w(runtime.BuiltinCtx{}, with(c.opts))
	if dataerr.KindOf(err) != "limit" || !strings.HasPrefix(err.Error(), alias+": ") {
		t.Errorf("%s with a lower cap: %v, want a limit error naming %s", alias, err, alias)
	}
	if _, err := x(runtime.BuiltinCtx{}, with(runtime.IntVal(1))); err == nil || !strings.HasPrefix(err.Error(), fn+": ") || !strings.Contains(err.Error(), "Options") {
		t.Errorf("%s with an int as options: %v, want the options type error", fn, err)
	}
	if _, err := x(runtime.BuiltinCtx{}, with(c.zero, c.zero)); err == nil || !strings.Contains(err.Error(), fn+" expects") {
		t.Errorf("%s with an extra argument: %v, want an arity error", fn, err)
	}
}

func TestDecodeOptionalOptions(t *testing.T) {
	checkOptionalOptions(t, optionsCase{
		name: "decode", alias: "decodeWith",
		args: []runtime.Value{runtime.StringVal(`[[[1]]]`)},
		opts: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(2)}, {Name: "maxNodes", Value: runtime.IntVal(0)}}),
		zero: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(0)}, {Name: "maxNodes", Value: runtime.IntVal(0)}}),
	})
}

// json.encode takes json.EncodeOptions as an optional second argument: the
// zero options are the plain output, set ones match encodeWith.
func TestEncodeOptionalOptions(t *testing.T) {
	in := interpreter.New()
	Install(in)
	enc := in.LookupNamespacedBuiltin(LibraryName, "encode")
	encWith := in.LookupNamespacedBuiltin(LibraryName, "encodeWith")
	v := runtime.ListVal(types.PrimitiveType(types.TypeInt), []runtime.Value{runtime.IntVal(1), runtime.IntVal(2)})
	eo := func(indent int64) runtime.Value {
		return runtime.NamespacedStructVal(LibraryName, "EncodeOptions", []runtime.StructField{
			{Name: "indent", Value: runtime.IntVal(indent)},
			{Name: "sortKeys", Value: runtime.BoolVal(false)},
			{Name: "rawHtml", Value: runtime.BoolVal(false)},
			{Name: "canonical", Value: runtime.BoolVal(false)},
		})
	}
	plain, err := enc(runtime.BuiltinCtx{}, []runtime.Value{v})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := enc(runtime.BuiltinCtx{}, []runtime.Value{v, eo(0)}); err != nil || got.Str() != plain.Str() {
		t.Errorf("encode(v, EncodeOptions{}) = %q, %v; want %q", got.Str(), err, plain.Str())
	}
	got, err := enc(runtime.BuiltinCtx{}, []runtime.Value{v, eo(2)})
	want, werr := encWith(runtime.BuiltinCtx{}, []runtime.Value{v, eo(2)})
	if err != nil || werr != nil || got.Str() != want.Str() || got.Str() == plain.Str() {
		t.Errorf("encode(v, {indent: 2}) = %q, %v; encodeWith %q, %v", got.Str(), err, want.Str(), werr)
	}
	if _, err := enc(runtime.BuiltinCtx{}, []runtime.Value{v, runtime.IntVal(2)}); err == nil || !strings.Contains(err.Error(), "json.encode: options must be a json.EncodeOptions") {
		t.Errorf("encode(v, 2): %v", err)
	}
	if _, err := enc(runtime.BuiltinCtx{}, []runtime.Value{v, eo(0), eo(0)}); err == nil || !strings.Contains(err.Error(), "json.encode expects 1 or 2 arguments") {
		t.Errorf("encode with 3 arguments: %v", err)
	}
}
