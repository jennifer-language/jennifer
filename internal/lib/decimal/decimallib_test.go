// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package decimallib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

func str(s string) Value { return runtime.StringVal(s) }
func num(n int64) Value  { return runtime.IntVal(n) }

func call(t *testing.T, fn runtime.Builtin, args ...Value) Value {
	t.Helper()
	v, err := fn(runtime.BuiltinCtx{}, args)
	if err != nil {
		t.Fatalf("call%v: %v", args, err)
	}
	return v
}

// kindOf returns the error kind (an *ErrorSignal's kind, or "runtime").
func kindOf(err error) string {
	if sig, ok := err.(*runtime.ErrorSignal); ok {
		for _, f := range sig.Value.Fields() {
			if f.Name == "kind" {
				return f.Value.Str()
			}
		}
	}
	return "runtime"
}

func fails(t *testing.T, kind, want string, fn runtime.Builtin, args ...Value) {
	t.Helper()
	_, err := fn(runtime.BuiltinCtx{}, args)
	if err == nil {
		t.Fatalf("call%v: want a %s error", args, kind)
	}
	msg := err.Error()
	if sig, ok := err.(*runtime.ErrorSignal); ok {
		for _, f := range sig.Value.Fields() {
			if f.Name == "message" {
				msg = f.Value.Str()
			}
		}
	}
	if kindOf(err) != kind || !strings.Contains(msg, want) {
		t.Fatalf("call%v: got %s %q, want %s containing %q", args, kindOf(err), msg, kind, want)
	}
}

func s(v Value) string { return v.Display() }

func TestParseAndDisplay(t *testing.T) {
	for in, want := range map[string]string{
		"0":        "0",
		"-0":       "0",
		"12.340":   "12.340",
		"-0.05":    "-0.05",
		"+7":       "7",
		".5":       "0.5",
		"5.":       "5",
		"1e3":      "1000",
		"1.5E-3":   "0.0015",
		"-2.50e1":  "-25.0",
		"00012.30": "12.30",
		"123456789012345678901234567890.123456789": "123456789012345678901234567890.123456789",
	} {
		if got := s(call(t, fromFn, str(in))); got != want {
			t.Errorf("from(%q) = %s, want %s", in, got, want)
		}
	}
	for _, bad := range []string{"", "-", ".", "1.2.3", "1e", "1e+", "abc", "1_000", " 1", "NaN", "Inf", "0x10", "1,5"} {
		fails(t, "decimal", "is not a decimal number", fromFn, str(bad))
	}
	fails(t, "limit", "more than", fromFn, str("1e999999999"))
	// Past 2^31 the exponent still reaches the cap, not a parse error, on
	// a 32-bit int too (M29.6).
	fails(t, "limit", "more than", fromFn, str("1e9999999999"))
	if got := s(call(t, fromFn, num(-42))); got != "-42" {
		t.Errorf("from(-42) = %s", got)
	}
	// a float goes in by its shortest form, not its binary expansion
	for f, want := range map[float64]string{0.1: "0.1", 2.5: "2.5", 1e21: "1000000000000000000000", -3.0: "-3"} {
		if got := s(call(t, fromFn, runtime.FloatVal(f))); got != want {
			t.Errorf("from(%v) = %s, want %s", f, got, want)
		}
	}
}

func TestExactArithmetic(t *testing.T) {
	cases := []struct {
		fn   runtime.Builtin
		a, b string
		want string
	}{
		{binary("add", add), "0.1", "0.2", "0.3"},
		{binary("add", add), "10.00", "0.005", "10.005"},
		{binary("sub", sub), "1", "0.999", "0.001"},
		{binary("sub", sub), "-1.5", "2.25", "-3.75"},
		{binary("mul", mul), "10.00", "1.2", "12.000"},
		{binary("mul", mul), "-0.5", "0.5", "-0.25"},
	}
	for _, c := range cases {
		if got := s(call(t, c.fn, str(c.a), str(c.b))); got != c.want {
			t.Errorf("%s op %s = %s, want %s", c.a, c.b, got, c.want)
		}
	}
	// operands may be ints, strings or Decimals; floats must go through from
	d := call(t, fromFn, str("2.5"))
	if got := s(call(t, binary("mul", mul), d, num(4))); got != "10.0" {
		t.Errorf("2.5 * 4 = %s", got)
	}
	fails(t, "runtime", "through decimal.from", binary("add", add), d, runtime.FloatVal(1.5))
	fails(t, "runtime", "operand must be", binary("add", add), d, runtime.BoolVal(true))
}

