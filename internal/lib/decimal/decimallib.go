// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package decimallib is the `decimal` library: exact base-10 arithmetic over an
// opaque `decimal.Decimal` (a math/big coefficient and a scale), for money and
// anything else binary floats round wrongly. add / sub / mul are exact; div
// either is exact or rounds to a scale the caller names; round rounds by a named
// mode (half-even by default). `==` compares values (1.0 == 1.00) while the
// scale is kept for display. Go standard library only, TinyGo-clean.
package decimallib

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// LibraryName is the namespace prefix (`decimal.`) and the `use` name.
const LibraryName = "decimal"

type Value = runtime.Value

// decValue is the native payload of a decimal.Decimal.
type decValue struct{ d dec }

func (v *decValue) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*decValue)
	return ok && cmp(v.d, o.d) == 0
}

// AllocBytes implements runtime.AllocSizer: the coefficient's words, which
// every operation but a few builds anew.
func (v *decValue) AllocBytes() int64 { return int64(v.d.coef.BitLen()+7) / 8 }

func (v *decValue) DisplayNative() string { return v.d.String() }

func wrap(d dec) Value {
	return runtime.NativeObjectVal(LibraryName, "Decimal", &decValue{d: d})
}

// Install registers the decimal surface.
func Install(in runtime.Registry) {
	in.RegisterNamespacedObject(LibraryName, "Decimal", nil)
	// An uninitialised `def d as decimal.Decimal;` is 0.
	in.SetNativeObjectZero(LibraryName, "Decimal", &decValue{d: fromInt(0)})

	reg := func(name string, fn runtime.Builtin) { in.RegisterNamespaced(LibraryName, name, fn) }
	reg("from", fromFn)
	reg("add", binary("add", add))
	reg("sub", binary("sub", sub))
	reg("mul", binary("mul", mul))
	reg("div", divFn)
	reg("neg", unary("neg", func(d dec) (dec, error) { return dec{coef: new(big.Int).Neg(d.coef), scale: d.scale}, nil }))
	reg("abs", unary("abs", func(d dec) (dec, error) { return dec{coef: new(big.Int).Abs(d.coef), scale: d.scale}, nil }))
	reg("normalize", unary("normalize", func(d dec) (dec, error) { return normalize(d), nil }))
	reg("round", roundFn)
	// The rounding of round / divRound options: mode defaults to "half-even".
	in.RegisterNamespacedStruct(LibraryName, "RoundOptions", []types.Field{
		{Name: "mode", Type: types.PrimitiveType(types.TypeString), Default: `"half-even"`},
	})
	reg("roundWith", roundWithFn)
	reg("divRound", divRoundFn)
	reg("divRoundWith", divRoundWithFn)
	reg("pow", powFn)
	reg("sum", sumFn)
	reg("compare", compareFn)
	reg("sign", info("sign", func(d dec) Value { return runtime.IntVal(int64(d.coef.Sign())) }))
	reg("scale", info("scale", func(d dec) Value { return runtime.IntVal(int64(d.scale)) }))
	reg("isInteger", info("isInteger", func(d dec) Value { return runtime.BoolVal(isInteger(d)) }))
	reg("toInt", toIntFn)
	reg("toFloat", toFloatFn)
}

// --- errors -----------------------------------------------------------------

// raise turns an arithmetic failure into the catchable error a caller sees:
// kind "limit" for a result past maxDigits, kind "decimal" for the rest.
func raise(ctx runtime.BuiltinCtx, fn string, err error) error {
	kind, msg := "decimal", err.Error()
	switch {
	case errors.Is(err, errExponent):
		kind, msg = "limit", fmt.Sprintf("the exponent adds more than %d zeros", maxExpZeros)
	case errors.Is(err, errLimit):
		kind, msg = "limit", fmt.Sprintf("the result would have more than %d digits", maxDigits)
	case errors.Is(err, errInexact):
		msg = "the quotient has no finite decimal form; use decimal.divRound with a scale"
	}
	return runtime.RaiseError(kind, "decimal."+fn+": "+msg, ctx.File, ctx.Line, ctx.Col)
}

// --- arguments --------------------------------------------------------------

