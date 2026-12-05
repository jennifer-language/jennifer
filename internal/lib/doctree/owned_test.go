// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"testing"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// TestOwnedResults calls every builtin in ownedResults twice, overwrites the
// first result (each list element, each struct field) and checks that the
// document and the second result still read the same: a binding site stores
// these results without a copy (M30.6).
func TestOwnedResults(t *testing.T) {
	lib := &Lib{Name: "t", TimeNode: testLib.TimeNode, AsTime: func(n Node) (stdtime.Time, error) {
		return stdtime.Parse(stdtime.RFC3339Nano, n.Str())
	}, IntKeys: true, KeepBytes: true}
	doc := lib.Wrap(MapIntKeys(
		[]string{"names", "nums", "when", "1"},
		[]bool{false, false, false, true},
		[]Node{
			List([]Node{String("a"), String("b")}),
			List([]Node{Int(1), Int(2)}),
			Datetime("2026-12-02T10:00:00Z", 7),
			Bytes([]byte{1, 2}),
		}))
	cases := []struct {
		name, ptr string
	}{
		{"keys", ""}, {"asStrings", "/names"}, {"asInts", "/nums"},
		{"asFloats", "/nums"}, {"asDatetime", "/when"},
		{"keyKinds", ""}, {"asBytes", "/1"},
	}
	for _, c := range cases {
		if !ownedResults[c.name] {
			t.Fatalf("%s is not in ownedResults", c.name)
		}
		fn := lib.Builtin(c.name)
		call := func() interpreter.Value {
			v, err := fn(interpreter.BuiltinCtx{}, []interpreter.Value{doc, interpreter.StringVal(c.ptr)})
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			return v
		}
		first, second := call(), call()
		want := second.Display()
		switch first.Kind {
		case interpreter.KindList:
			for k := range first.List() {
				first.List()[k] = interpreter.IntVal(-1)
			}
		case interpreter.KindStruct:
			for k := range first.Fields() {
				first.Fields()[k].Value = interpreter.IntVal(-1)
			}
		case interpreter.KindBytes:
			for k := range first.Bytes() {
				first.Bytes()[k] = 0xff
			}
		default:
			t.Fatalf("%s: unexpected result kind %v", c.name, first.Kind)
		}
		if got := call().Display(); got != want {
			t.Fatalf("%s: the document changed: %s, want %s", c.name, got, want)
		}
		if got := second.Display(); got != want {
			t.Fatalf("%s: two calls share a result: %s, want %s", c.name, got, want)
		}
	}
	for name := range ownedResults {
		if lib.Builtin(name) == nil {
			t.Errorf("ownedResults names %s, which the library does not register", name)
		}
	}
}
