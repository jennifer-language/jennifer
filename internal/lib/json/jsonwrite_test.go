// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package jsonlib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// jstr encodes a json.Value result to compact JSON for comparison.
func jstr(t *testing.T, v runtime.Value) string {
	t.Helper()
	out, err := encodeFn([]runtime.Value{v}, false)
	if err != nil {
		t.Fatalf("encode result: %v", err)
	}
	return out.Str()
}

func TestConstructors(t *testing.T) {
	if got := jstr(t, call(t, mapFn)); got != "{}" {
		t.Errorf("json.map() = %q, want {}", got)
	}
	if got := jstr(t, call(t, listFn)); got != "[]" {
		t.Errorf("json.list() = %q, want []", got)
	}
}

// list / map take an optional initial value, converted whole: the linear way to
// build a document from Jennifer values (json.Value handles included).
func TestConstructorsFromValues(t *testing.T) {
	e := doc(t, `{"a":1}`)
	xs := runtime.ListVal(parser.PrimitiveType(parser.TypeInt), []runtime.Value{e, runtime.IntVal(2), e})
	if got := jstr(t, call(t, listFn, xs)); got != `[{"a":1},2,{"a":1}]` {
		t.Errorf("json.list(xs) = %q", got)
	}
	m := runtime.MapVal(parser.PrimitiveType(parser.TypeString), parser.PrimitiveType(parser.TypeInt), []runtime.MapEntry{
		{Key: runtime.StringVal("z"), Value: runtime.IntVal(1)},
		{Key: runtime.StringVal("a"), Value: e},
	})
	if got := jstr(t, call(t, mapFn, m)); got != `{"z":1,"a":{"a":1}}` {
		t.Errorf("json.map(m) = %q", got)
	}
	for _, bad := range [][]runtime.Value{{m}, {xs, xs}} {
		if _, err := listFn(runtime.BuiltinCtx{}, bad); err == nil {
			t.Errorf("json.list(%d args, %s) accepted", len(bad), bad[0].Kind)
		}
	}
	if _, err := mapFn(runtime.BuiltinCtx{}, []runtime.Value{xs}); err == nil || !strings.Contains(err.Error(), "must be a map") {
		t.Errorf("json.map(list) err = %v", err)
	}
}

// scalar wraps one scalar as a json.Value; a list or map (or a handle of one)
// is refused, as list / map build those.
func TestScalarConstructor(t *testing.T) {
	scalarFn := lib.Builtin("scalar")
	if scalarFn == nil {
		t.Fatal("json.scalar is not registered")
	}
	for _, c := range []struct {
		v    runtime.Value
		want string
	}{
		{runtime.StringVal("a\"b"), `"a\"b"`},
		{runtime.IntVal(-7), `-7`},
		{runtime.FloatVal(2.5), `2.5`},
		{runtime.BoolVal(true), `true`},
		{runtime.Null(), `null`},
	} {
		if got := jstr(t, call(t, scalarFn, c.v)); got != c.want {
			t.Errorf("json.scalar(%v) = %q, want %q", c.v, got, c.want)
		}
	}
	xs := runtime.ListVal(parser.PrimitiveType(parser.TypeInt), []runtime.Value{runtime.IntVal(1)})
	for _, bad := range [][]runtime.Value{{xs}, {doc(t, `{"a":1}`)}, {}, {runtime.IntVal(1), runtime.IntVal(2)}} {
		if _, err := scalarFn(runtime.BuiltinCtx{}, bad); err == nil {
			t.Errorf("json.scalar(%v) accepted", bad)
		}
	}
	if _, err := scalarFn(runtime.BuiltinCtx{}, []runtime.Value{xs}); err == nil || !strings.Contains(err.Error(), "use json.list") {
		t.Errorf("json.scalar(list) err = %v", err)
	}
}

func TestSetUpsertReplaceAndRoot(t *testing.T) {
	d := doc(t, `{"a":1,"xs":[10,20]}`)
	// upsert a new key
	if got := jstr(t, call(t, setFn, d, ptr("/b"), runtime.IntVal(2))); got != `{"a":1,"xs":[10,20],"b":2}` {
		t.Errorf("upsert = %q", got)
	}
	// replace an existing key
	if got := jstr(t, call(t, setFn, d, ptr("/a"), runtime.IntVal(9))); got != `{"a":9,"xs":[10,20]}` {
		t.Errorf("replace key = %q", got)
	}
	// replace an in-range list index
	if got := jstr(t, call(t, setFn, d, ptr("/xs/1"), runtime.IntVal(99))); got != `{"a":1,"xs":[10,99]}` {
		t.Errorf("replace index = %q", got)
	}
	// empty pointer replaces the whole document
	if got := jstr(t, call(t, setFn, d, ptr(""), runtime.StringVal("x"))); got != `"x"` {
		t.Errorf("replace root = %q", got)
	}
}