func TestDivision(t *testing.T) {
	divs := []struct {
		args []Value
		want string
	}{
		{[]Value{str("1"), str("4")}, "0.25"},
		{[]Value{str("10"), str("8")}, "1.25"},
		{[]Value{str("7.50"), str("2.5")}, "3.0"}, // keeps scale 2 - 1, as Java and Python do
		{[]Value{str("1"), str("0.002")}, "500"},
		{[]Value{str("-3"), str("-0.6")}, "5"},
		{[]Value{str("1"), str("-8")}, "-0.125"},
		{[]Value{str("0"), str("7")}, "0"},
	}
	for _, c := range divs {
		if got := s(call(t, divFn, c.args...)); got != c.want {
			t.Errorf("div%v = %s, want %s", c.args, got, c.want)
		}
	}
	fails(t, "decimal", "no finite decimal form; use decimal.divRound with a scale", divFn, str("1"), str("3"))
	fails(t, "decimal", "division by zero", divFn, str("1"), str("0.00"))
}

// roundOpts builds a decimal.RoundOptions with mode.
func roundOpts(mode string) Value {
	return runtime.NamespacedStructVal(LibraryName, "RoundOptions", []runtime.StructField{{Name: "mode", Value: str(mode)}})
}

func TestDivRound(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		scale int64
		want  string
	}{
		{"10", "3", 4, "3.3333"},
		{"20", "3", 2, "6.67"},
		{"-20", "3", 2, "-6.67"},
		{"1", "8", 2, "0.12"}, // 0.125 half-even
		{"1", "4", 4, "0.2500"},
	} {
		if got := s(call(t, divRoundFn, str(c.a), str(c.b), num(c.scale))); got != c.want {
			t.Errorf("divRound(%s, %s, %d) = %s, want %s", c.a, c.b, c.scale, got, c.want)
		}
	}
	for _, c := range []struct {
		a, b  string
		scale int64
		mode  string
		want  string
	}{
		{"2", "3", 0, "down", "0"},
		{"1", "8", 2, "half-up", "0.13"},
		{"1", "8", 2, "half-even", "0.12"},
	} {
		if got := s(call(t, divRoundFn, str(c.a), str(c.b), num(c.scale), roundOpts(c.mode))); got != c.want {
			t.Errorf("divRound(%s, %s, %d, %q) = %s, want %s", c.a, c.b, c.scale, c.mode, got, c.want)
		}
	}
	fails(t, "decimal", "division by zero", divRoundFn, str("1"), str("0"), num(2))
	fails(t, "runtime", "unknown rounding mode", divRoundFn, str("1"), str("3"), num(2), roundOpts("nearest"))
	// mode declares the default "half-even" (M32.12): an explicit "" is an
	// unknown mode.
	fails(t, "runtime", `unknown rounding mode ""`, divRoundFn, str("1"), str("3"), num(2), roundOpts(""))
	fails(t, "runtime", "scale must be in", divRoundFn, str("1"), str("3"), num(-1))
}

// Every mode against the classic table (Java's RoundingMode documentation),
// rounding to an integer.
func TestRoundingModes(t *testing.T) {
	inputs := []string{"5.5", "2.5", "1.6", "1.1", "1.0", "-1.0", "-1.1", "-1.6", "-2.5", "-5.5"}
	want := map[string][]string{
		"up":        {"6", "3", "2", "2", "1", "-1", "-2", "-2", "-3", "-6"},
		"down":      {"5", "2", "1", "1", "1", "-1", "-1", "-1", "-2", "-5"},
		"ceiling":   {"6", "3", "2", "2", "1", "-1", "-1", "-1", "-2", "-5"},
		"floor":     {"5", "2", "1", "1", "1", "-1", "-2", "-2", "-3", "-6"},
		"half-up":   {"6", "3", "2", "1", "1", "-1", "-1", "-2", "-3", "-6"},
		"half-down": {"5", "2", "2", "1", "1", "-1", "-1", "-2", "-2", "-5"},
		"half-even": {"6", "2", "2", "1", "1", "-1", "-1", "-2", "-2", "-6"},
	}
	for m, outs := range want {
		for i, in := range inputs {
			if got := s(call(t, roundFn, str(in), num(0), roundOpts(m))); got != outs[i] {
				t.Errorf("round(%s, 0, %s) = %s, want %s", in, m, got, outs[i])
			}
		}
	}
	// half-even is the default; a larger scale pads with zeros
	for _, c := range [][3]string{{"2.675", "2", "2.68"}, {"2.665", "2", "2.66"}, {"1.5", "3", "1.500"}, {"0.0049", "2", "0.00"}} {
		n := map[string]int64{"2": 2, "3": 3}[c[1]]
		if got := s(call(t, roundFn, str(c[0]), num(n))); got != c[2] {
			t.Errorf("round(%s, %s) = %s, want %s", c[0], c[1], got, c[2])
		}
	}
}

