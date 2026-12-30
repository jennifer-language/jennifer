// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"testing"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// testLib is a library with every optional feature on.
var testLib = &Lib{
	Name:    "t",
	HasNull: true,
	TimeNode: func(v runtime.Value) (Node, bool, error) {
		text, ok, err := TimeRFC3339(v)
		return Datetime(text, 7), ok, err
	},
}

// A large map keeps its sorted lookup index in step with its members through
// every write: keys added (in random order), replaced and removed must all stay
// findable, and removed ones must not.
func TestMapIndexMaintainedAcrossWrites(t *testing.T) {
	m := Map(nil, nil)
	want := map[string]int64{}
	r := rand.New(rand.NewSource(1))
	for _, i := range r.Perm(200) {
		k := "k" + strconv.Itoa(i)
		var err error
		if m, err = Set("set", m, []string{k}, Int(int64(i))); err != nil {
			t.Fatal(err)
		}
		want[k] = int64(i)
	}
	for _, i := range r.Perm(200)[:80] {
		k := "k" + strconv.Itoa(i)
		var err error
		if i%2 == 0 {
			m, err = Remove("remove", m, []string{k})
			delete(want, k)
		} else {
			m, err = Set("set", m, []string{k}, Int(-1))
			want[k] = -1
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if m.Len() != len(want) {
		t.Fatalf("length %d, want %d", m.Len(), len(want))
	}
	if m.c.order == nil {
		t.Error("a large map should carry a sorted index")
	}
	for i := 0; i < 200; i++ {
		k := "k" + strconv.Itoa(i)
		pos := m.Find(k)
		w, present := want[k]
		switch {
		case present && (pos < 0 || m.Elem(pos).IntVal() != w):
			t.Errorf("%s: pos %d, want value %d", k, pos, w)
		case !present && pos >= 0:
			t.Errorf("%s: removed key still found", k)
		}
	}
}

// Writes never touch the input tree: the original handle reads as before.
func TestWritesShareButNeverMutate(t *testing.T) {
	inner := List([]Node{Int(1), Int(2)})
	doc := Map([]string{"xs", "s"}, []Node{inner, String("a")})
	if _, err := Set("set", doc, []string{"xs", "0"}, Int(9)); err != nil {
		t.Fatal(err)
	}
	if _, err := Insert("insert", doc, []string{"xs", "-"}, Int(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := Remove("remove", doc, []string{"s"}); err != nil {
		t.Fatal(err)
	}
	if doc.Len() != 2 || doc.Elem(0).Len() != 2 || doc.Elem(0).Elem(0).IntVal() != 1 {
		t.Error("an edit changed the source tree")
	}
}

// The Builder grows maps past the index threshold with O(1) lookups, keeps
// handles valid while their containers grow, and Seal yields an indexed tree.
func TestBuilder(t *testing.T) {
	var b Builder
	root := b.NewMap()
	sub := b.NewMap()
	b.Add(root, "sub", sub)
	arr := b.NewList()
	b.Add(root, "arr", arr)
	for i := 0; i < 50; i++ {
		k := "k" + strconv.Itoa(i)
		if b.Lookup(sub, k) >= 0 {
			t.Fatalf("%s found before it was added", k)
		}
		b.Add(sub, k, Int(int64(i)))
		b.Push(arr, String(k))
	}
	if b.Lookup(sub, "k37") != 37 {
		t.Errorf("lookup k37 = %d", b.Lookup(sub, "k37"))
	}
	root = b.Seal(root)
	got, err := Resolve("get", root, "/sub/k49")
	if err != nil || got.IntVal() != 49 {
		t.Errorf("/sub/k49 = %v, %v", got.IntVal(), err)
	}
	if n, _ := Resolve("get", root, "/arr"); n.Len() != 50 || cap(n.c.elems) != 50 {
		t.Errorf("sealed list len %d cap %d, want 50 / 50", n.Len(), cap(n.c.elems))
	}
	if s, _ := Resolve("get", root, "/sub"); s.c.order == nil {
		t.Error("a sealed large map should carry a sorted index")
	}
}

func TestEquality(t *testing.T) {
	cases := []struct {
		a, b Node
		want bool
	}{
		{Map([]string{"a", "b"}, []Node{Int(1), Null()}), Map([]string{"b", "a"}, []Node{Null(), Int(1)}), true},
		{List([]Node{Int(1), Int(2)}), List([]Node{Int(2), Int(1)}), false},
		{Int(1), Float(1), true},
		{Int(1), Float(1.5), false},
		{String("x"), Bytes([]byte("x")), false},
		{Bytes([]byte("x")), Bytes([]byte("x")), true},
		{Datetime("1979-05-27", 2), Datetime("1979-05-27", 2), true},
		{Datetime("1979-05-27", 2), Datetime("1979-05-27", 3), false},
		{Datetime("1979-05-27", 2), String("1979-05-27"), false},
	}
	for i, c := range cases {
		if got := c.a.Equal(c.b); got != c.want {
			t.Errorf("case %d (%s vs %s): %t, want %t", i, c.a.TypeName(), c.b.TypeName(), got, c.want)
		}
	}
}

func TestExceedsDepth(t *testing.T) {
	n := Int(1)
	for i := 0; i < 10; i++ {
		n = List([]Node{n})
	}
	if n.ExceedsDepth(10) {
		t.Error("10 levels within a 10 budget")
	}
	if !n.ExceedsDepth(9) {
		t.Error("10 levels over a 9 budget")
	}
}

func TestToNode(t *testing.T) {
	tm := runtime.NamespacedStructVal("time", "Time", []runtime.StructField{
		{Name: "nanos", Value: runtime.IntVal(0)},
		{Name: "offset", Value: runtime.IntVal(3600)},
	})
	n, err := testLib.ToNode(tm, false)
	if err != nil || n.Kind() != KindDatetime || n.Str() != "1970-01-01T01:00:00+01:00" || n.Form() != 7 {
		t.Errorf("time.Time -> %s %q form %d (%v)", n.TypeName(), n.Str(), n.Form(), err)
	}
	plain := &Lib{Name: "p"}
	if n, _ := plain.ToNode(tm, false); n.Kind() != KindMap || n.Key(0) != "nanos" {
		t.Errorf("without TimeNode a time.Time is a map, got %s", n.TypeName())
	}
	b := runtime.BytesVal([]byte("hi"))
	if n, _ := testLib.ToNode(b, false); n.Kind() != KindString || n.Str() != "aGk=" {
		t.Errorf("bytes -> %s %q, want base64 string", n.TypeName(), n.Str())
	}
	if n, _ := testLib.ToNode(b, true); n.Kind() != KindBytes || n.Str() != "hi" {
		t.Errorf("bytes keepBytes -> %s %q", n.TypeName(), n.Str())
	}
	m := runtime.MapVal(types.PrimitiveType(types.TypeInt), types.PrimitiveType(types.TypeInt),
		[]runtime.MapEntry{{Key: runtime.IntVal(1), Value: runtime.IntVal(2)}})
	if _, err := testLib.ToNode(m, false); err == nil || !strings.Contains(err.Error(), "key must be string") {
		t.Errorf("int-keyed map: %v", err)
	}
	other := (&Lib{Name: "o"}).Wrap(Int(1))
	if _, err := testLib.ToNode(other, false); err == nil || !strings.Contains(err.Error(), "opaque o.Value") {
		t.Errorf("another library's value: %v", err)
	}
	if n, _ := testLib.ToNode(testLib.Wrap(String("s")), false); n.Str() != "s" {
		t.Error("own value should unwrap")
	}
}

// Each library registers only the optional accessors it has.
func TestOptionalSurface(t *testing.T) {
	plain := &Lib{Name: "p"}
	for _, name := range []string{"isNull", "isDatetime", "asDatetime"} {
		if plain.Builtin(name) != nil {
			t.Errorf("a library without the feature registered %s", name)
		}
		if testLib.Builtin(name) == nil {
			t.Errorf("a library with the feature lacks %s", name)
		}
	}
	got, err := testLib.Builtin("typeOf")(runtime.BuiltinCtx{}, []runtime.Value{testLib.Wrap(Datetime("x", 0))})
	if err != nil || got.Str() != "datetime" {
		t.Errorf("typeOf datetime = %q, %v", got.Str(), err)
	}
	if _, err := testLib.Builtin("get")(runtime.BuiltinCtx{}, []runtime.Value{runtime.IntVal(1)}); err == nil || !strings.Contains(err.Error(), "t.get: argument must be a t.Value") {
		t.Errorf("wrong argument: %v", err)
	}
}

// The zero value is null, and equals a null from the library but not another
// library's null.
func TestZeroAndCrossLibraryEquality(t *testing.T) {
	if !testLib.Zero().Equal(testLib.Wrap(Null())) {
		t.Error("zero should equal null")
	}
	other := &Lib{Name: "t"} // same namespace, different library
	if testLib.Wrap(Null()).Obj() == nil || (&payload{root: Null(), lib: testLib}).EqualNative(&payload{root: Null(), lib: other}) {
		t.Error("payloads of different libraries should not be equal")
	}
}

// asFloat refuses a non-finite float (a TOML `inf`, a YAML `.nan`): Jennifer
// has no such value. typeOf still reports it.
func TestAsFloatRefusesNonFinite(t *testing.T) {
	for _, f := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		v := testLib.Wrap(Float(f))
		if _, err := testLib.Builtin("asFloat")(runtime.BuiltinCtx{}, []runtime.Value{v}); err == nil || !strings.Contains(err.Error(), "non-finite") {
			t.Errorf("asFloat(%v): %v", f, err)
		}
		if got, _ := testLib.Builtin("typeOf")(runtime.BuiltinCtx{}, []runtime.Value{v}); got.Str() != "float" {
			t.Errorf("typeOf(%v) = %q", f, got.Str())
		}
	}
}

// Height is carried, so a depth check stays O(1) on a tree whose subtrees are
// shared many times (each step below doubles the expanded size).
func TestHeightOnSharedSubtrees(t *testing.T) {
	d := List(nil)
	for i := 0; i < 200; i++ {
		d = List([]Node{d, d})
	}
	if d.Height() != 201 || !d.ExceedsDepth(200) || d.ExceedsDepth(201) {
		t.Errorf("height = %d", d.Height())
	}
	var b Builder
	root := b.NewMap()
	inner := b.NewList()
	b.Add(root, "x", inner)
	b.Push(inner, List([]Node{Int(1)}))
	if root = b.Seal(root); root.Height() != 3 {
		t.Errorf("sealed height = %d, want 3", root.Height())
	}
}

// Appends grow a list in place when they can, so every earlier handle must still
// see exactly its own elements: appending twice to the same list (two branches
// off one shared backing) gives two independent lists, neither of which changes
// the original or the other.
func TestAppendKeepsEveryHandleIntact(t *testing.T) {
	app := func(l Node, v int64) Node {
		out, err := Insert("append", l, []string{"-"}, Int(v))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	base := List([]Node{})
	var hist []Node
	for i := int64(0); i < 50; i++ {
		base = app(base, i)
		hist = append(hist, base)
	}
	a := app(hist[20], 100)
	b := app(hist[20], 200)
	a2 := app(a, 101)
	for i, h := range hist {
		if h.Len() != i+1 {
			t.Fatalf("hist[%d] has %d elements", i, h.Len())
		}
		for j := 0; j <= i; j++ {
			if h.Elem(j).IntVal() != int64(j) {
				t.Fatalf("hist[%d][%d] = %d", i, j, h.Elem(j).IntVal())
			}
		}
	}
	if a.Len() != 22 || a.Elem(21).IntVal() != 100 || b.Len() != 22 || b.Elem(21).IntVal() != 200 ||
		a2.Len() != 23 || a2.Elem(21).IntVal() != 100 || a2.Elem(22).IntVal() != 101 {
		t.Errorf("branches: a=%d b=%d a2=%d", a.Elem(21).IntVal(), b.Elem(21).IntVal(), a2.Elem(22).IntVal())
	}
	if h := app(List([]Node{}), 0); h.Height() != 1 {
		t.Errorf("height of [0] = %d", h.Height())
	}
	if h := app(base, int64(0)); h.Height() != 1 {
		t.Errorf("height after append = %d", h.Height())
	}
	nested, _ := Insert("append", base, []string{"-"}, List([]Node{List(nil)}))
	if nested.Height() != 3 {
		t.Errorf("nested height = %d, want 3", nested.Height())
	}
}

// Concurrent appends to one shared list each get their own result, with the
// shared prefix intact (run under -race).
func TestAppendConcurrentBranches(t *testing.T) {
	base := List([]Node{})
	for i := int64(0); i < 10; i++ {
		base, _ = Insert("append", base, []string{"-"}, Int(i))
	}
	var wg sync.WaitGroup
	results := make([]Node, 16)
	for g := range results {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			l := base
			for k := 0; k < 100; k++ {
				l, _ = Insert("append", l, []string{"-"}, Int(int64(g)))
			}
			results[g] = l
		}(g)
	}
	wg.Wait()
	for g, l := range results {
		if l.Len() != 110 {
			t.Fatalf("result %d has %d elements", g, l.Len())
		}
		for j := 0; j < 10; j++ {
			if l.Elem(j).IntVal() != int64(j) {
				t.Fatalf("result %d prefix [%d] = %d", g, j, l.Elem(j).IntVal())
			}
		}
		for j := 10; j < 110; j++ {
			if l.Elem(j).IntVal() != int64(g) {
				t.Fatalf("result %d [%d] = %d, want %d", g, j, l.Elem(j).IntVal(), g)
			}
		}
	}
	if base.Len() != 10 {
		t.Errorf("base changed: %d", base.Len())
	}
}

// asDatetime refuses an instant whose UnixNano would wrap (9999-12-31, the
// usual "never expires" sentinel, would come back as 1816) and converts the
// edges of the range exactly.
func TestAsDatetimeRange(t *testing.T) {
	lib := &Lib{Name: "t", TimeNode: testLib.TimeNode, AsTime: func(n Node) (stdtime.Time, error) {
		return stdtime.Parse(stdtime.RFC3339Nano, n.Str())
	}}
	as := lib.Builtin("asDatetime")
	for _, text := range []string{"9999-12-31T00:00:00Z", "0001-01-01T00:00:00Z", "2300-01-01T00:00:00Z", "1677-09-21T00:12:43Z"} {
		_, err := as(runtime.BuiltinCtx{}, []runtime.Value{lib.Wrap(Datetime(text, 0))})
		if err == nil || !strings.Contains(err.Error(), "outside the time.Time range") {
			t.Errorf("%s: err = %v, want a range error", text, err)
		}
	}
	for text, want := range map[string]int64{
		"2262-04-11T23:47:16.854775807Z": math.MaxInt64,
		"1677-09-21T00:12:43.145224192Z": math.MinInt64,
		"1970-01-01T00:00:01+01:00":      -3599 * 1e9,
	} {
		v, err := as(runtime.BuiltinCtx{}, []runtime.Value{lib.Wrap(Datetime(text, 0))})
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		if got := v.Fields()[0].Value.Int(); got != want {
			t.Errorf("%s: nanos %d, want %d", text, got, want)
		}
	}
}

// Writes that share one value double its expanded size each round; past
// limits.MaxDecodedNodes the write is refused (encode or == of the result
// would be exponential), while the same value built once stays writable.
func TestSharedWritesBoundExpandedSize(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	appendB, listB := testLib.Builtin("append"), testLib.Builtin("list")
	v := testLib.Wrap(Int(1))
	var err error
	rounds := 0
	for ; rounds < 64; rounds++ {
		var l runtime.Value
		if l, err = listB(ctx, nil); err != nil {
			t.Fatal(err)
		}
		if l, err = appendB(ctx, []runtime.Value{l, runtime.StringVal(""), v}); err != nil {
			break
		}
		if l, err = appendB(ctx, []runtime.Value{l, runtime.StringVal(""), v}); err != nil {
			break
		}
		v = l
	}
	if err == nil || !strings.Contains(err.Error(), "result expands to more than") {
		t.Fatalf("after %d doublings: err = %v, want an expanded-size error", rounds, err)
	}
	if rounds > 22 {
		t.Errorf("refused only after %d doublings", rounds)
	}
	// list([v, v]) of the largest accepted value is refused the same way.
	pair := runtime.ListVal(types.PrimitiveType(types.TypeString), []runtime.Value{v, v})
	if _, err := listB(ctx, []runtime.Value{pair}); err == nil || !strings.Contains(err.Error(), "expands to more than") {
		t.Errorf("list([v, v]): err = %v", err)
	}
}

// TestHashFollowsEqual: equal documents hash alike, whatever their member
// order and number form.
func TestHashFollowsEqual(t *testing.T) {
	var b Builder
	m := func(k1 string, v1 Node, k2 string, v2 Node) Node {
		return mapSet(mapSet(b.Seal(b.NewMap()), k1, v1), k2, v2)
	}
	list := func(ns ...Node) Node {
		l := b.Seal(b.NewList())
		for _, n := range ns {
			l = listAppend(l, n)
		}
		return l
	}
	vals := []Node{
		Null(), Bool(false), Bool(true), Int(1), Float(1), Float(1.5), Float(1e20), BigInt("100000000000000000000"),
		String("1"), String(""), list(), list(Int(1)), list(Float(1)), list(list()),
		m("a", Int(1), "b", Int(2)), m("b", Float(2), "a", Int(1)), m("a", Int(2), "b", Int(1)),
	}
	h := runtime.NewHasher()
	hash := func(n Node) uint64 { s := h; n.hashInto(&s); return s.Sum() }
	for i, x := range vals {
		for j, y := range vals {
			if x.Equal(y) != (hash(x) == hash(y)) {
				t.Errorf("values %d and %d: equal %v, same hash %v", i, j, x.Equal(y), hash(x) == hash(y))
			}
		}
	}
}
