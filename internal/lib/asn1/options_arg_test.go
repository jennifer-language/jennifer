// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/runtime"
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
		args: []runtime.Value{runtime.BytesVal([]byte{0x30, 0x09, 0x02, 0x01, 0x01, 0x02, 0x01, 0x02, 0x02, 0x01, 0x03})},
		opts: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(0)}, {Name: "maxNodes", Value: runtime.IntVal(2)}}),
		zero: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(0)}, {Name: "maxNodes", Value: runtime.IntVal(0)}}),
	})
}