func TestWritesAreNonMutating(t *testing.T) {
	d := doc(t, `{"age":40}`)
	_ = call(t, setFn, d, ptr("/age"), runtime.IntVal(41))
	if got := jstr(t, d); got != `{"age":40}` {
		t.Errorf("original mutated: %q", got)
	}
}

func TestInsertAppendRemove(t *testing.T) {
	d := doc(t, `{"xs":[1,2,3]}`)
	if got := jstr(t, call(t, insertFn, d, ptr("/xs/1"), runtime.IntVal(9))); got != `{"xs":[1,9,2,3]}` {
		t.Errorf("insert = %q", got)
	}
	if got := jstr(t, call(t, insertFn, d, ptr("/xs/-"), runtime.IntVal(9))); got != `{"xs":[1,2,3,9]}` {
		t.Errorf("insert at - = %q", got)
	}
	if got := jstr(t, call(t, appendFn, d, ptr("/xs"), runtime.IntVal(9))); got != `{"xs":[1,2,3,9]}` {
		t.Errorf("append = %q", got)
	}
	if got := jstr(t, call(t, removeFn, d, ptr("/xs/0"))); got != `{"xs":[2,3]}` {
		t.Errorf("remove index = %q", got)
	}
	if got := jstr(t, call(t, removeFn, d, ptr("/xs"))); got != `{}` {
		t.Errorf("remove key = %q", got)
	}
}

func TestMoveRenames(t *testing.T) {
	d := doc(t, `{"city":"vienna","n":1}`)
	got := jstr(t, call(t, moveFn, d, ptr("/city"), ptr("/location")))
	if got != `{"n":1,"location":"vienna"}` {
		t.Errorf("move = %q", got)
	}
}

func TestToNodeNormalizes(t *testing.T) {
	d := doc(t, `{}`)
	// a struct normalizes to a map
	p := runtime.NamespacedStructVal("", "P", []runtime.StructField{
		{Name: "x", Value: runtime.IntVal(1)},
		{Name: "y", Value: runtime.IntVal(2)},
	})
	if got := jstr(t, call(t, setFn, d, ptr("/p"), p)); got != `{"p":{"x":1,"y":2}}` {
		t.Errorf("struct store = %q", got)
	}
	// a list literal stores as an array
	xs := runtime.ListVal(parser.PrimitiveType(parser.TypeInt),
		[]runtime.Value{runtime.IntVal(1), runtime.IntVal(2)})
	if got := jstr(t, call(t, setFn, d, ptr("/xs"), xs)); got != `{"xs":[1,2]}` {
		t.Errorf("list store = %q", got)
	}
	// a json.Value stores as its tree (unwrapped)
	inner := doc(t, `{"k":true}`)
	if got := jstr(t, call(t, setFn, d, ptr("/j"), inner)); got != `{"j":{"k":true}}` {
		t.Errorf("json.Value store = %q", got)
	}
}

func TestWriteErrors(t *testing.T) {
	cases := []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
		want string
	}{
		{"set key on null root", setFn, []runtime.Value{doc(t, `null`), ptr("/a"), runtime.IntVal(1)}, "cannot set a member of null"},
		{"missing intermediate", setFn, []runtime.Value{doc(t, `{}`), ptr("/a/b"), runtime.IntVal(1)}, "no key \"a\""},
		{"set index out of range", setFn, []runtime.Value{doc(t, `[1,2]`), ptr("/5"), runtime.IntVal(1)}, "out of range"},
		{"insert index out of range", insertFn, []runtime.Value{doc(t, `[1]`), ptr("/9"), runtime.IntVal(1)}, "out of range"},
		{"remove missing key", removeFn, []runtime.Value{doc(t, `{"a":1}`), ptr("/z")}, "no key"},
		{"remove root", removeFn, []runtime.Value{doc(t, `{"a":1}`), ptr("")}, "cannot remove the whole document"},
		{"insert into non-list", insertFn, []runtime.Value{doc(t, `{"a":1}`), ptr("/a"), runtime.IntVal(1)}, "expected a list"},
	}
	for _, c := range cases {
		_, err := c.fn(runtime.BuiltinCtx{}, c.args)
		if err == nil {
			t.Errorf("%s: expected an error", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q does not contain %q", c.name, err.Error(), c.want)
		}
	}
}

// TestBuildFromScratchRoundTrips builds a nested document with the write verbs
// and confirms it encodes to the expected JSON.
func TestBuildFromScratchRoundTrips(t *testing.T) {
	v := call(t, mapFn)
	v = call(t, setFn, v, ptr("/name"), runtime.StringVal("ada"))
	v = call(t, setFn, v, ptr("/tags"), call(t, listFn))
	v = call(t, appendFn, v, ptr("/tags"), runtime.StringVal("admin"))
	v = call(t, appendFn, v, ptr("/tags"), runtime.StringVal("dev"))
	if got := jstr(t, v); got != `{"name":"ada","tags":["admin","dev"]}` {
		t.Errorf("built = %q", got)
	}
}
