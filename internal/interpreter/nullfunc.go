// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"strconv"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// An optional callback (M32.35): a func type's zero value is the null func,
// and `null` may be written where a func-typed value is bound - a field
// default `init null`, a literal `cb: null`, an assignment, a `def` and an
// argument to a `func(...)` parameter. No other type takes null.

// nullToFunc returns the null func for a null bound to a func type t, else v
// unchanged, so the binding's type check sees a func value.
func nullToFunc(v runtime.Value, t types.Type) runtime.Value {
	if v.Kind == runtime.KindNull && t.Kind == types.TypeFunc {
		return runtime.FuncVal(nil)
	}
	return v
}

// nullCallMessage is the error of a call through the null func callee.
func nullCallMessage(callee parser.Expr) string {
	if name := funcExprName(callee); name != "" {
		return "`" + name + "` is null: no function was assigned"
	}
	return "the called `func` value is null: no function was assigned"
}

// funcExprName names the func a call goes through for the null-call error: the
// variable (`$f`), field (`$x.cb`) or element (`$fs[0]`, `$m["a"]`,
// `$ts[$i].cb`) it was read from, else "" for any other expression. An index
// that is neither a literal nor a variable is written `[...]`.
func funcExprName(e parser.Expr) string {
	switch ex := e.(type) {
	case *parser.VarExpr:
		return "$" + ex.Name
	case *parser.FieldAccessExpr:
		if t := funcExprName(ex.Target); t != "" {
			return t + "." + ex.Field
		}
		return ex.Field
	case *parser.IndexExpr:
		t := funcExprName(ex.Target)
		if t == "" {
			return ""
		}
		switch ix := ex.Index.(type) {
		case *parser.IntLit:
			return t + "[" + strconv.FormatInt(ix.Value, 10) + "]"
		case *parser.StringLit:
			return t + "[" + strconv.Quote(ix.Value) + "]"
		case *parser.VarExpr:
			return t + "[$" + ix.Name + "]"
		}
		return t + "[...]"
	}
	return ""
}
