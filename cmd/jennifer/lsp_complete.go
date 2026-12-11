// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// lsp_complete.go answers textDocument/completion. What is offered depends
// on the text left of the cursor: `$` and a partial name offers the
// variables in scope; `X.` the members of a library, module or enum X, or
// the fields of the struct an expression `$x.a.` has; a partial name the
// keywords, functions, types, constants and namespaces.

// Completion item kinds.
const (
	ciFunction   = 3
	ciField      = 5
	ciVariable   = 6
	ciModule     = 9
	ciEnum       = 13
	ciKeyword    = 14
	ciEnumMember = 20
	ciConstant   = 21
	ciStruct     = 22
)

type lspCompletionItem struct {
	Label         string         `json:"label"`
	Kind          int            `json:"kind"`
	Detail        string         `json:"detail,omitempty"`
	Documentation map[string]any `json:"documentation,omitempty"`
	TextEdit      *lspTextEdit   `json:"textEdit,omitempty"`
	FilterText    string         `json:"filterText,omitempty"`
	SortText      string         `json:"sortText,omitempty"`
}

func (s *lspServer) completion(params json.RawMessage) (any, *rpcError) {
	var p docParams
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	an := s.analysis(d)
	ix := s.index(d)
	line, col := ix.fromLSP(p.Position)
	runes := []rune(ix.lineText(line))
	if col-1 > len(runes) {
		col = len(runes) + 1
	}
	left := string(runes[:col-1])
	if inCommentOrString(an.run.raw, line, col) {
		return []lspCompletionItem{}, nil
	}
	// The partial word before the cursor.
	w := len(left)
	for w > 0 && isWordByte(left[w-1]) {
		w--
	}
	word := left[w:]
	wordCol := col - utf8.RuneCountInString(word)
	edit := func(text string, fromCol int) *lspTextEdit {
		return &lspTextEdit{Range: ix.rangeOf(line, fromCol, line, col), NewText: text}
	}
	items := []lspCompletionItem{}
	switch {
	case w > 0 && left[w-1] == '$':
		for _, b := range an.index().ScopeAt(an.real, line, col) {
			if b.Const || !strings.HasPrefix(b.Name, word) {
				continue
			}
			items = append(items, lspCompletionItem{
				Label: "$" + b.Name, Kind: ciVariable, Detail: typeText(b.Type),
				TextEdit: edit("$"+b.Name, wordCol-1), FilterText: "$" + b.Name,
			})
		}
	case w > 0 && left[w-1] == '.':
		chain := chainBefore(left[:w-1])
		items = s.memberItems(an, chain, word, line, col, func(text string) *lspTextEdit { return edit(text, wordCol) })
	case strings.HasSuffix(strings.TrimRight(left[:w], " \t"), "use") && isUseKeyword(left[:w]):
		for _, lib := range an.cfg.Libraries {
			if strings.HasPrefix(lib, word) {
				items = append(items, lspCompletionItem{Label: lib, Kind: ciModule, TextEdit: edit(lib, wordCol)})
			}
		}
	default:
		items = s.nameItems(an, word, line, col, func(text string) *lspTextEdit { return edit(text, wordCol) })
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Label < items[j].Label })
	return map[string]any{"isIncomplete": false, "items": items}, nil
}

func isWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// isUseKeyword reports that s ends in the keyword `use` followed by blanks.
func isUseKeyword(s string) bool {
	t := strings.TrimRight(s, " \t")
	if len(t) == len(s) || !strings.HasSuffix(t, "use") {
		return false
	}
	head := t[:len(t)-3]
	return head == "" || !isWordByte(head[len(head)-1])
}

// inCommentOrString reports a position inside a comment or a string literal
// (outside an interpolation slot).
func inCommentOrString(raw []lexer.Token, line, col int) bool {
	i := sort.Search(len(raw), func(i int) bool {
		t := raw[i]
		return t.Line > line || (t.Line == line && t.Col >= col)
	})
	if i == 0 {
		return false
	}
	t := raw[i-1]
	inside := t.EndLine > line || (t.EndLine == line && t.EndCol > col)
	switch t.Type {
	case lexer.TOKEN_COMMENT_LINE:
		return t.Line == line
	case lexer.TOKEN_COMMENT_BLOCK, lexer.TOKEN_STRING:
		return inside
	case lexer.TOKEN_STRING_INTERP:
		if !inside {
			return false
		}
		for _, p := range t.Parts {
			if !p.IsExpr || p.Line != line {
				continue
			}
			if col >= p.Col && col <= p.Col+utf8.RuneCountInString(p.Text) {
				return false
			}
		}
		return true
	}
	return false
}

// chainBefore returns the expression that ends at the end of s: names,
// `$`, `.` and balanced brackets.
func chainBefore(s string) string {
	i := len(s)
	depth := 0
	for i > 0 {
		c := s[i-1]
		switch {
		case c == ']' || c == ')':
			depth++
		case c == '[' || c == '(':
			if depth == 0 {
				return s[i:]
			}
			depth--
		case depth > 0:
		case isWordByte(c) || c == '$' || c == '.' || c >= 0x80:
		default:
			return s[i:]
		}
		i--
	}
	return s[i:]
}

