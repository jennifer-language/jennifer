// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package runtime is the value layer below the evaluator: Value, its kinds,
// constructors, equality, deep copy and display; the error types a builtin
// returns (RuntimeError, ErrorSignal, ExitSignal, RaiseError, KindedError,
// ClassifyError); task, channel and waker state; the allocation budget; and
// the builtin calling convention (Builtin, BuiltinCtx).
//
// The libraries in internal/lib import this package, not the evaluator. What a
// builtin needs from the engine goes through two interfaces the evaluator
// (internal/interpreter) implements: Registry, which a library's Install
// registers on, and Host, which BuiltinCtx carries for the callbacks (Invoke,
// CallByName, CallHost, plugin loading, the allocation budget). Value
// operations are concrete calls; only those callbacks are dynamic.
package runtime
