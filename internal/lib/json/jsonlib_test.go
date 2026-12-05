// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package jsonlib

import (
	"math"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func enc(t *testing.T, v runtime.Value) string {
	t.Helper()
	out, err := encodeFn([]runtime.Value{v}, false)
	if err != nil {
		t.Fatalf("encode(%v): %v", v, err)
	}
	return out.Str()
}

// dec decodes s and materialises the node tree as interpreter Values, so the
// structural assertions below read like the language-level shapes.
func dec(t *testing.T, s string) runtime.Value {
	t.Helper()
	out, err := decodeFn([]runtime.Value{runtime.StringVal(s)})
	if err != nil {
		t.Fatalf("decode(%q): %v", s, err)
	}
	return toValue(out)
}

// toValue renders a node as the equivalent interpreter Value tree (tests only).
func toValue(n node) runtime.Value {
	switch n.Kind() {
	case doctree.KindList:
		out := make([]runtime.Value, n.Len())
		for i, e := range n.Elems() {
			out[i] = toValue(e)
		}
		return runtime.GenericListVal(out)
	case doctree.KindMap:
		entries := make([]runtime.MapEntry, n.Len())
		for i, e := range n.Elems() {
			entries[i] = runtime.MapEntry{Key: runtime.StringVal(n.Key(i)), Value: toValue(e)}
		}
		return runtime.GenericMapVal(entries)
	}
	return n.ScalarValue()
}

func TestEncodeScalars(t *testing.T) {
	cases := []struct {
		v    runtime.Value
		want string
	}{
		{runtime.Null(), "null"},
		{runtime.BoolVal(true), "true"},
		{runtime.BoolVal(false), "false"},
		{runtime.IntVal(42), "42"},
		{runtime.IntVal(-7), "-7"},
		{runtime.FloatVal(3.5), "3.5"},
		{runtime.FloatVal(2.0), "2.0"}, // float keeps a decimal so it round-trips as float
		{runtime.StringVal("hi\n\"x\""), `"hi\n\"x\""`},
		{runtime.BytesVal([]byte("hi")), `"aGk="`},
		// OF-003: HTML-sensitive characters escape to \u00xx (Go's default), so a
		// value embedded in <script> or an attribute cannot break out. Output stays
		// valid JSON and decodes to the identical string.
		{runtime.StringVal("</script><b>a&b</b>"), `"\u003c/script\u003e\u003cb\u003ea\u0026b\u003c/b\u003e"`},
		{runtime.StringVal("a\u2028b\u2029c"), `"a\u2028b\u2029c"`},
	}
	for _, c := range cases {
		if got := enc(t, c.v); got != c.want {
			t.Errorf("encode(%v) = %q, want %q", c.v, got, c.want)
		}
	}
}

func TestEncodeCompound(t *testing.T) {
	list := runtime.ListVal(parser.PrimitiveType(parser.TypeInt), []runtime.Value{
		runtime.IntVal(1), runtime.IntVal(2),
	})
	if got := enc(t, list); got != "[1,2]" {
		t.Errorf("list = %q", got)
	}
	m := runtime.MapVal(parser.PrimitiveType(parser.TypeString), parser.PrimitiveType(parser.TypeInt),
		[]runtime.MapEntry{
			{Key: runtime.StringVal("a"), Value: runtime.IntVal(1)},
			{Key: runtime.StringVal("b"), Value: runtime.IntVal(2)},
		})
	if got := enc(t, m); got != `{"a":1,"b":2}` {
		t.Errorf("map = %q", got)
	}
	st := runtime.StructVal("Point", []runtime.StructField{
		{Name: "x", Value: runtime.IntVal(3)},
		{Name: "y", Value: runtime.IntVal(4)},
	})
	if got := enc(t, st); got != `{"x":3,"y":4}` {
		t.Errorf("struct = %q", got)
	}
}

func TestEncodePretty(t *testing.T) {
	m := runtime.MapVal(parser.PrimitiveType(parser.TypeString), parser.PrimitiveType(parser.TypeInt),
		[]runtime.MapEntry{{Key: runtime.StringVal("a"), Value: runtime.IntVal(1)}})
	out, err := encodeFn([]runtime.Value{m}, true)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": 1\n}"
	if out.Str() != want {
		t.Errorf("pretty = %q, want %q", out.Str(), want)
	}
	// empty collections stay compact even when pretty
	empty := runtime.ListVal(parser.PrimitiveType(parser.TypeInt), nil)
	got, _ := encodeFn([]runtime.Value{empty}, true)
	if got.Str() != "[]" {
		t.Errorf("empty pretty list = %q, want []", got.Str())
	}
}

func TestEncodeErrors(t *testing.T) {
	// non-string map key
	badKey := runtime.MapVal(parser.PrimitiveType(parser.TypeInt), parser.PrimitiveType(parser.TypeInt),
		[]runtime.MapEntry{{Key: runtime.IntVal(1), Value: runtime.IntVal(2)}})
	if _, err := encodeFn([]runtime.Value{badKey}, false); err == nil {
		t.Error("expected error for non-string map key")
	}
	// non-finite float
	if _, err := encodeFn([]runtime.Value{runtime.FloatVal(math.Inf(1))}, false); err == nil {
		t.Error("expected error for non-finite float")
	}
	// arity
	if _, err := encodeFn(nil, false); err == nil {
		t.Error("expected arity error")
	}
}

func TestDecodeScalars(t *testing.T) {
	if v := dec(t, "null"); v.Kind != runtime.KindNull {
		t.Errorf("null -> %v", v.Kind)
	}
	if v := dec(t, "true"); v.Kind != runtime.KindBool || !v.Bool() {
		t.Errorf("true -> %v", v)
	}
	if v := dec(t, "42"); v.Kind != runtime.KindInt || v.Int() != 42 {
		t.Errorf("42 -> %v", v)
	}
	if v := dec(t, "-7"); v.Kind != runtime.KindInt || v.Int() != -7 {
		t.Errorf("-7 -> %v", v)
	}
	// integral vs non-integral
	for _, s := range []string{"3.14", "1.0", "1e3", "2E2"} {
		if v := dec(t, s); v.Kind != runtime.KindFloat {
			t.Errorf("%s -> %v, want float", s, v.Kind)
		}
	}
	if v := dec(t, `"a\nb"`); v.Kind != runtime.KindString || v.Str() != "a\nb" {
		t.Errorf("escaped string -> %q", v.Str())
	}
	// \u escape + surrogate pair (emoji)
	if v := dec(t, `"A😀"`); v.Str() != "A\U0001F600" {
		t.Errorf("unicode escapes -> %q", v.Str())
	}
}

func TestDecodeCompound(t *testing.T) {
	v := dec(t, `[1, 2, 3]`)
	if v.Kind != runtime.KindList || len(v.List()) != 3 || v.List()[0].Int() != 1 {
		t.Fatalf("array -> %v", v)
	}
	o := dec(t, `{"a": 1, "b": [true, null]}`)
	if o.Kind != runtime.KindMap || len(o.Map()) != 2 {
		t.Fatalf("object -> %v", o)
	}
	if o.Map()[0].Key.Str() != "a" || o.Map()[0].Value.Int() != 1 {
		t.Errorf("object[a] wrong: %v", o.Map()[0])
	}
	// A duplicate key is an error (as in yaml / toml), positioned at the second
	// copy, at any depth; equal keys in different objects are fine.
	for _, s := range []string{`{"k": 1, "k": 2}`, `{"a": {"k": 1, "k": 1}}`, `[{"x": 1, "y": 2, "x": 3}]`, `{"\u006b": 1, "k": 2}`} {
		_, err := decodeFn([]runtime.Value{runtime.StringVal(s)})
		if err == nil || !strings.Contains(err.Error(), "duplicate key") {
			t.Errorf("decode(%s) = %v, want a duplicate-key error", s, err)
		}
	}
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(`{"k": 1, "x": 2, "k": 3}`)}); err == nil || !strings.Contains(err.Error(), "line 1, column 18") {
		t.Errorf("duplicate-key error should point at the second key (1:18), got %v", err)
	}
	if o := dec(t, `{"k": {"k": 1}, "j": {"k": 2}}`); len(o.Map()) != 2 {
		t.Errorf("same key in different objects must decode: %v", o)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, s := range []string{"", "{bad}", "[1,]", `{"a": }`, "truue", "12x", `"unterminated`, "[1] 2"} {
		if _, err := decodeFn([]runtime.Value{runtime.StringVal(s)}); err == nil {
			t.Errorf("decode(%q) should error", s)
		}
	}
	// position is reported
	_, err := decodeFn([]runtime.Value{runtime.StringVal("\n  }")})
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("expected a line-2 position, got %v", err)
	}
}

