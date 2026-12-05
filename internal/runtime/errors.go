// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import "fmt"

// RuntimeError is a positioned runtime error raised by the evaluator or a
// builtin. A `try` block turns it into the canonical `Error` struct.
type RuntimeError struct {
	Msg  string
	File string
	Line int
	Col  int
	// Kind is the symbolic tag surfaced when the error is caught by an
	// `try { ... } catch (err) { ... }` block: it becomes
	// `$err.kind`. Empty means "no specific kind"; the wrapper defaults
	// to `"runtime"`. New runtime-error sites should set this to a
	// short snake_case tag (`"out_of_bounds"`, `"type_mismatch"`,
	// ...) so user code can dispatch on it. Existing sites that don't
	// set it keep working - they just appear as kind `"runtime"` to
	// catch blocks.
	Kind string
}

func (e *RuntimeError) Error() string {
	if e.Line == 0 && e.Col == 0 {
		return "runtime error: " + e.Msg
	}
	if e.File != "" {
		return fmt.Sprintf("runtime error at %s:%d:%d: %s", e.File, e.Line, e.Col, e.Msg)
	}
	return fmt.Sprintf("runtime error at %d:%d: %s", e.Line, e.Col, e.Msg)
}

// RuntimeError returns true if err is an interpreter runtime error.
func IsRuntimeError(err error) bool {
	_, ok := err.(*RuntimeError)
	return ok
}

// ExitSignal is the sentinel error returned by an `exit;` /
// `exit EXPR;` statement. It bubbles out of every frame to Run /
// EvalInteractive; the CLI catches it and translates Code into the
// process exit status. Distinct from RuntimeError so the CLI can tell
// "user asked to terminate cleanly" apart from "interpreter found a
// bug."
type ExitSignal struct {
	Code int
}

func (e *ExitSignal) Error() string {
	return fmt.Sprintf("program requested exit with code %d", e.Code)
}

// ErrorSignal is the sentinel error returned by a `throw EXPR;`
// statement, and also produced when a runtime error reaches a `try`
// block (so user code can catch both kinds uniformly). It carries the
// thrown Value - any kind, but the convention is an `Error` struct
// matching the canonicalErrorStructDef shape. Position info captures
// where the `throw` (or originating runtime error) fired. Distinct
// from ExitSignal (uncatchable, program-level escape) and from
// RuntimeError (which wraps INTO an ErrorSignal when it enters a try
// block, not the other way around).
type ErrorSignal struct {
	Value Value
	File  string
	Line  int
	Col   int
}

func (e *ErrorSignal) Error() string {
	if e.File != "" {
		return fmt.Sprintf("uncaught error at %s:%d:%d: %s", e.File, e.Line, e.Col, e.Value.Display())
	}
	if e.Line != 0 {
		return fmt.Sprintf("uncaught error at %d:%d: %s", e.Line, e.Col, e.Value.Display())
	}
	return "uncaught error: " + e.Value.Display()
}

// Position implements the positioned-error interface used by the CLI.
func (e *ErrorSignal) Position() (file string, line, col int) {
	return e.File, e.Line, e.Col
}

// ErrorStructName is the conventional struct used by the
// runtime to wrap runtime errors for catch blocks, and is the
// recommended shape for user-thrown errors. Auto-hoisted by Run and
// EvalInteractive so user code can rely on it without a `def struct`.
const ErrorStructName = "Error"

// ClassifyError extracts the (kind, message, file, line, col) tuple
// from any interpreter error. Exported so libraries that intercept
// errors at the Go level (`testing`) can populate their
// Jennifer-visible result structs without duplicating the
// classification logic.
//
// The `kind` values are the same strings surfaced to Jennifer via
// `try`/`catch`:
//
//   - `"runtime"` (or the RuntimeError's own Kind if set) - the
//     built-in class of positioned interpreter errors
//     (out-of-bounds, missing key, type mismatch, ...).
//   - `"error"` - a user `throw`; if the thrown value was an
//     `Error` struct, its fields override this tuple.
//   - `"exit"` - an `ExitSignal`; `message` is
//     "exit code N".
//   - `"unknown"` - anything else (e.g. a boundary error from a
//     Go-side library that doesn't go through *RuntimeError).
//
// Positions are zero when the underlying error didn't carry them
// (or is a non-Jennifer error).
// errorShaped reports the kind and message of a struct value with string
// `kind` and `message` fields.
func errorShaped(v Value) (kind, message string, ok bool) {
	if v.Kind != KindStruct {
		return "", "", false
	}
	var hasKind, hasMessage bool
	for _, fld := range v.Fields() {
		switch fld.Name {
		case "kind":
			if fld.Value.Kind == KindString {
				kind, hasKind = fld.Value.Str(), true
			}
		case "message":
			if fld.Value.Kind == KindString {
				message, hasMessage = fld.Value.Str(), true
			}
		}
	}
	return kind, message, hasKind && hasMessage
}

