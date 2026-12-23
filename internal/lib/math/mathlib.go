// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package mathlib implements Jennifer's `math` library: a small set of
// frequently-needed numeric functions plus the constants PI and E. Strict
// error policy: anything mathematically undefined (sqrt of negative, NaN/Inf
// results) is rejected at runtime rather than letting NaN propagate.
//
// The Go package is named mathlib to avoid colliding with Go's standard
// `math` package, which this implementation depends on.
package mathlib

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"fmt"
	"math"
	mathrand "math/rand"
	"sync"
	"time"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the Jennifer name programs `use` to enable these functions.
const LibraryName = "math"

// Install registers math library functions and constants on an interpreter.
// Every name lives behind the `math.` prefix.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "abs", absFn)
	in.RegisterNamespaced(LibraryName, "min", minFn)
	in.RegisterNamespaced(LibraryName, "max", maxFn)
	in.RegisterNamespaced(LibraryName, "sqrt", sqrtFn)
	in.RegisterNamespaced(LibraryName, "pow", powFn)
	in.RegisterNamespaced(LibraryName, "powInt", powIntFn)
	in.RegisterNamespaced(LibraryName, "floor", floorFn)
	in.RegisterNamespaced(LibraryName, "ceil", ceilFn)
	in.RegisterNamespaced(LibraryName, "round", roundFn)

	in.RegisterNamespaced(LibraryName, "rand", randFn)
	in.RegisterNamespaced(LibraryName, "randInt", randIntFn)
	in.RegisterNamespaced(LibraryName, "randSeed", randSeedFn)

	in.RegisterNamespacedConst(LibraryName, "PI", runtime.FloatVal(math.Pi))
	in.RegisterNamespacedConst(LibraryName, "E", runtime.FloatVal(math.E))
	// The int range: MAX_INT spells "none" / "unlimited" where an option
	// takes it (net's timeoutMs), MIN_INT the other end.
	in.RegisterNamespacedConst(LibraryName, "MAX_INT", runtime.IntVal(math.MaxInt64))
	in.RegisterNamespacedConst(LibraryName, "MIN_INT", runtime.IntVal(math.MinInt64))

	// Everyday (trig / hyperbolic / exp / log / combinatorics + TAU) and the
	// special functions the probability layer is built on (erf / gamma / beta
	// + regularized incomplete forms).
	installElementary(in)
	installSpecial(in)
}

func arityOne(name string, args []runtime.Value) error {
	if len(args) != 1 {
		return fmt.Errorf("%s expects 1 argument, got %d", name, len(args))
	}
	return nil
}

func arityTwo(name string, args []runtime.Value) error {
	if len(args) != 2 {
		return fmt.Errorf("%s expects 2 arguments, got %d", name, len(args))
	}
	return nil
}

// absFn returns the absolute value, preserving the operand's type.
//   - int    -> int
//   - float  -> float
func absFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.abs", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	switch v.Kind {
	case runtime.KindInt:
		if v.Int() == math.MinInt64 {
			// -MinInt64 overflows back to MinInt64 (still negative); the true
			// magnitude does not fit in a signed int64, so error rather than
			// return a wrong (negative) result.
			return runtime.Null(), fmt.Errorf("math.abs: |%d| does not fit in an int", v.Int())
		}
		if v.Int() < 0 {
			return runtime.IntVal(-v.Int()), nil
		}
		return v, nil
	case runtime.KindFloat:
		return runtime.FloatVal(math.Abs(v.Float())), nil
	}
	return runtime.Null(), fmt.Errorf("math.abs: requires int or float, got %s", v.Kind)
}

// minFn returns the lesser of two numeric values. (int,int) -> int;
// mixed or (float,float) -> float (matches the `+` promotion rule).
func minFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityTwo("math.min", args); err != nil {
		return runtime.Null(), err
	}
	return cmpPick(args[0], args[1], true, "math.min")
}

// maxFn is symmetric with minFn.
func maxFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityTwo("math.max", args); err != nil {
		return runtime.Null(), err
	}
	return cmpPick(args[0], args[1], false, "math.max")
}

// cmpPick selects a or b based on `wantSmaller`. Same numeric-promotion rule
// as the `+` operator.
func cmpPick(a, b runtime.Value, wantSmaller bool, name string) (runtime.Value, error) {
	// Same-int fast path keeps the int type.
	if a.Kind == runtime.KindInt && b.Kind == runtime.KindInt {
		if wantSmaller {
			if a.Int() <= b.Int() {
				return a, nil
			}
			return b, nil
		}
		if a.Int() >= b.Int() {
			return a, nil
		}
		return b, nil
	}
	af, aok := a.AsFloat()
	bf, bok := b.AsFloat()
	if !aok || !bok {
		return runtime.Null(), fmt.Errorf("%s: requires numeric operands, got %s and %s", name, a.Kind, b.Kind)
	}
	if wantSmaller {
		if af <= bf {
			return runtime.FloatVal(af), nil
		}
		return runtime.FloatVal(bf), nil
	}
	if af >= bf {
		return runtime.FloatVal(af), nil
	}
	return runtime.FloatVal(bf), nil
}

