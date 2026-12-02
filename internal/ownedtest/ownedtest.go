// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package ownedtest checks the M30.6 owned-result guarantee of the builtins a
// library registers with RegisterNamespacedOwned: a binding site stores such
// a result without its defensive deep copy, so the result must share no
// backing with an argument, with a second call's result, or with another part
// of itself.
//
// The checks look at the bytes, list, map and struct-field backings of a
// value, capacity included (an append into spare capacity writes there too),
// recursing into every nested value. A native object (an image, a handle, an
// asn1 element) is opaque to them: pass the buffers it holds as extra values
// after the arguments, and a result that handed one of them out shows.
//
// Import it from _test.go files only, so no binary carries it.
package ownedtest

import (
	"fmt"
	"testing"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// Check calls call twice (call runs one owned builtin) and checks that the
// first result shares no backing within itself, with any of vals (the
// builtin's arguments plus any extra value the result must not share with), or
// with the second result. It then overwrites everything reachable in the
// first result and checks that vals and the second result are unchanged.
//
// The two results need not be equal, so a builtin with a non-deterministic or
// stateful result (time.now, crypto.randBytes, lists.shuffle, a read from a
// handle) is checked the same way. A builtin that cannot be called a second
// time takes CheckResult.
func Check(t testing.TB, name string, call func() interpreter.Value, vals ...interpreter.Value) {
	t.Helper()
	r1, r2 := call(), call()
	check(t, name, r1, &r2, vals)
}

// CheckResult runs the checks of Check on one result res, without a second
// call: for a builtin whose input is consumed (a read to the end of a stream)
// or that can fail on a second call.
func CheckResult(t testing.TB, name string, res interpreter.Value, vals ...interpreter.Value) {
	t.Helper()
	check(t, name, res, nil, vals)
}

// Call calls fn with args and a zero BuiltinCtx, failing t on an error.
func Call(t testing.TB, fn interpreter.Builtin, args ...interpreter.Value) interpreter.Value {
	t.Helper()
	v, err := fn(interpreter.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return v
}

// Func returns a function that calls fn with args, as Call does: the call
// argument of Check.
func Func(t testing.TB, fn interpreter.Builtin, args ...interpreter.Value) func() interpreter.Value {
	return func() interpreter.Value {
		t.Helper()
		return Call(t, fn, args...)
	}
}

// Mutate overwrites every byte, list element, map key and value and struct
// field reachable from v in place, innermost first: a value sharing any
// backing with v changes.
func Mutate(v interpreter.Value) {
	switch v.Kind {
	case interpreter.KindBytes:
		b := v.Bytes()
		for i := range b {
			b[i] ^= 0xff
		}
	case interpreter.KindList:
		l := v.List()
		for i := range l {
			Mutate(l[i])
			l[i] = interpreter.StringVal("mutated")
		}
	case interpreter.KindMap:
		m := v.Map()
		for i := range m {
			Mutate(m[i].Key)
			Mutate(m[i].Value)
			m[i].Value = interpreter.StringVal("mutated")
		}
	case interpreter.KindStruct:
		f := v.Fields()
		for i := range f {
			Mutate(f[i].Value)
			f[i].Value = interpreter.StringVal("mutated")
		}
	}
}

// check is Check and CheckResult; r2 is nil without a second result.
func check(t testing.TB, name string, r1 interpreter.Value, r2 *interpreter.Value, vals []interpreter.Value) {
	t.Helper()
	snaps := make([]interpreter.Value, len(vals))
	var valSpans []span
	for i, a := range vals {
		snaps[i] = a.DeepCopy()
		spans(a, fmt.Sprintf("argument %d", i+1), &valSpans)
	}
	var s1 []span
	spans(r1, "result", &s1)
	if a, b, ok := overlap(s1, s1, true); ok {
		t.Errorf("%s: %s and %s share a backing within one result", name, a.what, b.what)
	}
	if a, b, ok := overlap(s1, valSpans, false); ok {
		t.Errorf("%s: %s shares a backing with %s", name, a.what, b.what)
	}
	var snap2 interpreter.Value
	if r2 != nil {
		snap2 = r2.DeepCopy()
		var s2 []span
		spans(*r2, "second result", &s2)
		if a, b, ok := overlap(s1, s2, false); ok {
			t.Errorf("%s: %s shares a backing with the %s", name, a.what, b.what)
		}
	}
	Mutate(r1)
	for i := range vals {
		if !vals[i].Equal(snaps[i]) {
			t.Errorf("%s: mutating the result changed argument %d", name, i+1)
		}
	}
	if r2 != nil && !r2.Equal(snap2) {
		t.Errorf("%s: mutating the result changed a second call's result", name)
	}
}

// span is the address range of one compound backing, capacity included.
type span struct {
	lo, hi uintptr
	what   string
}

// spans appends the backing of every bytes, list, map and struct value
// reachable from v.
func spans(v interpreter.Value, path string, out *[]span) {
	add := func(p unsafe.Pointer, n int, size uintptr) {
		if p != nil && n > 0 {
			lo := uintptr(p)
			*out = append(*out, span{lo, lo + uintptr(n)*size, path})
		}
	}
	switch v.Kind {
	case interpreter.KindBytes:
		b := v.Bytes()
		add(unsafe.Pointer(unsafe.SliceData(b)), cap(b), 1)
	case interpreter.KindList:
		l := v.List()
		add(unsafe.Pointer(unsafe.SliceData(l)), cap(l), unsafe.Sizeof(interpreter.Value{}))
		for i := range l {
			spans(l[i], fmt.Sprintf("%s[%d]", path, i), out)
		}
	case interpreter.KindMap:
		m := v.Map()
		add(unsafe.Pointer(unsafe.SliceData(m)), cap(m), unsafe.Sizeof(interpreter.MapEntry{}))
		for i := range m {
			spans(m[i].Key, fmt.Sprintf("%s{key %d}", path, i), out)
			spans(m[i].Value, fmt.Sprintf("%s{%d}", path, i), out)
		}
	case interpreter.KindStruct:
		f := v.Fields()
		add(unsafe.Pointer(unsafe.SliceData(f)), cap(f), unsafe.Sizeof(interpreter.StructField{}))
		for i := range f {
			spans(f[i].Value, path+"."+f[i].Name, out)
		}
	}
}

// overlap returns the first pair of spans, one from a and one from b, that
// share memory; with self set, b is a and each pair is compared once.
func overlap(a, b []span, self bool) (span, span, bool) {
	for i := range a {
		j0 := 0
		if self {
			j0 = i + 1
		}
		for j := j0; j < len(b); j++ {
			if a[i].lo < b[j].hi && b[j].lo < a[i].hi {
				return a[i], b[j], true
			}
		}
	}
	return span{}, span{}, false
}