func ClassifyError(err error) (kind, message, file string, line, col int) {
	if err == nil {
		return "", "", "", 0, 0
	}
	if re, ok := err.(*RuntimeError); ok {
		k := re.Kind
		if k == "" {
			k = "runtime"
		}
		return k, re.Msg, re.File, re.Line, re.Col
	}
	if es, ok := err.(*ErrorSignal); ok {
		// If the thrown value is an Error struct, prefer its fields
		// (matches how try/catch presents them).
		if es.Value.Kind == KindStruct && es.Value.StructName() == ErrorStructName {
			var k, m, f string
			var ln, cl int
			for _, fld := range es.Value.Fields() {
				switch fld.Name {
				case "kind":
					if fld.Value.Kind == KindString {
						k = fld.Value.Str()
					}
				case "message":
					if fld.Value.Kind == KindString {
						m = fld.Value.Str()
					}
				case "file":
					if fld.Value.Kind == KindString {
						f = fld.Value.Str()
					}
				case "line":
					if fld.Value.Kind == KindInt {
						ln = int(fld.Value.Int())
					}
				case "col":
					if fld.Value.Kind == KindInt {
						cl = int(fld.Value.Int())
					}
				}
			}
			if k == "" {
				k = "error"
			}
			return k, m, f, ln, cl
		}
		// An error-shaped struct of another type (a module's own error, such
		// as rest.HttpError: string `kind` and `message` fields, the shape
		// lint's L104 accepts) is classified by those fields, so
		// testing.assertThrows and the test report see the kind a catch
		// handler sees. The position is the throw's.
		if k, m, ok := errorShaped(es.Value); ok {
			return k, m, es.File, es.Line, es.Col
		}
		return "error", es.Value.Display(), es.File, es.Line, es.Col
	}
	if ex, ok := err.(*ExitSignal); ok {
		return "exit", fmt.Sprintf("exit code %d", ex.Code), "", 0, 0
	}
	return "unknown", err.Error(), "", 0, 0
}

// NewErrorValue builds the canonical `Error` struct Value
// (kind, message, file, line, col). Exported so Go-level libraries can
// construct the exact error shape Jennifer's `try`/`catch` and the testing
// runner understand, without duplicating the field layout.
func NewErrorValue(kind, message, file string, line, col int) Value {
	return StructVal(ErrorStructName, []StructField{
		{Name: "kind", Value: StringVal(kind)},
		{Name: "message", Value: StringVal(message)},
		{Name: "file", Value: StringVal(file)},
		{Name: "line", Value: IntVal(int64(line))},
		{Name: "col", Value: IntVal(int64(col))},
	})
}

// RaiseError returns a catchable *ErrorSignal wrapping a canonical `Error`
// struct. A library builtin returns this to throw a Jennifer error that
// `try`/`catch` catches and `testing.run` classifies by `kind` - the path
// testing assertions use. Pass the call-site position from BuiltinCtx so the
// error anchors at the call.
func RaiseError(kind, message, file string, line, col int) error {
	return &ErrorSignal{
		Value: NewErrorValue(kind, message, file, line, col),
		File:  file,
		Line:  line,
		Col:   col,
	}
}

// KindedError returns a catchable runtime error of the given kind (`$e.kind` in
// a catch) for a builtin to return. Unlike RaiseError it takes no position: the
// call site fills it in, as for any error a builtin returns, so a helper with no
// BuiltinCtx at hand (a handle lookup) can still classify its error.
func KindedError(kind, message string) error {
	return &RuntimeError{Kind: kind, Msg: message}
}

// RuntimeErrorValue converts a *RuntimeError into the conventional
// `Error` struct Value so it can be bound to a catch variable. Kind
// falls back to `"runtime"` when the originating site didn't set one.
func RuntimeErrorValue(e *RuntimeError) Value {
	kind := e.Kind
	if kind == "" {
		kind = "runtime"
	}
	return StructVal(ErrorStructName, []StructField{
		{Name: "kind", Value: StringVal(kind)},
		{Name: "message", Value: StringVal(e.Msg)},
		{Name: "file", Value: StringVal(e.File)},
		{Name: "line", Value: IntVal(int64(e.Line))},
		{Name: "col", Value: IntVal(int64(e.Col))},
	})
}

// Position implements the positioned-error interface used by the CLI.
func (e *RuntimeError) Position() (file string, line, col int) {
	return e.File, e.Line, e.Col
}

// MatchPayloadNS tags the struct value a `match` arm binds for a variant payload
// (`when Circle(c)` -> `$c`). It is deliberately not a valid namespace / module
// stem, so the snapshot carries an identity no declared type can match: without
// this, a payload whose variant name equals its own enum (or an in-scope struct)
// would satisfy an `as ThatType` binding and let a struct value leak into an
// enum-typed slot - a soundness hole that silently breaks exhaustiveness.
const MatchPayloadNS = "\x00payload"