// sqrtFn returns the square root as a float. Errors on negative input.
func sqrtFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.sqrt", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	f, ok := v.AsFloat()
	if !ok {
		return runtime.Null(), fmt.Errorf("math.sqrt: requires int or float, got %s", v.Kind)
	}
	if f < 0 {
		return runtime.Null(), fmt.Errorf("math.sqrt: undefined for negative input %s", runtime.DisplayFloat(f))
	}
	return runtime.FloatVal(math.Sqrt(f)), nil
}

// powFn returns x**y as a float (always - avoids "is this int or float"
// ambiguity). NaN or Infinity results are rejected.
func powFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityTwo("math.pow", args); err != nil {
		return runtime.Null(), err
	}
	a, aok := args[0].AsFloat()
	b, bok := args[1].AsFloat()
	if !aok || !bok {
		return runtime.Null(), fmt.Errorf("math.pow: requires numeric operands, got %s and %s", args[0].Kind, args[1].Kind)
	}
	r := math.Pow(a, b)
	if math.IsNaN(r) || math.IsInf(r, 0) {
		return runtime.Null(), fmt.Errorf("math.pow(%s, %s): result is undefined or infinite", runtime.DisplayFloat(a), runtime.DisplayFloat(b))
	}
	return runtime.FloatVal(r), nil
}

// powIntFn returns base**exp exactly as an int, by squaring. A negative
// exponent throws "value"; a result past int64 throws "runtime" with the
// "integer overflow: ..." message `*` uses. powInt(0, 0) is 1.
func powIntFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityTwo("math.powInt", args); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindInt || args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("math.powInt: requires int operands, got %s and %s", args[0].Kind, args[1].Kind)
	}
	base, exp := args[0].Int(), args[1].Int()
	if exp < 0 {
		return runtime.Null(), runtime.KindedError("value", fmt.Sprintf("math.powInt: negative exponent %d", exp))
	}
	r, ok := powInt(base, exp)
	if !ok {
		return runtime.Null(), runtime.KindedError("runtime", fmt.Sprintf("integer overflow: math.powInt(%d, %d)", base, exp))
	}
	return runtime.IntVal(r), nil
}

// powInt computes base**exp for exp >= 0 by squaring, at most 63 rounds; ok
// is false when the result does not fit in int64.
func powInt(base, exp int64) (int64, bool) {
	r := int64(1)
	if exp == 0 {
		return r, true
	}
	for {
		if exp&1 == 1 {
			p, ok := mulInt64(r, base)
			if !ok {
				return 0, false
			}
			r = p
		}
		exp >>= 1
		if exp == 0 {
			return r, true
		}
		// Squaring past int64 with bits of exp left means the result
		// overflows too (|base| >= 2, as 0, 1 and -1 square to themselves
		// or 1).
		b, ok := mulInt64(base, base)
		if !ok {
			return 0, false
		}
		base = b
	}
}

// mulInt64 returns a*b and whether it fits in int64 (the interpreter's `*`
// check: MinInt64 * -1 has no image, and p/a != b detects the wrap).
func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if (a == math.MinInt64 && b == -1) || (b == math.MinInt64 && a == -1) {
		return 0, false
	}
	p := a * b
	if p/a != b {
		return 0, false
	}
	return p, true
}

// floatToInt converts an integral float to int64, rejecting the values int64
// cannot hold: NaN, +/-Inf, and magnitudes at or beyond 2^63. Keeps math's
// strict stance - a mathematically-undefined result errors rather than yielding
// the platform-defined garbage a bare int64(f) conversion produces. fn names
// the caller for the error text.
func floatToInt(fn string, f float64) (runtime.Value, error) {
	if math.IsNaN(f) {
		return runtime.Null(), fmt.Errorf("%s: result is not a number", fn)
	}
	if math.IsInf(f, 0) || f >= 9223372036854775808.0 || f < -9223372036854775808.0 {
		return runtime.Null(), fmt.Errorf("%s: result %g does not fit in an int", fn, f)
	}
	return runtime.IntVal(int64(f)), nil
}

// floorFn rounds toward negative infinity. Accepts int (identity) or float
// (returns int).
func floorFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.floor", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	if v.Kind == runtime.KindInt {
		return v, nil
	}
	if v.Kind != runtime.KindFloat {
		return runtime.Null(), fmt.Errorf("math.floor: requires int or float, got %s", v.Kind)
	}
	return floatToInt("math.floor", math.Floor(v.Float()))
}

// ceilFn rounds toward positive infinity. Accepts int (identity) or float
// (returns int).
func ceilFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.ceil", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	if v.Kind == runtime.KindInt {
		return v, nil
	}
	if v.Kind != runtime.KindFloat {
		return runtime.Null(), fmt.Errorf("math.ceil: requires int or float, got %s", v.Kind)
	}
	return floatToInt("math.ceil", math.Ceil(v.Float()))
}

