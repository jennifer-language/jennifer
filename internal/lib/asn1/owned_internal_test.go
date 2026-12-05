// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package asn1lib

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/ownedtest"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestOwnedResults covers every builtin Install registers with
// RegisterNamespacedOwned. An asn1.Value is a native object the checks cannot
// see into, so the bytes it was built or decoded from are passed along as
// extra arguments: a result that handed out the element's content would share
// their backing.
func TestOwnedResults(t *testing.T) {
	content := runtime.BytesVal([]byte("payload"))
	built := ownedtest.Call(t, octetStringFn, content)
	encoded := ownedtest.Call(t, encodeFn, built)
	input := runtime.BytesVal(append([]byte(nil), encoded.Bytes()...))
	decoded := ownedtest.Call(t, decodeFn, input)
	seq := ownedtest.Call(t, sequenceFn, runtime.ListVal(childListType, []runtime.Value{built, decoded}))
	cases := []struct {
		name  string
		fn    runtime.Builtin
		args  []runtime.Value
		extra []runtime.Value
	}{
		{"encode built", encodeFn, []runtime.Value{built}, []runtime.Value{content}},
		{"encode decoded", encodeFn, []runtime.Value{decoded}, []runtime.Value{input}},
		{"encode sequence", encodeFn, []runtime.Value{seq}, []runtime.Value{content, input}},
		{"asBytes built", asBytesFn, []runtime.Value{built}, []runtime.Value{content}},
		{"asBytes decoded", asBytesFn, []runtime.Value{decoded}, []runtime.Value{input}},
		{"asBytes path", asBytesFn, []runtime.Value{seq, runtime.StringVal("/1")}, []runtime.Value{content, input}},
	}
	for _, c := range cases {
		ownedtest.Check(t, c.name, ownedtest.Func(t, c.fn, c.args...), append(c.args, c.extra...)...)
	}
}
