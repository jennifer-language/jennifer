// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// lsp_typeuse.go tells the uses of a type name from the other names spelled
// like it. A struct may share its name with a function, a constant, a field,
// a parameter, a module prefix and an enum's variant.

// namePos is where a name stands.
type namePos struct {
	file      string
	line, col int
}

// nameUses is what the parse says about the plain names of a unit.
type nameUses struct {
	// values are the names that are no type: calls, function values,
	// constants, and the names an enum declares its variants with.
	values map[namePos]bool
	// arms are the variant patterns of the `match` arms, with the type of the
	// subject (TypeInvalid when it is not known).
	arms map[namePos]types.Type
}

// names returns the unit's name uses, collected on first use.
func (an *lspAnalysis) names() *nameUses {
	if an.uses != nil {
		return an.uses
	}
	u := &nameUses{values: map[namePos]bool{}, arms: map[namePos]types.Type{}}
	at := func(n parser.Node) namePos {
		l, c := n.Start()
		return namePos{n.Filename(), l, c}
	}
	for _, ed := range an.prog.Enums {
		for _, v := range ed.Variants {
			u.values[namePos{ed.Filename(), v.Line, v.Col}] = true
		}
	}
	parser.Inspect(an.prog, func(n parser.Node) bool {
		switch x := n.(type) {
		case *parser.CallExpr, *parser.ConstRefExpr:
			u.values[at(x)] = true
		case *parser.MatchStmt:
			var subject types.Type
			for _, arm := range x.Arms {
				if arm.Variant == "" || len(arm.Values) == 0 {
					continue
				}
				if subject.Kind == types.TypeInvalid {
					p := at(x.Subject)
					subject, _ = an.index().TypeAt(x.Subject, p.file, p.line, p.col)
				}
				u.arms[at(arm.Values[0])] = subject
			}
		}
		return true
	})
	an.uses = u
	return u
}

// armOf reports whether the name t after a `when` may be the variant of the
// enum name in namespace ns: false when the subject is known to be of another
// type.
func (an *lspAnalysis) armOf(t lexer.Token, ns, name string) bool {
	subject, ok := an.names().arms[namePos{t.File, t.Line, t.Col}]
	if !ok || subject.Kind == types.TypeInvalid {
		return true
	}
	want, ok := an.index().Norm(types.Type{Kind: types.TypeStruct, StructNS: ns, StructName: name})
	return !ok || subject.Equal(want)
}

// typeUse reports whether the identifier toks[k] is written as a type: in a
// declaration's type, a type argument, a struct literal, `def struct NAME`,
// or, for an enum, before `.Variant`.
func (u *nameUses) typeUse(toks []lexer.Token, k int, enum bool) bool {
	at := func(k int) lexer.TokenType {
		if k >= 0 && k < len(toks) {
			return toks[k].Type
		}
		return lexer.TOKEN_EOF
	}
	switch at(k + 1) {
	case lexer.TOKEN_DOT: // `Enum.Variant`, else a module's or a library's prefix
		return enum && at(k-1) != lexer.TOKEN_DOT
	case lexer.TOKEN_AS, lexer.TOKEN_QUESTION, lexer.TOKEN_COLON, lexer.TOKEN_LPAREN: // a field, a parameter, a function
		return false
	}
	switch at(k - 1) {
	case lexer.TOKEN_DOT, lexer.TOKEN_DEFINE, lexer.TOKEN_CONST, lexer.TOKEN_FUNC, lexer.TOKEN_USE, lexer.TOKEN_WHEN:
		return false
	case lexer.TOKEN_AS:
		if at(k-2) == lexer.TOKEN_STRING || at(k-3) == lexer.TOKEN_USE {
			return false // the prefix of an `import` or a `use`
		}
	case lexer.TOKEN_LPAREN:
		if at(k-2) == lexer.TOKEN_CATCH || at(k-3) == lexer.TOKEN_WHEN {
			return false // a catch variable, a pattern's binder
		}
	}
	t := toks[k]
	return !u.values[namePos{t.File, t.Line, t.Col}]
}
