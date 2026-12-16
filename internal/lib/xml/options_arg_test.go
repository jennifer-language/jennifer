// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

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
		args: []runtime.Value{runtime.StringVal(`<a><b><c/></b></a>`)},
		opts: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(2)}, {Name: "maxNodes", Value: runtime.IntVal(0)}}),
		zero: runtime.NamespacedStructVal(LibraryName, "DecodeOptions", []runtime.StructField{{Name: "maxDepth", Value: runtime.IntVal(0)}, {Name: "maxNodes", Value: runtime.IntVal(0)}}),
	})
}

// xml.reader takes xml.DecodeOptions as an optional second argument, as
// readerWith does; a non-struct options argument and a third argument are
// refused naming xml.reader.
func TestReaderOptionalOptions(t *testing.T) {
	reader, readerWith := readerBuiltin(t, "reader"), readerBuiltin(t, "readerWith")
	next := readerBuiltin(t, "next")
	drain := func(r runtime.Value) (runtime.Value, error) {
		for {
			ev, err := next(noCtx, []runtime.Value{r})
			if err != nil || strings.Contains(ev.Display(), `"eof"`) {
				return ev, err
			}
		}
	}
	doc := sval(`<a><b><c/></b></a>`)
	low := xmlOpts(2, 0, runtime.Null())
	for name, fn := range map[string]runtime.Builtin{"xml.reader": reader, "xml.readerWith": readerWith} {
		r, err := fn(noCtx, []runtime.Value{doc, low})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := drain(r); dataerr.KindOf(err) != "limit" {
			t.Errorf("%s with maxDepth 2: %v, want limit", name, err)
		}
	}
	r, err := reader(noCtx, []runtime.Value{doc, xmlOpts(0, 0, runtime.Null())})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drain(r); err != nil {
		t.Errorf("reader with zero options: %v", err)
	}
	if _, err := reader(noCtx, []runtime.Value{doc, runtime.IntVal(1)}); err == nil || !strings.HasPrefix(err.Error(), "xml.reader: argument 2 must be a xml.DecodeOptions") {
		t.Errorf("reader(doc, 1): %v", err)
	}
	if _, err := reader(noCtx, []runtime.Value{doc, low, low}); err == nil || !strings.Contains(err.Error(), "xml.reader expects 1 or 2 arguments") {
		t.Errorf("reader with 3 arguments: %v", err)
	}
}