func TestEqualityAndCompare(t *testing.T) {
	a := call(t, fromFn, str("1.0"))
	b := call(t, fromFn, str("1.00"))
	if !a.Equal(b) {
		t.Error("1.0 == 1.00 should be true")
	}
	if s(b) != "1.00" {
		t.Errorf("the scale is kept for display: %s", s(b))
	}
	if a.Equal(call(t, fromFn, str("1.01"))) {
		t.Error("1.0 == 1.01 should be false")
	}
	for _, c := range []struct {
		a, b string
		want int64
	}{{"1.5", "1.50", 0}, {"-2", "1", -1}, {"0.1", "0.09", 1}, {"100", "1e2", 0}} {
		if got := call(t, compareFn, str(c.a), str(c.b)).Int(); got != c.want {
			t.Errorf("compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestHelpers(t *testing.T) {
	if got := s(call(t, unary("normalize", func(d dec) (dec, error) { return normalize(d), nil }), str("12.3400"))); got != "12.34" {
		t.Errorf("normalize = %s", got)
	}
	if got := s(call(t, unary("normalize", func(d dec) (dec, error) { return normalize(d), nil }), str("100"))); got != "100" {
		t.Errorf("normalize keeps integer zeros: %s", got)
	}
	if got := s(call(t, powFn, str("2"), num(100))); got != "1267650600228229401496703205376" {
		t.Errorf("2^100 = %s", got)
	}
	if got := s(call(t, powFn, str("1.1"), num(2))); got != "1.21" {
		t.Errorf("1.1^2 = %s", got)
	}
	if got := s(call(t, powFn, str("-3"), num(0))); got != "1" {
		t.Errorf("x^0 = %s", got)
	}
	fails(t, "limit", "more than", powFn, str("10"), num(2*maxDigits))
	fails(t, "limit", "more than", powFn, str("1.5"), num(maxDigits))
	list := runtime.ListVal(types.Type{}, []Value{str("19.99"), num(5), call(t, fromFn, str("0.01"))})
	if got := s(call(t, sumFn, list)); got != "25.00" {
		t.Errorf("sum = %s", got)
	}
	if got := s(call(t, sumFn, runtime.ListVal(types.Type{}, nil))); got != "0" {
		t.Errorf("empty sum = %s", got)
	}
	if got := call(t, info("isInteger", func(d dec) Value { return runtime.BoolVal(isInteger(d)) }), str("3.000")); !got.Bool() {
		t.Error("3.000 is an integer")
	}
	if got := call(t, toIntFn, str("42.00")).Int(); got != 42 {
		t.Errorf("toInt = %d", got)
	}
	fails(t, "decimal", "fractional part", toIntFn, str("1.5"))
	fails(t, "decimal", "does not fit an int", toIntFn, str("9223372036854775808"))
	if got := call(t, toFloatFn, str("0.1")).Float(); got != 0.1 {
		t.Errorf("toFloat = %v", got)
	}
	fails(t, "decimal", "out of float range", toFloatFn, str("1e400"))
}

// round and divRound take their decimal.RoundOptions as an optional last
// argument: empty options are the plain call, another type and one argument
// more are refused naming the function, and the roundWith / divRoundWith
// aliases behave the same under their own names.
func TestRoundOptionalOptions(t *testing.T) {
	empty := runtime.NamespacedStructVal(LibraryName, "RoundOptions", nil)
	if a, b := s(call(t, roundFn, str("2.675"), num(2), empty)), s(call(t, roundFn, str("2.675"), num(2))); a != b {
		t.Errorf("round with empty options = %s, plain = %s", a, b)
	}
	if a, b := s(call(t, divRoundFn, str("1"), str("8"), num(2), empty)), s(call(t, divRoundFn, str("1"), str("8"), num(2))); a != b {
		t.Errorf("divRound with empty options = %s, plain = %s", a, b)
	}
	if got := s(call(t, roundWithFn, str("2.5"), num(0), roundOpts("up"))); got != "3" {
		t.Errorf("roundWith up = %s, want 3", got)
	}
	if got := s(call(t, divRoundWithFn, str("1"), str("8"), num(2), roundOpts("half-up"))); got != "0.13" {
		t.Errorf("divRoundWith half-up = %s, want 0.13", got)
	}
	fails(t, "runtime", "decimal.round: options must be a decimal.RoundOptions, got string", roundFn, str("1.5"), num(0), str("up"))
	fails(t, "runtime", "decimal.divRound: options must be a decimal.RoundOptions", divRoundFn, str("1"), str("3"), num(2), str("up"))
	fails(t, "runtime", "decimal.round expects 2 or 3 arguments", roundFn, str("1.5"), num(0), empty, empty)
	fails(t, "runtime", "decimal.divRound expects 3 or 4 arguments", divRoundFn, str("1"), str("3"), num(2), empty, empty)
	fails(t, "runtime", "decimal.roundWith: options must be", roundWithFn, str("1.5"), num(0), str("up"))
	fails(t, "runtime", "decimal.divRoundWith: unknown rounding mode", divRoundWithFn, str("1"), str("3"), num(2), roundOpts("nearest"))
	fails(t, "runtime", "decimal.divRound(a, b, scale, decimal.RoundOptions{mode: \"up\"})", divFn, str("1"), str("3"), num(2), str("up"))
}