// roundFn rounds half-away-from-zero (Go's math.Round). Accepts int
// (identity) or float (returns int).
func roundFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.round", args); err != nil {
		return runtime.Null(), err
	}
	v := args[0]
	if v.Kind == runtime.KindInt {
		return v, nil
	}
	if v.Kind != runtime.KindFloat {
		return runtime.Null(), fmt.Errorf("math.round: requires int or float, got %s", v.Kind)
	}
	return floatToInt("math.round", math.Round(v.Float()))
}

// Non-crypto pseudo-random helpers. Shared seeded source; protected with a
// mutex so concurrent interpreter instances don't race even though Jennifer
// itself has no concurrency primitives. The default source is seeded from
// OS entropy at startup so every process gets a distinct stream; randSeed()
// is the deterministic opt-in for reproducible runs.
var (
	randMu  sync.Mutex
	randSrc = mathrand.New(mathrand.NewSource(entropySeed()))
)

// entropySeed returns a startup seed for the shared source: 8 bytes from
// the OS CSPRNG, falling back to the wall clock if that read fails. The
// stream itself stays math/rand (seedable, non-crypto - documented); only
// the default seed is entropy so fresh processes don't repeat each other.
func entropySeed() int64 {
	var b [8]byte
	if _, err := cryptorand.Read(b[:]); err == nil {
		return int64(binary.LittleEndian.Uint64(b[:]))
	}
	return time.Now().UnixNano()
}

// randFn returns a float in [0, 1).
func randFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 0 {
		return runtime.Null(), fmt.Errorf("math.rand expects 0 arguments, got %d", len(args))
	}
	randMu.Lock()
	defer randMu.Unlock()
	return runtime.FloatVal(randSrc.Float64()), nil
}

// randIntFn returns an int in [lo, hi] inclusive. Requires lo <= hi.
func randIntFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityTwo("math.randInt", args); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindInt || args[1].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("math.randInt: requires int operands, got %s and %s", args[0].Kind, args[1].Kind)
	}
	lo, hi := args[0].Int(), args[1].Int()
	if lo > hi {
		return runtime.Null(), fmt.Errorf("math.randInt(%d, %d): lo must be <= hi", lo, hi)
	}
	randMu.Lock()
	defer randMu.Unlock()
	// Int63n needs span > 0; we add 1 because the range is inclusive.
	span := hi - lo + 1
	if span > 0 {
		return runtime.IntVal(lo + randSrc.Int63n(span)), nil
	}
	// span overflowed int64 (the range is wider than 2^63, e.g.
	// randInt(0, MaxInt64)). Draw a full-width value and fold it into
	// [lo, hi]. uspan is the true span mod 2^64; 0 means the whole int64 range.
	uspan := uint64(hi) - uint64(lo) + 1
	if uspan == 0 {
		return runtime.IntVal(int64(randSrc.Uint64())), nil
	}
	// Rejection-sample to avoid modulo bias: a raw `Uint64() % uspan` would
	// over-weight the lowest 2^64 mod uspan values. Discard draws in the short
	// top interval so every residue is equally likely.
	limit := (0xFFFFFFFFFFFFFFFF/uspan)*uspan - 1
	u := randSrc.Uint64()
	for u > limit {
		u = randSrc.Uint64()
	}
	return runtime.IntVal(lo + int64(u%uspan)), nil
}

// randSeedFn sets the deterministic seed.
func randSeedFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if err := arityOne("math.randSeed", args); err != nil {
		return runtime.Null(), err
	}
	if args[0].Kind != runtime.KindInt {
		return runtime.Null(), fmt.Errorf("math.randSeed: requires int operand, got %s", args[0].Kind)
	}
	randMu.Lock()
	defer randMu.Unlock()
	randSrc = mathrand.New(mathrand.NewSource(args[0].Int()))
	return runtime.Null(), nil
}

// SharedFloat64 returns a uniformly-distributed float64 in [0, 1) from the
// shared `math.rand` source (respecting `math.randSeed`). Exposed so sibling
// libraries (the `stats` distribution samplers) draw from the same stream as
// `math.rand`. Goroutine-safe via the same mutex.
func SharedFloat64() float64 {
	randMu.Lock()
	defer randMu.Unlock()
	return randSrc.Float64()
}

// SharedIntN returns a uniformly-distributed int64 in [0, n) using the
// shared random source. n must be positive. Exposed so sibling
// libraries (e.g. lists.shuffle) can draw from the same `math.randSeed`
// stream as `math.rand` / `math.randInt`. Goroutine-safe via the same
// mutex as the random functions.
//
// Library-implementation detail: a user program does NOT need
// `use math;` for the function to work - the dependency is at the Go
// level, not the Jennifer level.
func SharedIntN(n int64) int64 {
	randMu.Lock()
	defer randMu.Unlock()
	return randSrc.Int63n(n)
}
