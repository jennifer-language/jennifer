// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package ownedtest

import (
	"fmt"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// recorder is a testing.TB that collects Errorf messages.
type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

func TestCheck(t *testing.T) {
	bv := func(s string) interpreter.Value { return interpreter.BytesVal([]byte(s)) }
	arg := bv("abc")
	cached := interpreter.GenericListVal([]interpreter.Value{bv("x")})
	inner := bv("in")
	cases := []struct {
		name string
		call func() interpreter.Value
		bad  bool
	}{
		{"fresh", func() interpreter.Value {
			return interpreter.GenericListVal([]interpreter.Value{bv("x"), bv("y")})
		}, false},
		{"returns its argument", func() interpreter.Value { return arg }, true},
		{"sub-slice of its argument", func() interpreter.Value {
			return interpreter.BytesVal(arg.Bytes()[1:2])
		}, true},
		{"cached result", func() interpreter.Value { return cached }, true},
		{"one backing twice", func() interpreter.Value {
			b := []byte("ab")
			return interpreter.GenericListVal([]interpreter.Value{
				interpreter.BytesVal(b[:1]), interpreter.BytesVal(b[1:]),
			})
		}, true},
		{"nested argument", func() interpreter.Value {
			return interpreter.GenericListVal([]interpreter.Value{inner})
		}, true},
	}
	for _, c := range cases {
		r := &recorder{TB: t}
		Check(r, c.name, c.call, arg, inner)
		if got := len(r.errs) > 0; got != c.bad {
			t.Errorf("%s: reported %v, want a report %v", c.name, r.errs, c.bad)
		}
	}
	r := &recorder{TB: t}
	CheckResult(r, "one call", arg, arg)
	if len(r.errs) == 0 {
		t.Errorf("CheckResult: an argument returned as the result was not reported")
	}
}
