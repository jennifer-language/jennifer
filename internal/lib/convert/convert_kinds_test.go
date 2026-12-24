// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package convert

import (
	"math"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// M29.21: a string that does not parse is kind "convert"; converting a program
// value that has no result, and every misuse, stays "runtime" ("").
func TestErrorKinds(t *testing.T) {
	str := runtime.StringVal
	i := runtime.IntVal
	cases := []struct {
		name string
		fn   runtime.Builtin
		args []runtime.Value
		kind string
	}{
		{"toInt text", toIntFn, []runtime.Value{str("abc")}, "convert"},
		{"toInt prefix", toIntFn, []runtime.Value{str("0x1f")}, "convert"},
		{"toInt overflow", toIntFn, []runtime.Value{str("99999999999999999999")}, "convert"},
		{"toInt radix digit", toIntFn, []runtime.Value{str("12"), i(2)}, "convert"},
		{"toInt radix prefix", toIntFn, []runtime.Value{str("0xff"), i(16)}, "convert"},
		{"toFloat text", toFloatFn, []runtime.Value{str("1.2.3")}, "convert"},
		{"toFloat NaN text", toFloatFn, []runtime.Value{str("NaN")}, "convert"},
		{"toFloat overflow", toFloatFn, []runtime.Value{str("1e999")}, "convert"},
		{"toBool text", toBoolFn, []runtime.Value{str("yes")}, "convert"},
		{"toInt NaN float", toIntFn, []runtime.Value{runtime.FloatVal(math.NaN())}, ""},
		{"toInt fractional float", toIntFn, []runtime.Value{runtime.FloatVal(2.5)}, ""},
		{"toInt null", toIntFn, []runtime.Value{runtime.Null()}, ""},
		{"toInt bad radix", toIntFn, []runtime.Value{str("12"), i(3)}, ""},
		{"toInt radix on int", toIntFn, []runtime.Value{i(1), i(16)}, ""},
		{"toBool int", toBoolFn, []runtime.Value{i(2)}, ""},
		{"toBool float", toBoolFn, []runtime.Value{runtime.FloatVal(0.5)}, ""},
		{"toCodepoint two runes", toCodepointFn, []runtime.Value{str("ab")}, ""},
		{"arity", toFloatFn, nil, ""},
	}
	for _, c := range cases {
		_, err := c.fn(runtime.BuiltinCtx{}, c.args)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if got := dataerr.KindOf(err); got != c.kind {
			t.Errorf("%s: %v: kind %q, want %q", c.name, err, got, c.kind)
		}
	}
}

// TestLongInputIsCut: an error quotes the start of a long string, so that a
// bad input does not become an equally long log line.
func TestLongInputIsCut(t *testing.T) {
	long := runtime.StringVal(strings.Repeat("x", 100000))
	for name, fn := range map[string]runtime.Builtin{"toInt": toIntFn, "toFloat": toFloatFn, "toBool": toBoolFn, "toCodepoint": toCodepointFn} {
		_, err := fn(runtime.BuiltinCtx{}, []runtime.Value{long})
		if err == nil || len(err.Error()) > 300 {
			t.Errorf("%s: want an error of at most 300 bytes, got %d", name, len(fmtErr(err)))
		}
	}
}

func fmtErr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