func describe(v Value) string {
	if v.Kind == runtime.KindObject || v.Kind == runtime.KindStruct {
		return v.StructNS() + "." + v.StructName()
	}
	return v.Kind.String()
}

// operand reads a Decimal, an int, or a decimal string. A float is not taken
// here: decimal.from makes that conversion explicit.
func operand(ctx runtime.BuiltinCtx, fn string, v Value) (dec, error) {
	if n, ok := v.AsNativeObject(LibraryName, "Decimal"); ok {
		return n.(*decValue).d, nil
	}
	switch v.Kind {
	case runtime.KindInt:
		return fromInt(v.Int()), nil
	case runtime.KindString:
		d, err := parse(v.Str())
		if err != nil {
			return dec{}, raise(ctx, fn, err)
		}
		return d, nil
	case runtime.KindFloat:
		return dec{}, fmt.Errorf("decimal.%s: a float operand must go through decimal.from first", fn)
	}
	return dec{}, fmt.Errorf("decimal.%s: operand must be a decimal.Decimal, int or string, got %s", fn, describe(v))
}

func modeArg(fn string, v Value) (mode, error) {
	if v.Kind != runtime.KindString {
		return 0, fmt.Errorf("decimal.%s: rounding mode must be a string, got %s", fn, describe(v))
	}
	m, ok := modeNames[v.Str()]
	if !ok {
		return 0, fmt.Errorf("decimal.%s: unknown rounding mode %q; known: %s", fn, v.Str(), modeList)
	}
	return m, nil
}

func scaleArg(fn string, v Value) (int, error) {
	if v.Kind != runtime.KindInt {
		return 0, fmt.Errorf("decimal.%s: scale must be int, got %s", fn, describe(v))
	}
	if v.Int() < 0 || v.Int() > maxDigits {
		return 0, fmt.Errorf("decimal.%s: scale must be in 0..%d, got %d", fn, maxDigits, v.Int())
	}
	return int(v.Int()), nil
}

// --- builtins ---------------------------------------------------------------

// fromFn implements `decimal.from(x)` for a string, an int or a float.
func fromFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("decimal.from expects 1 argument (string, int or float), got %d", len(args))
	}
	if args[0].Kind == runtime.KindFloat {
		d, err := fromFloat(args[0].Float())
		if err != nil {
			return runtime.Null(), raise(ctx, "from", err)
		}
		return wrap(d), nil
	}
	d, err := operand(ctx, "from", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(d), nil
}

func binary(fn string, op func(a, b dec) (dec, error)) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
		if len(args) != 2 {
			return runtime.Null(), fmt.Errorf("decimal.%s expects 2 arguments, got %d", fn, len(args))
		}
		a, err := operand(ctx, fn, args[0])
		if err != nil {
			return runtime.Null(), err
		}
		b, err := operand(ctx, fn, args[1])
		if err != nil {
			return runtime.Null(), err
		}
		r, err := op(a, b)
		if err != nil {
			return runtime.Null(), raise(ctx, fn, err)
		}
		return wrap(r), nil
	}
}

func unary(fn string, op func(d dec) (dec, error)) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("decimal.%s expects 1 argument, got %d", fn, len(args))
		}
		d, err := operand(ctx, fn, args[0])
		if err != nil {
			return runtime.Null(), err
		}
		r, err := op(d)
		if err != nil {
			return runtime.Null(), raise(ctx, fn, err)
		}
		return wrap(r), nil
	}
}

func info(fn string, get func(d dec) Value) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("decimal.%s expects 1 argument, got %d", fn, len(args))
		}
		d, err := operand(ctx, fn, args[0])
		if err != nil {
			return runtime.Null(), err
		}
		return get(d), nil
	}
}

// modeHint renders a removed positional rounding mode for the error that
// names the options form.
func modeHint(v Value) string {
	if v.Kind == runtime.KindString {
		return fmt.Sprintf("%q", v.Str())
	}
	return "..."
}

