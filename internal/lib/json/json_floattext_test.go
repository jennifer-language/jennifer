// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package jsonlib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// A number with a fraction or exponent is written back as it was read:
// trailing zeros and digits past a float64's precision survive an edit
// elsewhere in the document, a merge patch and indentation.
func TestDecodedFloatKeepsItsText(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	call := func(name string, args ...runtime.Value) runtime.Value {
		t.Helper()
		v, err := lib.Builtin(name)(ctx, args)
		if err != nil {
			t.Fatalf("json.%s: %v", name, err)
		}
		return v
	}
	str := runtime.StringVal
	doc := func(src string) runtime.Value {
		t.Helper()
		n, err := decodeFn([]runtime.Value{str(src)})
		if err != nil {
			t.Fatalf("decode %s: %v", src, err)
		}
		return lib.Wrap(n)
	}
	encode := func(v runtime.Value) string {
		t.Helper()
		s, err := encodeFn([]runtime.Value{v}, false)
		if err != nil {
			t.Fatal(err)
		}
		return s.Str()
	}

	const src = `{"a":5.40,"b":[1.0,1.00,-0.0,1E5,1e+2,0.12345678901234567890],"n":7}`
	v := doc(src)
	if got := encode(v); got != src {
		t.Errorf("round trip:\n got %s\nwant %s", got, src)
	}
	if got := encode(call("set", v, str("/n"), runtime.IntVal(8))); got != `{"a":5.40,"b":[1.0,1.00,-0.0,1E5,1e+2,0.12345678901234567890],"n":8}` {
		t.Errorf("after set: %s", got)
	}
	if got := encode(call("get", v, str("/a"))); got != "5.40" {
		t.Errorf("get: %s", got)
	}
	// A decoded number put into another document keeps its digits too.
	if got := encode(call("set", call("map"), str("/x"), doc("5.40"))); got != `{"x":5.40}` {
		t.Errorf("set of a decoded number: %s", got)
	}
	patched, err := mergePatchFn([]runtime.Value{v, doc(`{"b":null,"n":2.50}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got := encode(patched); got != `{"a":5.40,"n":2.50}` {
		t.Errorf("mergePatch: %s", got)
	}

	for p, want := range map[string]string{"/a": "5.40", "/b/1": "1.00", "/b/5": "0.12345678901234567890"} {
		if got := call("asDecimal", v, str(p)).Display(); got != want {
			t.Errorf("asDecimal %s = %s, want %s", p, got, want)
		}
	}

	// The text is not part of the value.
	if !doc("[5.40]").Equal(doc("[5.4]")) || !doc("[1.0]").Equal(doc("[1]")) {
		t.Error("5.40 == 5.4 and 1.0 == 1")
	}
	if got := call("asFloat", v, str("/a")).Float(); got != 5.4 {
		t.Errorf("asFloat = %v", got)
	}
	// A float value written into the document has no text of its own.
	if got := encode(call("set", v, str(""), runtime.FloatVal(5.40))); got != "5.4" {
		t.Errorf("a written float: %s", got)
	}

	// Canonical form keeps ECMAScript's text.
	e := &encoder{canonical: true, sortKeys: true, rawHtml: true}
	got, err := e.run("json.encode", doc("[5.40,1E5,1.0]"))
	if err != nil || got.Str() != "[5.4,100000,1]" {
		t.Errorf("canonical: %v, %v", got, err)
	}
}
