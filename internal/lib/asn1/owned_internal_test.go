// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/ownedtest"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. An asn1.Value is a native object the checks cannot
// see into, so the bytes it was built or decoded from are passed along as
// extra arguments: a result that handed out the element's content would share
// their backing.
func TestOwnedResults(t *testing.T) {
	content := interpreter.BytesVal([]byte("payload"))
	built := ownedtest.Call(t, octetStringFn, content)
	encoded := ownedtest.Call(t, encodeFn, built)
	input := interpreter.BytesVal(append([]byte(nil), encoded.Bytes()...))
	decoded := ownedtest.Call(t, decodeFn, input)
	seq := ownedtest.Call(t, sequenceFn, interpreter.ListVal(childListType, []interpreter.Value{built, decoded}))
	cases := []struct {
		name  string
		fn    interpreter.Builtin
		args  []interpreter.Value
		extra []interpreter.Value
	}{
		{"encode built", encodeFn, []interpreter.Value{built}, []interpreter.Value{content}},
		{"encode decoded", encodeFn, []interpreter.Value{decoded}, []interpreter.Value{input}},
		{"encode sequence", encodeFn, []interpreter.Value{seq}, []interpreter.Value{content, input}},
		{"asBytes built", asBytesFn, []interpreter.Value{built}, []interpreter.Value{content}},
		{"asBytes decoded", asBytesFn, []interpreter.Value{decoded}, []interpreter.Value{input}},
		{"asBytes path", asBytesFn, []interpreter.Value{seq, interpreter.StringVal("/1")}, []interpreter.Value{content, input}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), append(c.args, c.extra...)...)
	}
}