// Nesting beyond the decoder's depth cap must surface as a normal, catchable
// decode error. Unbounded recursion exhausts the Go stack, which is fatal and
// uncatchable - a remote DoS wherever untrusted JSON is decoded (web.bodyJson).
func TestDecodeNodeBudget(t *testing.T) {
	saved := maxDecodedNodes
	maxDecodedNodes = 100
	defer func() { maxDecodedNodes = saved }()
	bomb := "[" + strings.Repeat("0,", 200) + "0]"
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(bomb)}); err == nil || !strings.Contains(err.Error(), "decode bomb") {
		t.Errorf("over-budget array: expected a decode-bomb error, got %v", err)
	}
	small := "[" + strings.Repeat("0,", 10) + "0]"
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(small)}); err != nil {
		t.Errorf("within-budget array should decode, got %v", err)
	}
}

func TestDecodeDepthCap(t *testing.T) {
	deepArr := strings.Repeat("[", maxNestingDepth+1) + strings.Repeat("]", maxNestingDepth+1)
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(deepArr)}); err == nil || !strings.Contains(err.Error(), "nesting") {
		t.Errorf("deep array: expected nesting-depth error, got %v", err)
	}
	deepObj := strings.Repeat(`{"k":`, maxNestingDepth+1) + "1" + strings.Repeat("}", maxNestingDepth+1)
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(deepObj)}); err == nil || !strings.Contains(err.Error(), "nesting") {
		t.Errorf("deep object: expected nesting-depth error, got %v", err)
	}
	// A document exactly at the cap still decodes.
	okArr := strings.Repeat("[", maxNestingDepth) + strings.Repeat("]", maxNestingDepth)
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(okArr)}); err != nil {
		t.Errorf("depth-%d document should decode, got %v", maxNestingDepth, err)
	}
	// Truncated deep input (openers only, the cheap-to-build attack shape)
	// must error normally instead of crashing the process.
	if _, err := decodeFn([]runtime.Value{runtime.StringVal(strings.Repeat("[", 5_000_000))}); err == nil {
		t.Error("truncated deep input: expected error, got nil")
	}
}

