// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package testinglib

import (
	"fmt"
	"strings"

	"jennifer-lang.dev/jennifer/internal/runtime"
)

// The assertion vocabulary. Each reduces to Value.Equal / Kind dispatch at the
// Go level (native speed - no per-call interpreter overhead) and, on failure,
// throws the canonical Error{kind: "assertion"} via runtime.RaiseError,
// anchored at the assertion's call site (from BuiltinCtx). testing.run catches
// and classifies it exactly like a user `throw Error{kind: "assertion", ...}`.

// assertFail builds the assertion-failure error at the call site.
func assertFail(ctx runtime.BuiltinCtx, msg string) error {
	return runtime.RaiseError("assertion", msg, ctx.File, ctx.Line, ctx.Col)
}

// assertEqualFn: deep structural equality via Value.Equal.
func assertEqualFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("testing.assertEqual expects 2 arguments (actual, expected), got %d", len(args))
	}
	if !args[0].Equal(args[1]) {
		a, b := args[0].Display(), args[1].Display()
		if a == b {
			// 1 vs "1": the displays alone would read `1 != 1`.
			a += " (" + args[0].Kind.String() + ")"
			b += " (" + args[1].Kind.String() + ")"
		}
		return runtime.Null(), assertFail(ctx, fmt.Sprintf("assertEqual: %s != %s", a, b))
	}
	return runtime.Null(), nil
}

// assertNotEqualFn: the negation.
func assertNotEqualFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("testing.assertNotEqual expects 2 arguments (actual, expected), got %d", len(args))
	}
	if args[0].Equal(args[1]) {
		return runtime.Null(), assertFail(ctx,
			fmt.Sprintf("assertNotEqual: both are %s", args[0].Display()))
	}
	return runtime.Null(), nil
}

// assertTrueFn requires a bool and throws on false.
func assertTrueFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	b, err := boolArg("testing.assertTrue", args)
	if err != nil {
		return runtime.Null(), err
	}
	if !b {
		return runtime.Null(), assertFail(ctx, "assertTrue: condition is false")
	}
	return runtime.Null(), nil
}

// assertFalseFn requires a bool and throws on true.
func assertFalseFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	b, err := boolArg("testing.assertFalse", args)
	if err != nil {
		return runtime.Null(), err
	}
	if b {
		return runtime.Null(), assertFail(ctx, "assertFalse: condition is true")
	}
	return runtime.Null(), nil
}

// boolArg enforces the single-bool-argument shape of assertTrue / assertFalse.
// A non-bool is a usage error (a runtime type mismatch), not an assertion
// failure.
func boolArg(fnName string, args []Value) (bool, error) {
	if len(args) != 1 {
		return false, fmt.Errorf("%s expects 1 argument (condition), got %d", fnName, len(args))
	}
	if args[0].Kind != runtime.KindBool {
		return false, fmt.Errorf("%s: condition must be bool, got %s", fnName, args[0].Kind)
	}
	return args[0].Bool(), nil
}

// assertContainsFn dispatches on the haystack's kind: substring for a string,
// element membership (Value.Equal) for a list, key membership for a map.
func assertContainsFn(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("testing.assertContains expects 2 arguments (haystack, needle), got %d", len(args))
	}
	haystack, needle := args[0], args[1]
	switch haystack.Kind {
	case runtime.KindString:
		if needle.Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("testing.assertContains: needle for a string must be string, got %s", needle.Kind)
		}
		if !strings.Contains(haystack.Str(), needle.Str()) {
			return runtime.Null(), assertFail(ctx,
				fmt.Sprintf("assertContains: %q does not contain %q", haystack.Str(), needle.Str()))
		}
	case runtime.KindList:
		for _, el := range haystack.List() {
			if el.Equal(needle) {
				return runtime.Null(), nil
			}
		}
		return runtime.Null(), assertFail(ctx,
			fmt.Sprintf("assertContains: list does not contain %s", needle.Display()))
	case runtime.KindMap:
		for _, e := range haystack.Map() {
			if e.Key.Equal(needle) {
				return runtime.Null(), nil
			}
		}
		return runtime.Null(), assertFail(ctx,
			fmt.Sprintf("assertContains: map has no key %s", needle.Display()))
	default:
		return runtime.Null(), fmt.Errorf("testing.assertContains: haystack must be string, list, or map, got %s", haystack.Kind)
	}
	return runtime.Null(), nil
}

