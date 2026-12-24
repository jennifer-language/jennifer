// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package convert implements Jennifer's `convert` library: explicit value
// conversions between the primitive kinds, plus `typeOf` for runtime kind
// introspection.
package convert

import (
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the Jennifer name programs `use` to enable these functions.
const LibraryName = "convert"

// dataKind is the kind of a string that does not parse as the requested
// number or bool (M29.21): text from input, found bad. Converting a program
// value (a NaN float, an int other than 0 / 1) stays "runtime".
const dataKind = "convert"

// Install registers convert library functions on an interpreter. Every
// name is namespaced behind `convert.`. The four conversion
// callees are named `toInt`, `toFloat`, `toString`, `toBool` so they
// don't collide with the type keywords (`int`, `float`, ...); the
// `to`-prefixed verb also reads as English at the call site
// (`convert.toInt("42")`). `typeOf` stays as-is - it doesn't have a
// keyword collision and the name carries its own intent.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "toInt", toIntFn)
	in.RegisterNamespaced(LibraryName, "toFloat", toFloatFn)
	in.RegisterNamespaced(LibraryName, "toString", toStringFn)
	in.RegisterNamespaced(LibraryName, "toBool", toBoolFn)
	in.RegisterNamespaced(LibraryName, "typeOf", typeOfFn)
	in.RegisterNamespaced(LibraryName, "objectType", objectTypeFn)
	// bytes <-> string codecs. Two-argument shape (codec, value):
	// the codec name comes first, like every name-taking library
	// function; it selects the encoding (only "utf-8" today). Further codecs ship with the
	// `encoding` library.
	// Rune <-> code-point-integer, the inverse pair a Unicode algorithm
	// (Punycode, escaping) needs and that `strings.chars` (rune strings)
	// alone cannot give.
	in.RegisterNamespaced(LibraryName, "toCodepoint", toCodepointFn)
	in.RegisterNamespaced(LibraryName, "fromCodepoint", fromCodepointFn)
}

// toCodepointFn implements `convert.toCodepoint(char)`: the Unicode code point
// of a one-rune string, as an int. Errors unless the argument is exactly one
// code point (a grapheme cluster - base plus combining marks - is several code
// points and is rejected).
func toCodepointFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("toCodepoint", args); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("convert.toCodepoint: argument must be string, got %s", args[0].Kind)
	}
	s := args[0].Str()
	if utf8.RuneCountInString(s) != 1 {
		return runtime.Null(), fmt.Errorf("convert.toCodepoint: argument must be exactly one code point, got %s", limits.Quote(s))
	}
	// A lone invalid byte counts as one rune and decodes to U+FFFD; it is not
	// a code point of the input.
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size == 1 {
		return runtime.Null(), fmt.Errorf("convert.toCodepoint: argument is not valid UTF-8 (byte 0x%02X)", s[0])
	}
	return runtime.IntVal(int64(r)), nil
}

// fromCodepointFn implements `convert.fromCodepoint(n)`: the one-rune string
// for a Unicode code point (whole range, 1-4 UTF-8 bytes). Errors on a
// negative, out-of-range, or surrogate value.
func fromCodepointFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("fromCodepoint", args); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("convert.fromCodepoint: argument must be int, got %s", args[0].Kind)
	}
	n := args[0].Int()
	if n < 0 || n > utf8.MaxRune || (n >= 0xD800 && n <= 0xDFFF) {
		return runtime.Null(), fmt.Errorf("convert.fromCodepoint: %d is not a valid Unicode code point", n)
	}
	return runtime.StringVal(string(rune(n))), nil
}

// arityOne returns an error if args doesn't contain exactly one value.
func arityOne(name string, args []runtime.Value) error {
	if len(args) != 1 {
		return fmt.Errorf("convert.%s expects 1 argument, got %d", name, len(args))
	}
	return nil
}