// divFn implements `decimal.div(a, b)`, the exact quotient; divRound takes
// a scale.
func divFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	switch len(args) {
	case 2:
	case 3:
		return runtime.Null(), errors.New("decimal.div expects 2 arguments (a, b), got 3; for a scale, write decimal.divRound(a, b, scale)")
	case 4:
		return runtime.Null(), fmt.Errorf("decimal.div expects 2 arguments (a, b), got 4; for a scale and a rounding mode, write decimal.divRound(a, b, scale, decimal.RoundOptions{mode: %s})", modeHint(args[3]))
	default:
		return runtime.Null(), fmt.Errorf("decimal.div expects 2 arguments (a, b), got %d", len(args))
	}
	a, err := operand(ctx, "div", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	b, err := operand(ctx, "div", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	r, err := div(a, b, -1, halfEven)
	if err != nil {
		return runtime.Null(), raise(ctx, "div", err)
	}
	return wrap(r), nil
}

// roundFn implements `decimal.round(d, scale[, decimal.RoundOptions])`,
// rounding half-even without options.
func roundFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) == 3 {
		return roundOptsFn(ctx, "round", args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("decimal.round expects 2 or 3 arguments (d, scale[, decimal.RoundOptions]), got %d", len(args))
	}
	d, err := operand(ctx, "round", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	scale, err := scaleArg("round", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	r, err := roundTo(d, scale, halfEven)
	if err != nil {
		return runtime.Null(), raise(ctx, "round", err)
	}
	return wrap(r), nil
}

// roundOptions reads a decimal.RoundOptions: the mode, declared default
// "half-even"; "" is an unknown mode.
func roundOptions(fn string, o Value) (mode, error) {
	if o.Kind != runtime.KindStruct || o.StructNS() != LibraryName || o.StructName() != "RoundOptions" {
		return 0, fmt.Errorf("decimal.%s: options must be a decimal.RoundOptions, got %s", fn, describe(o))
	}
	for _, f := range o.Fields() {
		if f.Name == "mode" {
			return modeArg(fn, f.Value)
		}
	}
	return halfEven, nil
}

// roundWithFn implements `decimal.roundWith`, the deprecated alias of
// decimal.round with options (removed in 0.32.0).
func roundWithFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return roundOptsFn(ctx, "roundWith", args)
}

// roundOptsFn is round with a decimal.RoundOptions, errors naming
// decimal.<fn>.
func roundOptsFn(ctx runtime.BuiltinCtx, fn string, args []Value) (Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("decimal.%s expects 3 arguments (d, scale, decimal.RoundOptions), got %d", fn, len(args))
	}
	d, err := operand(ctx, fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	scale, err := scaleArg(fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	m, err := roundOptions(fn, args[2])
	if err != nil {
		return runtime.Null(), err
	}
	r, err := roundTo(d, scale, m)
	if err != nil {
		return runtime.Null(), raise(ctx, fn, err)
	}
	return wrap(r), nil
}

// divRoundFn implements `decimal.divRound(a, b, scale[,
// decimal.RoundOptions])`: the quotient at exactly scale places, rounded
// half-even without options.
func divRoundFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) == 4 {
		return divRoundOptsFn(ctx, "divRound", args)
	}
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("decimal.divRound expects 3 or 4 arguments (a, b, scale[, decimal.RoundOptions]), got %d", len(args))
	}
	return divAtScale(ctx, "divRound", args, halfEven)
}

// divRoundWithFn implements `decimal.divRoundWith`, the deprecated alias of
// decimal.divRound with options (removed in 0.32.0).
func divRoundWithFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	return divRoundOptsFn(ctx, "divRoundWith", args)
}

// divRoundOptsFn is divRound with a decimal.RoundOptions, errors naming
// decimal.<fn>.
func divRoundOptsFn(ctx runtime.BuiltinCtx, fn string, args []Value) (Value, error) {
	if len(args) != 4 {
		return runtime.Null(), fmt.Errorf("decimal.%s expects 4 arguments (a, b, scale, decimal.RoundOptions), got %d", fn, len(args))
	}
	m, err := roundOptions(fn, args[3])
	if err != nil {
		return runtime.Null(), err
	}
	return divAtScale(ctx, fn, args, m)
}

