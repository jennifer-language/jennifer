// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"strconv"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// stringMap builds a map of string -> int with n entries "key0".."key<n-1>",
// through UpsertKey so it carries its key index.
func stringMap(n int) Value {
	m := MapVal(parser.PrimitiveType(parser.TypeString), parser.PrimitiveType(parser.TypeInt), nil)
	for i := 0; i < n; i++ {
		m.UpsertKey(StringVal("key"+strconv.Itoa(i)), IntVal(int64(i)))
	}
	return m
}

// intMap builds a map of int -> int with keys 0..n-1.
func intMap(n int) Value {
	m := MapVal(parser.PrimitiveType(parser.TypeInt), parser.PrimitiveType(parser.TypeInt), nil)
	for i := 0; i < n; i++ {
		m.UpsertKey(IntVal(int64(i)), IntVal(int64(i)))
	}
	return m
}

// A lookup through the key index allocates nothing, for a string key and for
// an int key, and an integral float finds the equal int key.
func TestMapLookupAllocatesNothing(t *testing.T) {
	sm := stringMap(100)
	if !sm.MapIndexUsable() {
		t.Fatal("string map has no usable index")
	}
	sk := StringVal("key42")
	if n := testing.AllocsPerRun(200, func() {
		if sm.LookupKey(sk) != 42 {
			t.Fatal("key42 not found at 42")
		}
	}); n != 0 {
		t.Errorf("string key lookup: %v allocations, want 0", n)
	}

	im := intMap(100)
	ik := IntVal(77)
	fk := FloatVal(77.0)
	if n := testing.AllocsPerRun(200, func() {
		if im.LookupKey(ik) != 77 || im.LookupKey(fk) != 77 {
			t.Fatal("77 / 77.0 not found at 77")
		}
	}); n != 0 {
		t.Errorf("int key lookup: %v allocations, want 0", n)
	}
	if im.LookupKey(IntVal(100)) != -1 || sm.LookupKey(StringVal("key100")) != -1 {
		t.Error("an absent key was found")
	}
}

// A deep copy keeps a usable index of its own: a key added to the copy is not
// visible through the original, and both still find their keys.
func TestMapDeepCopyKeepsItsOwnIndex(t *testing.T) {
	orig := stringMap(50)
	cp := orig.DeepCopy()
	if !cp.MapIndexUsable() {
		t.Fatal("deep copy has no usable index")
	}
	cp.UpsertKey(StringVal("extra"), IntVal(-1))
	if got := cp.LookupKey(StringVal("extra")); got != 50 {
		t.Errorf("copy: extra at %d, want 50", got)
	}
	if got := orig.LookupKey(StringVal("extra")); got != -1 {
		t.Errorf("original sees the copy's key at %d", got)
	}
	if !orig.MapIndexUsable() || orig.LookupKey(StringVal("key7")) != 7 {
		t.Error("original lost its index or its keys")
	}
}

func BenchmarkMapLookupString(b *testing.B) {
	m := stringMap(1000)
	k := StringVal("key500")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.LookupKey(k)
	}
}

func BenchmarkMapLookupInt(b *testing.B) {
	m := intMap(1000)
	k := IntVal(500)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.LookupKey(k)
	}
}

func BenchmarkMapDeepCopy(b *testing.B) {
	m := stringMap(1000)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		m.DeepCopy()
	}
}

// A map mixing every hashable key kind indexes each in its own part: strings,
// ints (found by an equal float too), other floats, bools and null; a deep
// copy's index is independent in every part.
func TestMapIndexMixedKinds(t *testing.T) {
	m := MapVal(parser.Type{}, parser.Type{}, nil)
	keys := []Value{StringVal("a"), IntVal(3), FloatVal(2.5), BoolVal(true), Null(), StringVal(""), IntVal(-1)}
	for i, k := range keys {
		m.UpsertKey(k, IntVal(int64(i)))
	}
	if !m.MapIndexUsable() {
		t.Fatal("mixed map has no usable index")
	}
	for i, k := range keys {
		if got := m.LookupKey(k); got != i {
			t.Errorf("key %s at %d, want %d", k.Display(), got, i)
		}
	}
	if got := m.LookupKey(FloatVal(3.0)); got != 1 {
		t.Errorf("3.0 finds the int key 3 at %d, want 1", got)
	}
	for _, k := range []Value{StringVal("b"), IntVal(2), FloatVal(3.5), BoolVal(false)} {
		if got := m.LookupKey(k); got != -1 {
			t.Errorf("absent key %s found at %d", k.Display(), got)
		}
	}
	cp := m.DeepCopy()
	for _, k := range []Value{StringVal("b"), IntVal(2), FloatVal(3.5), BoolVal(false)} {
		cp.UpsertKey(k, IntVal(0))
		if m.LookupKey(k) != -1 {
			t.Errorf("original sees the copy's key %s", k.Display())
		}
	}
	if cp.LookupKey(BoolVal(false)) != len(keys)+3 || !m.MapIndexUsable() {
		t.Error("copy or original index wrong after the copy grew")
	}
}