func TestRoundTrip(t *testing.T) {
	// decode(encode(v)) preserves kind for each value kind with a JSON image
	vals := []runtime.Value{
		runtime.Null(), runtime.BoolVal(true), runtime.IntVal(5),
		runtime.FloatVal(2.0), runtime.StringVal("hi"),
		runtime.ListVal(parser.PrimitiveType(parser.TypeInt), []runtime.Value{runtime.IntVal(1)}),
	}
	for _, v := range vals {
		s := enc(t, v)
		back := dec(t, s)
		if back.Kind != v.Kind {
			t.Errorf("round-trip %q: kind %v -> %v", s, v.Kind, back.Kind)
		}
	}
	// text round-trip: decode then re-encode a nested document
	in := `{"nums":[1,2.5],"ok":true,"s":"x"}`
	if out := enc(t, dec(t, in)); out != in {
		t.Errorf("text round-trip: %q -> %q", in, out)
	}
}

// TestEncodeDepthGuard: OF-014 - a value nested past MaxNestingDepth (reachable
// only via the json.set/insert/append write API, which can grow a tree past what
// the decoder allows) must fail encode with a catchable error rather than
// overflow the Go stack. A tree at exactly the limit still encodes.
func TestEncodeDepthGuard(t *testing.T) {
	nest := func(levels int) runtime.Value {
		v := runtime.IntVal(1)
		for i := 0; i < levels; i++ {
			v = runtime.ListVal(parser.ListType(parser.PrimitiveType(parser.TypeInt)), []runtime.Value{v})
		}
		return v
	}
	// At the limit: innermost scalar sits at depth == MaxNestingDepth, allowed.
	if _, err := encodeFn([]runtime.Value{nest(limits.MaxNestingDepth)}, false); err != nil {
		t.Errorf("encode at depth limit should succeed, got %v", err)
	}
	// One past the limit: rejected, not a crash.
	if _, err := encodeFn([]runtime.Value{nest(limits.MaxNestingDepth + 5)}, false); err == nil {
		t.Error("expected a depth-limit error for an over-deep value")
	}
	// The write-API construction guard rejects the same shape at build time.
	nodeOf := func(v runtime.Value) node {
		n, err := lib.ToNode(v, false)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if nodeOf(nest(limits.MaxNestingDepth)).ExceedsDepth(limits.MaxNestingDepth) {
		t.Error("a tree at the limit must not be flagged as exceeding it")
	}
	if _, err := lib.ToNode(nest(limits.MaxNestingDepth+1), false); err == nil {
		t.Error("converting a value past the limit must fail")
	}
}

// TestMoveDepthGuard: OF-014 - json.move splices a whole subtree under an
// arbitrary location, so it can build a tree deeper than either operand even
// though set/insert/append cannot. It must run the same construction-time depth
// guard, or an over-deep tree reaches ==/DeepCopy and overflows the Go stack.
func TestMoveDepthGuard(t *testing.T) {
	// A chain of n single-key maps ("k") ending in an empty map (so a child can
	// still be added at the bottom).
	chain := func(n int) node {
		v := doctree.Map(nil, nil)
		for i := 0; i < n; i++ {
			v = doctree.Map([]string{"k"}, []node{v})
		}
		return v
	}
	half := maxNestingDepth/2 + 50 // each branch ~ half the limit; combined exceeds it
	doc := wrap(doctree.Map([]string{"a", "b"}, []node{chain(half), chain(half)}))
	// The document itself is within the limit (encodes fine).
	if _, err := encodeFn([]runtime.Value{doc}, false); err != nil {
		t.Fatalf("setup doc should encode, got %v", err)
	}
	// Move /a to the bottom of /b's chain -> ~2*half deep, over the limit.
	to := "/b" + strings.Repeat("/k", half) + "/moved"
	_, err := moveFn(runtime.BuiltinCtx{}, []runtime.Value{doc, runtime.StringVal("/a"), runtime.StringVal(to)})
	if err == nil {
		t.Fatal("json.move produced an over-deep tree with no error (OF-014 bypass)")
	}
	if !strings.Contains(err.Error(), "nests deeper") {
		t.Errorf("expected a depth-limit error, got %v", err)
	}
}

// TestEncodeEnum pins the externally-tagged sum-type encoding: a payload-less
// variant is its name as a string, a payloaded one a single-key object. Both
// name the variant, which a bare payload object would not.
func TestEncodeEnum(t *testing.T) {
	payload := runtime.EnumVal("", "", "Shape", "Circle", []runtime.StructField{
		{Name: "r", Value: runtime.FloatVal(2.5)},
		{Name: "n", Value: runtime.IntVal(3)},
	})
	if got := enc(t, payload); got != `{"Circle":{"r":2.5,"n":3}}` {
		t.Errorf("payloaded variant: got %s", got)
	}
	bare := runtime.EnumVal("", "", "Shape", "Empty", nil)
	if got := enc(t, bare); got != `"Empty"` {
		t.Errorf("payload-less variant: got %s", got)
	}
	// Nested inside a list, so the seq path is exercised too.
	list := runtime.ListVal(parser.Type{}, []runtime.Value{payload, bare})
	if got := enc(t, list); got != `[{"Circle":{"r":2.5,"n":3}},"Empty"]` {
		t.Errorf("list of variants: got %s", got)
	}
}

// TestDecodedObjectIndexedLookup proves a decoded object reads back every key
// correctly - the decode-time key index (which makes keys + get O(n), not
// O(n^2)) must agree with the plain lookup.
func TestDecodedObjectIndexedLookup(t *testing.T) {
	var sb strings.Builder
	sb.WriteByte('{')
	const n = 500
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`"k` + strconv.Itoa(i) + `":` + strconv.Itoa(i))
	}
	sb.WriteByte('}')
	tree, err := decodeFn([]runtime.Value{runtime.StringVal(sb.String())})
	if err != nil {
		t.Fatal(err)
	}
	doc := wrap(tree)
	ctx := runtime.BuiltinCtx{}
	for i := 0; i < n; i++ {
		v, err := asIntFn(ctx, []runtime.Value{doc, runtime.StringVal("/k" + strconv.Itoa(i))})
		if err != nil || v.Int() != int64(i) {
			t.Fatalf("key k%d: got %d (err %v)", i, v.Int(), err)
		}
	}
	if _, err := asIntFn(ctx, []runtime.Value{doc, runtime.StringVal("/missing")}); err == nil {
		t.Error("a missing key must error")
	}
}