// toIntFn implements `convert.toInt(v)`:
//   - int    -> identity
//   - float  -> the same integer if the float is integral, else an error
//   - string -> strconv.ParseInt(base 10, 64-bit); error on bad input
//   - bool   -> true=1, false=0
//   - null   -> error
func toIntFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 1 && len(args) != 2 {
		return runtime.Null(), fmt.Errorf("convert.toInt expects 1 or 2 arguments (value[, radix]), got %d", len(args))
	}
	v := args[0]
	// An optional radix parses a STRING's digits in a chosen base - a hex numeric
	// character reference, an octal permission mask, a binary flag word. The base
	// is one of 2, 8, 10, 16 (the bases Jennifer's int literals use), applied to
	// bare digits with no `0x` / `0o` / `0b` prefix (strip the prefix first). A
	// radix is meaningless for a non-string value, so passing one there is a misuse
	// rather than a silent no-op.
	if len(args) == 2 {
		if v.Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("convert.toInt: a radix is only valid when converting a string, not %s", v.Kind)
		}
		if args[1].Kind != runtime.KindInt {
			return runtime.Null(), fmt.Errorf("convert.toInt: radix must be int, got %s", args[1].Kind)
		}
		radix := args[1].Int()
		switch radix {
		case 2, 8, 10, 16:
		default:
			return runtime.Null(), fmt.Errorf("convert.toInt: radix must be 2, 8, 10, or 16, got %d", radix)
		}
		n, err := strconv.ParseInt(v.Str(), int(radix), 64)
		if err != nil {
			// A 0x / 0o / 0b prefix is never accepted under an explicit radix (its
			// letter is not a digit in the base), so the parse fails rather than
			// misreads - point the caller at the fix instead of a bare "invalid".
			if hasBasePrefix(v.Str()) {
				return runtime.Null(), dataerr.New(dataKind, "convert.toInt: %s (radix %d): a 0x / 0o / 0b prefix is not accepted; pass the bare digits", limits.Quote(v.Str()), radix)
			}
			return runtime.Null(), dataerr.New(dataKind, "convert.toInt: %s is not a valid base-%d integer", limits.Quote(v.Str()), radix)
		}
		return runtime.IntVal(n), nil
	}
	switch v.Kind {
	case runtime.KindInt:
		return v, nil
	case runtime.KindFloat:
		// Only an integral float converts: convert is canonical-only, so a
		// fractional part is not silently dropped (math.trunc / round /
		// floor / ceil choose how to round), and NaN / Inf / a value past
		// int64, where a bare int64(f) is platform-defined garbage, throw.
		f := v.Float()
		if math.IsNaN(f) {
			return runtime.Null(), fmt.Errorf("convert.toInt: value is not a number")
		}
		if math.IsInf(f, 0) || f >= 9223372036854775808.0 || f < -9223372036854775808.0 {
			return runtime.Null(), fmt.Errorf("convert.toInt: %g does not fit in an int", f)
		}
		if f != math.Trunc(f) {
			return runtime.Null(), fmt.Errorf("convert.toInt: %s is not an integral float; round it with math.trunc, math.round, math.floor or math.ceil, which return the int", runtime.DisplayFloat(f))
		}
		return runtime.IntVal(int64(f)), nil
	case runtime.KindString:
		n, err := strconv.ParseInt(v.Str(), 10, 64)
		if err != nil {
			// The one-arg form is decimal only, so a 0x / 0o / 0b number lands here;
			// point at the radix form rather than a bare "invalid".
			if hasBasePrefix(v.Str()) {
				return runtime.Null(), dataerr.New(dataKind, "convert.toInt: %s is not a decimal integer; for a 0x / 0o / 0b number use convert.toInt(s, radix) with the bare digits", limits.Quote(v.Str()))
			}
			return runtime.Null(), dataerr.New(dataKind, "convert.toInt: %s is not a valid integer", limits.Quote(v.Str()))
		}
		return runtime.IntVal(n), nil
	case runtime.KindBool:
		if v.Bool() {
			return runtime.IntVal(1), nil
		}
		return runtime.IntVal(0), nil
	}
	return runtime.Null(), fmt.Errorf("convert.toInt: cannot convert %s to int", v.Kind)
}

// hasBasePrefix reports whether s, after an optional leading + or -, begins with a
// 0x / 0o / 0b base prefix - the shape toInt's explicit-radix form rejects, so its
// error can say why.
func hasBasePrefix(s string) bool {
	if len(s) > 0 && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	if len(s) < 2 || s[0] != '0' {
		return false
	}
	switch s[1] {
	case 'x', 'X', 'o', 'O', 'b', 'B':
		return true
	}
	return false
}

// isDecimalFloat reports whether s is a decimal float:
// [+-]? (digits [. digits*] | . digits) ([eE] [+-]? digits)?
func isDecimalFloat(s string) bool {
	i := 0
	digits := func() int {
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		return i - start
	}
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	mant := digits()
	if i < len(s) && s[i] == '.' {
		i++
		mant += digits()
	}
	if mant == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		if digits() == 0 {
			return false
		}
	}
	return i == len(s)
}

