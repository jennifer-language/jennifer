// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package types

import "fmt"

// Arity is how many arguments a function or a `func(...)` signature takes: N
// parameters, the last one optional (`opts? as T`, M32.13) or variadic (`...xs
// as list of T`, M33.2), never both.
type Arity struct {
	N        int
	Optional bool
	Variadic bool
}

// Takes reports whether a call of n arguments fits. A spread call (`f(...$xs)`)
// passes the variadic parameter's list itself as the last argument, so it has
// exactly one argument per parameter.
func (a Arity) Takes(n int, spread bool) bool {
	switch {
	case spread:
		return a.Variadic && n == a.N
	case a.Variadic:
		return n >= a.N-1
	}
	return n == a.N || (a.Optional && n == a.N-1)
}

// Text is the accepted count as an arity message states it: "2", "1 or 2",
// "at least 1".
func (a Arity) Text() string {
	switch {
	case a.Variadic:
		return fmt.Sprintf("at least %d", a.N-1)
	case a.Optional:
		return fmt.Sprintf("%d or %d", a.N-1, a.N)
	}
	return fmt.Sprint(a.N)
}

// Fault words a call Takes refuses. what names the callee (`function "f"`),
// unit is "argument(s)" or "parameter(s)".
func (a Arity) Fault(what, unit string, n int, spread bool) string {
	switch {
	case spread && !a.Variadic:
		return what + " has no variadic parameter to spread a list into"
	case spread:
		return fmt.Sprintf("%s takes the spread list as argument %d, got it as argument %d", what, a.N, n)
	}
	return fmt.Sprintf("%s takes %s %s, got %d", what, a.Text(), unit, n)
}

// fits reports whether a function of arity a can be called through a signature
// of arity s, whatever call s allows: an optional or variadic slot needs a
// function that has it; a fixed count needs only a function that takes it.
func (a Arity) fits(s Arity) bool {
	if s.Optional || s.Variadic {
		return a == s
	}
	return a.Takes(s.N, false)
}

// Arity is the signature's.
func (s *FuncSig) Arity() Arity {
	return Arity{N: len(s.Params), Optional: s.Optional, Variadic: s.Variadic}
}

// ArgType is the type argument k (0-based) must have: a parameter's, the
// element type for one a variadic parameter collects. k must be one the arity
// takes.
func (s *FuncSig) ArgType(k int, spread bool) Type {
	return ArgType(s.Arity(), k, spread, func(p int) Type { return s.Params[p] })
}

// ArgType is FuncSig.ArgType over any parameter list.
func ArgType(a Arity, k int, spread bool, param func(int) Type) Type {
	if !a.Variadic || spread || k < a.N-1 {
		return param(k)
	}
	return *param(a.N - 1).Element
}

// SigFits reports whether a function of arity a with these parameters can be
// called through sig: accepts compares each of its parameter types with the
// signature's.
func SigFits(a Arity, param func(int) Type, sig *FuncSig, accepts func(param, slot Type) bool) bool {
	s := sig.Arity()
	if !a.fits(s) {
		return false
	}
	for k := range sig.Params {
		if !accepts(ArgType(a, k, s.Variadic, param), sig.Params[k]) {
			return false
		}
	}
	return true
}
