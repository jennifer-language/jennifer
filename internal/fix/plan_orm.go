// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"strings"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// planColumnSetter folds a deprecated orm setter (M32.28) into the options of
// the `orm.column` call it decorates: `p.notNull(p.column(s, n, k))` becomes
// `p.column(s, n, k, p.ColumnOptions{notNull: true})`, and a call that already
// passes a `p.ColumnOptions{...}` literal gains the field. The setter's
// argument must be that call itself: a schema held in a variable or built by
// another function names no column fix can find, so it is listed.
// `withDefault(x, v)` sets `hasDefault: true, default: v`; v keeps running
// after the column's own arguments, and `orm.column` runs no code of the
// program's, so the order of the calls the program sees is the same.
func planColumnSetter(c *planCtx) ([]Edit, error) {
	call := c.site.Call
	name := call.Callee
	inner, ok := call.Args[0].(*parser.QualifiedCallExpr)
	if !ok || inner.Prefix != c.p || inner.Callee != "column" || (len(inner.Args) != 3 && len(inner.Args) != 4) {
		return nil, unplaceable("the schema is not an `%s.column(s, name, kind[, opts])` call; give that column's `%s.column` call the option by hand", c.p, c.p)
	}
	fields := []string{name + ": true"}
	names := []string{name}
	oa, ob, err := c.src.span(call)
	if err != nil {
		return nil, err
	}
	ia, ib, err := c.src.span(inner)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(c.src.Text[oa:], c.p+"."+name) {
		return nil, unplaceable("the call is not written `%s.%s` at its position", c.p, name)
	}
	if err := c.noComment(oa, ia); err != nil {
		return nil, err
	}
	if name == "withDefault" {
		va, vb, err := c.src.span(call.Args[1])
		if err != nil {
			return nil, err
		}
		if err := c.noComment(ib, va); err != nil {
			return nil, err
		}
		if err := c.noComment(vb, ob); err != nil {
			return nil, err
		}
		fields = []string{"hasDefault: true", "default: " + c.src.Text[va:vb]}
		names = []string{"hasDefault", "default"}
	} else if err := c.noComment(ib, ob); err != nil {
		return nil, err
	}
	edits := []Edit{{oa, ia, ""}, {ib, ob, ""}}
	if len(inner.Args) == 3 {
		_, at, err := c.src.span(inner.Args[2])
		if err != nil {
			return nil, err
		}
		return append(edits, Edit{at, at, ", " + c.p + ".ColumnOptions{" + strings.Join(fields, ", ") + "}"}), nil
	}
	lit, ok := inner.Args[3].(*parser.StructLit)
	if !ok || lit.NS != c.p || lit.Name != "ColumnOptions" || lit.Enum != "" || lit.Bare {
		return nil, unplaceable("the column's options are not a `%s.ColumnOptions{...}` literal; set `%s` on them by hand", c.p, names[0])
	}
	for _, f := range lit.Fields {
		for _, n := range names {
			if f.Name == n {
				return nil, unplaceable("the column's options literal already sets `%s`, which `%s.%s` overrides", n, c.p, name)
			}
		}
	}
	add := strings.Join(fields, ", ")
	if n := len(lit.Fields); n > 0 {
		_, at, err := c.src.span(lit.Fields[n-1].Expr)
		if err != nil {
			return nil, err
		}
		return append(edits, Edit{at, at, ", " + add}), nil
	}
	la, lb, err := c.src.span(lit)
	if err != nil {
		return nil, err
	}
	brace := strings.IndexByte(c.src.Text[la:lb], '{')
	if brace < 0 {
		return nil, unplaceable("the options literal has no `{` where the parser put it")
	}
	at := la + brace + 1
	return append(edits, Edit{at, at, add}), nil
}

// planOrmCount turns the deprecated `p.count(q, alias)` into
// `p.aggregate(q, "COUNT", "*", alias)`.
func planOrmCount(c *planCtx) ([]Edit, error) {
	e, err := c.calleeEdit("aggregate")
	if err != nil {
		return nil, err
	}
	a, _, err := c.src.span(c.site.Call.Args[1])
	if err != nil {
		return nil, err
	}
	return []Edit{e, {a, a, `"COUNT", "*", `}}, nil
}