// checkDispatch raises a usage error (not an assertion pass) when name is not
// a defined method or args don't fit its parameters, so a misspelt name or a
// wrong argument list can't read as "the function threw".
func checkDispatch(ctx runtime.BuiltinCtx, fnName, name string, args []Value) error {
	params, optional, ok := ctx.MethodParams(name)
	if !ok {
		return fmt.Errorf("%s: function %q is not defined", fnName, name)
	}
	if len(args) != len(params) && !(optional && len(args) == len(params)-1) {
		want := fmt.Sprint(len(params))
		if optional {
			want = fmt.Sprintf("%d or %d", len(params)-1, len(params))
		}
		return fmt.Errorf("%s: function %q takes %s parameter(s), got %d", fnName, name, want, len(args))
	}
	for i, p := range params[:len(args)] {
		if !args[i].MatchesDeclared(p) {
			return fmt.Errorf("%s: argument %d to %q must be %s, got %s", fnName, i+1, name, p, args[i].Kind)
		}
	}
	return nil
}

// makeAssertThrowsFn calls the named zero-arg method and asserts it throws an
// Error whose `kind` matches. It dispatches through the caller's context, so
// recursion keeps the caller's call depth (a catchable depth error, not a Go
// stack overflow).
func makeAssertThrowsFn(_ runtime.Registry) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
		if len(args) != 2 {
			return runtime.Null(), fmt.Errorf("testing.assertThrows expects 2 arguments (name, kind), got %d", len(args))
		}
		name, err := takeStringArg("testing.assertThrows", args, 0, "name")
		if err != nil {
			return runtime.Null(), err
		}
		wantKind, err := takeStringArg("testing.assertThrows", args, 1, "kind")
		if err != nil {
			return runtime.Null(), err
		}
		if err := checkDispatch(ctx, "testing.assertThrows", name, nil); err != nil {
			return runtime.Null(), err
		}
		_, callErr := ctx.CallByName(name)
		if callErr == nil {
			return runtime.Null(), assertFail(ctx,
				fmt.Sprintf("assertThrows: %q did not throw", name))
		}
		gotKind, _, _, _, _ := runtime.ClassifyError(callErr)
		if gotKind != wantKind {
			return runtime.Null(), assertFail(ctx,
				fmt.Sprintf("assertThrows: %q threw kind %q, expected %q", name, gotKind, wantKind))
		}
		return runtime.Null(), nil
	}
}

// makeAssertThrowsWithFn is assertThrows for a method that takes arguments: it
// binds the list's elements to the method's parameters (the runWith path) and asserts the call throws an Error whose `kind` matches. It
// removes the per-case zero-arg wrapper method that assertThrows otherwise
// forces - one named helper plus an argument list covers every case.
func makeAssertThrowsWithFn(_ runtime.Registry, fnName string) runtime.Builtin {
	return func(ctx runtime.BuiltinCtx, args []Value) (Value, error) {
		if len(args) != 3 {
			return runtime.Null(), fmt.Errorf("testing.%s expects 3 arguments (name, args, kind), got %d", fnName, len(args))
		}
		name, err := takeStringArg("testing."+fnName, args, 0, "name")
		if err != nil {
			return runtime.Null(), err
		}
		if args[1].Kind != runtime.KindList {
			return runtime.Null(), fmt.Errorf("testing.%s: args must be a list, got %s", fnName, args[1].Kind)
		}
		callArgs := args[1].List()
		wantKind, err := takeStringArg("testing."+fnName, args, 2, "kind")
		if err != nil {
			return runtime.Null(), err
		}
		if err := checkDispatch(ctx, "testing."+fnName, name, callArgs); err != nil {
			return runtime.Null(), err
		}
		_, callErr := ctx.CallByName(name, callArgs...)
		if callErr == nil {
			return runtime.Null(), assertFail(ctx,
				fmt.Sprintf("%s: %q did not throw", fnName, name))
		}
		gotKind, _, _, _, _ := runtime.ClassifyError(callErr)
		if gotKind != wantKind {
			return runtime.Null(), assertFail(ctx,
				fmt.Sprintf("%s: %q threw kind %q, expected %q", fnName, name, gotKind, wantKind))
		}
		return runtime.Null(), nil
	}
}