// memberItems completes `chain.word`.
func (s *lspServer) memberItems(an *lspAnalysis, chain, word string, line, col int, edit func(string) *lspTextEdit) []lspCompletionItem {
	var items []lspCompletionItem
	addItem := func(label string, kind int, detail, doc string) {
		if !strings.HasPrefix(label, word) {
			return
		}
		it := lspCompletionItem{Label: label, Kind: kind, Detail: detail, TextEdit: edit(label)}
		if doc != "" {
			it.Documentation = map[string]any{"kind": "markdown", "value": doc}
		}
		items = append(items, it)
	}
	prog := an.prog
	if validIdent(chain) {
		if ed := findEnum(prog, chain); ed != nil {
			for _, v := range ed.Variants {
				addItem(v.Name, ciEnumMember, variantText(v), "")
			}
			return items
		}
		if mod := an.cfg.Modules[chain]; mod != nil {
			s.moduleItems(mod, chain, addItem)
			return items
		}
		if lib, ok := libraryOf(prog, chain); ok {
			for _, name := range libsig.Names(lib) {
				var labels []string
				for _, sig := range libsig.Lookup(lib, name) {
					l, _ := libSigLabel(chain, name, sig)
					labels = append(labels, l)
				}
				addItem(name, ciFunction, strings.Join(labels, "\n"), librarySummary(lib, name))
			}
			for key, t := range an.cfg.LibConsts {
				if l, name, ok := strings.Cut(key, "."); ok && l == lib {
					addItem(name, ciConstant, t.String(), librarySummary(lib, name))
				}
			}
			for key := range an.cfg.LibStructs {
				if l, name, ok := strings.Cut(key, "."); ok && l == lib {
					addItem(name, ciStruct, "struct", librarySummary(lib, name))
				}
			}
			return items
		}
	}
	// alias.Enum.
	if head, enum, ok := strings.Cut(chain, "."); ok && validIdent(head) && validIdent(enum) {
		if mod := an.cfg.Modules[head]; mod != nil {
			if ed := findEnum(mod, enum); ed != nil && ed.Exported {
				for _, v := range ed.Variants {
					addItem(v.Name, ciEnumMember, variantText(v), "")
				}
				return items
			}
		}
	}
	// An expression: the fields of its struct type.
	if chain == "" {
		return items
	}
	prog2, errs := parser.ParseAll(chain + ";")
	if len(errs) > 0 || prog2 == nil || len(prog2.TopLevel) != 1 {
		return items
	}
	es, ok := prog2.TopLevel[0].(*parser.ExprStmt)
	if !ok {
		return items
	}
	st, ok := an.index().TypeAt(es.Expr, an.real, line, col)
	if !ok {
		return items
	}
	for _, f := range an.index().Fields(st) {
		addItem(f.Name, ciField, f.Type.String(), "")
	}
	return items
}

// moduleItems lists a module's exports.
func (s *lspServer) moduleItems(mod *parser.Program, prefix string, collect func(string, int, string, string)) {
	for _, m := range mod.Methods {
		if m.Exported {
			collect(m.Name, ciFunction, methodSignature(prefix+".", m), s.docblock(m))
		}
	}
	for _, sd := range mod.Structs {
		if sd.Exported {
			collect(sd.Name, ciStruct, "struct", s.docblock(sd))
		}
	}
	for _, ed := range mod.Enums {
		if ed.Exported {
			collect(ed.Name, ciEnum, "enum", s.docblock(ed))
		}
	}
	for _, st := range mod.TopLevel {
		if ds, ok := st.(*parser.DefineStmt); ok && ds.Exported && ds.IsConst {
			collect(ds.VarName, ciConstant, typeText(ds.VarType), s.docblock(ds))
		}
	}
}

// nameItems completes a bare name.
func (s *lspServer) nameItems(an *lspAnalysis, word string, line, col int, edit func(string) *lspTextEdit) []lspCompletionItem {
	var items []lspCompletionItem
	seen := map[string]bool{}
	add := func(label string, kind int, detail string) {
		if seen[label] || !strings.HasPrefix(label, word) {
			return
		}
		seen[label] = true
		items = append(items, lspCompletionItem{Label: label, Kind: kind, Detail: detail, TextEdit: edit(label)})
	}
	prog := an.prog
	for _, m := range prog.Methods {
		add(m.Name, ciFunction, methodSignature("", m))
	}
	for _, sd := range prog.Structs {
		add(sd.Name, ciStruct, "struct")
	}
	for _, ed := range prog.Enums {
		add(ed.Name, ciEnum, "enum")
	}
	for _, b := range an.index().ScopeAt(an.real, line, col) {
		if b.Const {
			add(b.Name, ciConstant, typeText(b.Type))
		}
	}
	for _, im := range prog.Imports {
		add(importPrefix(im), ciModule, "use "+im.Name)
	}
	for prefix := range an.cfg.Modules {
		add(prefix, ciModule, "import")
	}
	for _, k := range lexer.Keywords() {
		add(k, ciKeyword, "")
	}
	return items
}