// divAtScale divides args[0] by args[1] to args[2] places, rounded by m.
func divAtScale(ctx runtime.BuiltinCtx, fn string, args []Value, m mode) (Value, error) {
	a, err := operand(ctx, fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	b, err := operand(ctx, fn, args[1])
	if err != nil {
		return runtime.Null(), err
	}
	scale, err := scaleArg(fn, args[2])
	if err != nil {
		return runtime.Null(), err
	}
	r, err := div(a, b, scale, m)
	if err != nil {
		return runtime.Null(), raise(ctx, fn, err)
	}
	return wrap(r), nil
}

// powFn implements `decimal.pow(d, n)` for an int n >= 0.
func powFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("decimal.pow expects 2 arguments (d, n), got %d", len(args))
	}
	d, err := operand(ctx, "pow", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindInt || args[1].Int() < 0 {
		return runtime.Null(), fmt.Errorf("decimal.pow: the exponent must be an int >= 0")
	}
	if args[1].Int() > maxDigits*4 {
		return runtime.Null(), raise(ctx, "pow", errLimit)
	}
	r, err := pow(d, int(args[1].Int()))
	if err != nil {
		return runtime.Null(), raise(ctx, "pow", err)
	}
	return wrap(r), nil
}

// sumFn implements `decimal.sum(xs)` over a list of operands; the empty sum is 0.
func sumFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 || args[0].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("decimal.sum expects 1 argument, a list of decimals")
	}
	total := fromInt(0)
	for _, v := range args[0].List() {
		d, err := operand(ctx, "sum", v)
		if err != nil {
			return runtime.Null(), err
		}
		if total, err = add(total, d); err != nil {
			return runtime.Null(), raise(ctx, "sum", err)
		}
	}
	return wrap(total), nil
}

// compareFn implements `decimal.compare(a, b) -> -1 | 0 | 1`.
func compareFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("decimal.compare expects 2 arguments, got %d", len(args))
	}
	a, err := operand(ctx, "compare", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	b, err := operand(ctx, "compare", args[1])
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.IntVal(int64(cmp(a, b))), nil
}

// toIntFn implements `decimal.toInt(d)`: only an integral value that fits int.
func toIntFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("decimal.toInt expects 1 argument, got %d", len(args))
	}
	d, err := operand(ctx, "toInt", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if !isInteger(d) {
		return runtime.Null(), raise(ctx, "toInt", fmt.Errorf("%s has a fractional part; round it first", shortDecimal(d)))
	}
	n := new(big.Int).Quo(d.coef, pow10(d.scale))
	if !n.IsInt64() {
		return runtime.Null(), raise(ctx, "toInt", fmt.Errorf("%s does not fit an int", shortDecimal(d)))
	}
	return runtime.IntVal(n.Int64()), nil
}

// shortDecimal is d's text for an error message: whole up to 40 characters,
// else its first digits and its length, so a million-digit value does not
// become a megabyte message.
func shortDecimal(d dec) string {
	s := d.String()
	if len(s) <= 40 {
		return s
	}
	return fmt.Sprintf("%s... (%d characters)", s[:24], len(s))
}

// toFloatFn implements `decimal.toFloat(d)`: the nearest float.
func toFloatFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("decimal.toFloat expects 1 argument, got %d", len(args))
	}
	d, err := operand(ctx, "toFloat", args[0])
	if err != nil {
		return runtime.Null(), err
	}
	f, err := strconv.ParseFloat(d.String(), 64)
	if err != nil {
		return runtime.Null(), raise(ctx, "toFloat", fmt.Errorf("%s is out of float range", shortDecimal(d)))
	}
	return runtime.FloatVal(f), nil
}

// FromText returns the decimal.Decimal value of a decimal number's text
// (`parse` syntax), for another library that hands one out (the document
// accessors' asDecimal). Past the digit cap it is a limits.CapError; text
// that does not parse is a plain error.
func FromText(s string) (Value, error) {
	d, err := parse(s)
	if errors.Is(err, errLimit) {
		return runtime.Null(), limits.Capf("the number has more than %d digits", maxDigits)
	}
	if err != nil {
		return runtime.Null(), err
	}
	return wrap(d), nil
}