// toFloatFn implements `convert.toFloat(v)`:
//   - int    -> convert
//   - float  -> identity
//   - string -> decimal float (see isDecimalFloat); error on bad input
//   - bool   -> true=1.0, false=0.0
//   - null   -> error
func toFloatFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("toFloat", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	switch v.Kind {
	case runtime.KindInt:
		return runtime.FloatVal(float64(v.Int())), nil
	case runtime.KindFloat:
		return v, nil
	case runtime.KindString:
		// strconv.ParseFloat also takes Go literal forms ("1_000", "0x1p4") and
		// "NaN" / "Inf" / "Infinity"; accept only the decimal form, as toInt
		// accepts only decimal digits. Jennifer's float model forbids NaN and
		// Infinity (the numeric stdlib assumes they cannot exist).
		if !isDecimalFloat(v.Str()) {
			return runtime.Null(), dataerr.New(dataKind, "convert.toFloat: %s is not a valid float", limits.Quote(v.Str()))
		}
		f, err := strconv.ParseFloat(v.Str(), 64)
		if err != nil {
			return runtime.Null(), dataerr.New(dataKind, "convert.toFloat: %s is not a valid float", limits.Quote(v.Str()))
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return runtime.Null(), dataerr.New(dataKind, "convert.toFloat: %s: NaN and Infinity are not representable", limits.Quote(v.Str()))
		}
		return runtime.FloatVal(f), nil
	case runtime.KindBool:
		if v.Bool() {
			return runtime.FloatVal(1.0), nil
		}
		return runtime.FloatVal(0.0), nil
	}
	return runtime.Null(), fmt.Errorf("convert.toFloat: cannot convert %s to float", v.Kind)
}

// toStringFn implements `convert.toString(v[, radix])`. One argument returns the
// value's display form (never fails; every kind has a defined Display). A second
// argument renders an int's digits in a chosen base - the print half of
// toInt(s, radix), so a value round-trips through either direction. The base is
// one of 2, 8, 10, 16 (toInt's set), produces bare lowercase digits with no 0x /
// 0o / 0b prefix, and is valid only for an int (a radix on any other kind is a
// misuse, mirroring toInt's string-only radix).
func toStringFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 2 {
		// The radix form was removed in 0.28.0 (M29.35): digits in a base are
		// a presentation, which printf owns.
		return runtime.Null(), fmt.Errorf("convert.toString expects 1 argument (value), got 2; for the digits of an int in a base, write io.sprintf(\"%%d|base=16\", n)")
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("convert.toString expects 1 argument (value), got %d", len(args))
	}
	return runtime.StringVal(args[0].Display()), nil
}

// toBoolFn implements `convert.toBool(v)` with strict canonical-only conversions:
//
//   - bool   -> identity
//   - int    -> 0 = false, 1 = true; any other int errors
//   - float  -> 0.0 = false, 1.0 = true; any other float errors
//   - string -> "true" = true, "false" = false; any other string errors
//   - null   -> always errors
//
// If you want "nonzero counts as true" semantics, write the comparison
// explicitly: `def b as bool init $x != 0;`.
func toBoolFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("toBool", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	switch v.Kind {
	case runtime.KindBool:
		return v, nil
	case runtime.KindInt:
		switch v.Int() {
		case 0:
			return runtime.BoolVal(false), nil
		case 1:
			return runtime.BoolVal(true), nil
		}
		return runtime.Null(), fmt.Errorf("convert.toBool: %d: only 0 and 1 are accepted (use `$x != 0` for truthiness)", v.Int())
	case runtime.KindFloat:
		switch v.Float() {
		case 0:
			return runtime.BoolVal(false), nil
		case 1:
			return runtime.BoolVal(true), nil
		}
		return runtime.Null(), fmt.Errorf("convert.toBool: %s: only 0.0 and 1.0 are accepted (use `$x != 0.0` for truthiness)", runtime.DisplayFloat(v.Float()))
	case runtime.KindString:
		switch v.Str() {
		case "true":
			return runtime.BoolVal(true), nil
		case "false":
			return runtime.BoolVal(false), nil
		}
		return runtime.Null(), dataerr.New(dataKind, "convert.toBool: %s: only \"true\" or \"false\" are accepted", limits.Quote(v.Str()))
	}
	return runtime.Null(), fmt.Errorf("convert.toBool: cannot convert %s to bool", v.Kind)
}

// typeOfFn returns the runtime kind name of its argument as a string:
// "null", "int", "float", "string", or "bool". Useful for debugging and
// runtime introspection.
func typeOfFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("typeOf", args); err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(args[0].Kind.String()), nil
}

// objectTypeFn implements `convert.objectType(v) -> string`: the specific
// registered name of an opaque object value (e.g. "json.Value"), where
// convert.typeOf only reports the generic "object". Errors on a non-object.
func objectTypeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("objectType", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	if v.Kind != runtime.KindObject {
		return runtime.Null(), fmt.Errorf("convert.objectType: argument must be an object (convert.typeOf == \"object\"), got %s", v.Kind)
	}
	return runtime.StringVal(v.StructNS() + "." + v.StructName()), nil
}
