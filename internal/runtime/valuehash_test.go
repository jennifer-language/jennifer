// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import "testing"

func hashOf(h Hasher, v Value) uint64 {
	HashInto(&h, v)
	return h.Sum()
}

// TestHashFollowsEqual: equal values hash alike, whatever their spelling, and
// different ones (almost surely) do not.
func TestHashFollowsEqual(t *testing.T) {
	m := func(kv ...Value) Value {
		var es []MapEntry
		for i := 0; i < len(kv); i += 2 {
			es = append(es, MapEntry{Key: kv[i], Value: kv[i+1]})
		}
		return GenericMapVal(es)
	}
	l := GenericListVal
	st := func(name string, v Value) Value {
		return StructVal(name, []StructField{{Name: "v", Value: v}})
	}
	a, b := StringVal("a"), StringVal("b")
	vals := []Value{
		Null(), FuncVal(nil), IntVal(0), IntVal(1), FloatVal(1), FloatVal(1.5), BoolVal(true), BoolVal(false),
		a, b, StringVal(""), StringVal("12345678"), StringVal("123456789"), BytesVal([]byte("a")), BytesVal(nil),
		l(nil), l([]Value{l(nil)}), l([]Value{IntVal(1)}), l([]Value{FloatVal(1)}), l([]Value{IntVal(1), IntVal(2)}),
		l([]Value{IntVal(2), IntVal(1)}), l([]Value{StringVal("ab"), StringVal("c")}), l([]Value{a, StringVal("bc")}),
		m(), m(a, IntVal(1), b, IntVal(2)), m(b, IntVal(2), a, FloatVal(1)), m(a, IntVal(2), b, IntVal(1)),
		m(l(nil), IntVal(1)), m(l(nil), IntVal(1), l([]Value{a}), IntVal(2)),
		st("P", IntVal(1)), st("P", FloatVal(1)), st("P", IntVal(2)), st("Q", IntVal(1)),
		ObjectVal("json", "Value", IntVal(5)), ObjectVal("json", "Value", IntVal(6)), ObjectVal("xml", "Value", IntVal(5)),
	}
	h := NewHasher()
	for i, x := range vals {
		for j, y := range vals {
			eq, same := x.Equal(y), hashOf(h, x) == hashOf(h, y)
			if eq && !same || !eq && same {
				t.Errorf("%d %s and %d %s: equal %v, same hash %v", i, x.Display(), j, y.Display(), eq, same)
			}
		}
	}
}
