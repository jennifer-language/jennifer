// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/libsig"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// lsp_nav.go resolves the name under the cursor and answers hover,
// definition, references, rename and signature help.

// librarySummary is the one-line description of a library builtin, for hover,
// signature help and completion: libsig's summary (M31.21), "" for a name
// libsig does not list.
func librarySummary(lib, name string) string {
	return libsig.Summary(lib, name)
}

// targetKind says what a name under the cursor is.
type targetKind int

const (
	tBinding   targetKind = iota + 1 // a variable, parameter or constant
	tFunc                            // a function of the unit (or of a module)
	tStruct                          // a struct of the unit (or of a module)
	tEnum                            // an enum of the unit (or of a module)
	tVariant                         // an enum variant
	tField                           // a struct field
	tLibFunc                         // a library builtin
	tLibConst                        // a library constant
	tLibStruct                       // a library struct
	tLibrary                         // a library name (`use x`)
	tModule                          // a module prefix
	tModConst                        // an exported constant of a module
	tFile                            // an import or include path
)

// lspTarget is the resolved name under the cursor.
type lspTarget struct {
	kind targetKind
	name string
	tok  lexer.Token // the token under the cursor

	b      *lint.Binding
	m      *parser.MethodDef
	sd     *parser.StructDef
	ed     *parser.EnumDef
	def    *parser.DefineStmt
	vi     int                  // variant index in ed
	fi     int                  // field index in sd (or fields)
	fields []parser.StructField // a field's struct fields, when sd is not known (a library struct)
	owner  string               // a field's struct, as written
	ftype  types.Type           // a field's struct type, normalised
	lib    string               // the library of a builtin
	prefix string               // the namespace a member is written with
	mod    *parser.Program      // the module of a module member
	path   string               // a file target
}

// external reports a target declared outside the document's unit (a library,
// a module), which rename leaves alone.
func (t *lspTarget) external() bool {
	return t.mod != nil || t.lib != "" || t.kind == tLibrary || t.kind == tModule || t.kind == tFile
}

// codeTokenAt is the index in toks of the name-like token at (line, col):
// one containing the position, or one ending at it.
func codeTokenAt(toks []lexer.Token, line, col int) int {
	i := sort.Search(len(toks), func(i int) bool {
		t := toks[i]
		return t.Line > line || (t.Line == line && t.Col > col)
	})
	// toks[i-1] starts at or before the position; toks[i-2] may end at it.
	contains, ends := -1, -1
	for k := i - 1; k >= 0 && k >= i-2; k-- {
		t := toks[k]
		if t.Type == lexer.TOKEN_EOF {
			continue
		}
		afterStart := t.Line < line || (t.Line == line && t.Col <= col)
		beforeEnd := t.EndLine > line || (t.EndLine == line && t.EndCol > col)
		atEnd := t.EndLine == line && t.EndCol == col
		switch {
		case afterStart && beforeEnd && contains < 0:
			contains = k
		case atEnd && ends < 0:
			ends = k
		}
	}
	switch {
	case contains >= 0 && nameLike(toks[contains]):
		return contains
	case ends >= 0 && nameLike(toks[ends]):
		return ends
	case contains >= 0:
		return contains
	}
	return ends
}

// nameLike reports a token that can be a name: an identifier, a variable, or
// a keyword spelled where a name goes (`json.map`).
func nameLike(t lexer.Token) bool {
	return t.Type == lexer.TOKEN_IDENT || t.Type == lexer.TOKEN_VARREF || (lexer.IsKeyword(t.Type) && isWord(t.Lexeme))
}

func isWord(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// target resolves the name at a protocol position of d; nil when there is
// none the server can place.
func (s *lspServer) target(d *lspDoc, pos lspPosition) *lspTarget {
	an := s.analysis(d)
	ix := s.index(d)
	line, col := ix.fromLSP(pos)
	toks := an.code
	i := codeTokenAt(toks, line, col)
	if i < 0 {
		return nil
	}
	return s.resolveToken(an, toks, i)
}

// resolveToken resolves toks[i] (a token of the document itself).
func (s *lspServer) resolveToken(an *lspAnalysis, toks []lexer.Token, i int) *lspTarget {
	tok := toks[i]
	at := func(k int) lexer.Token {
		if k >= 0 && k < len(toks) {
			return toks[k]
		}
		return lexer.Token{}
	}
	prev, prev2, next := at(i-1), at(i-2), at(i+1)
	tg := &lspTarget{tok: tok, name: tok.Lexeme}
	prog := an.prog
	switch {
	case tok.Type == lexer.TOKEN_STRING && (prev.Type == lexer.TOKEN_IMPORT || prev.Type == lexer.TOKEN_INCLUDE):
		var path string
		if prev.Type == lexer.TOKEN_IMPORT {
			p, err := s.resolveImport(an, tok.Lexeme)
			if err != nil {
				return nil
			}
			path = p
		} else {
			path = module.RealPath(module.Join(an.baseDir, filepath.FromSlash(tok.Lexeme)))
		}
		tg.kind, tg.path = tFile, path
		return tg
	case tok.Type == lexer.TOKEN_VARREF:
		if b := an.useAt(tok.Line, tok.Col); b != nil {
			tg.kind, tg.b = tBinding, b
			return tg
		}
		if b := scopeLookup(an, tok.Lexeme, tok.Line, tok.Col); b != nil {
			tg.kind, tg.b = tBinding, b
			return tg
		}
		return nil
	case !nameLike(tok):
		return nil
	}
	name := tok.Lexeme
	if prev.Type == lexer.TOKEN_DOT {
		head := at(i - 2)
		headIsName := head.Type == lexer.TOKEN_IDENT && at(i-3).Type != lexer.TOKEN_DOT && at(i-3).Type != lexer.TOKEN_VARREF
		if headIsName {
			if ed := findEnum(prog, head.Lexeme); ed != nil {
				if vi := variantIndex(ed, name); vi >= 0 {
					tg.kind, tg.ed, tg.vi = tVariant, ed, vi
					return tg
				}
				return nil
			}
			if lib, ok := libraryOf(prog, head.Lexeme); ok && an.cfg.Modules[head.Lexeme] == nil {
				return libMember(an, tg, lib, head.Lexeme, name)
			}
			if mod := an.cfg.Modules[head.Lexeme]; mod != nil {
				return moduleMember(tg, mod, head.Lexeme, name)
			}
		}
		// alias.Enum.Variant
		if head.Type == lexer.TOKEN_IDENT && at(i-3).Type == lexer.TOKEN_DOT && at(i-4).Type == lexer.TOKEN_IDENT && at(i-5).Type != lexer.TOKEN_DOT {
			if mod := an.cfg.Modules[at(i-4).Lexeme]; mod != nil {
				if ed := findEnum(mod, head.Lexeme); ed != nil && ed.Exported {
					if vi := variantIndex(ed, name); vi >= 0 {
						tg.kind, tg.ed, tg.vi, tg.mod, tg.prefix = tVariant, ed, vi, mod, at(i-4).Lexeme
						return tg
					}
				}
			}
		}
		// A field access: `$x.f`, `f().g`, `$xs[0].h`.
		if fa := fieldAccessEndingAt(prog, an.real, tok.EndLine, tok.EndCol, name); fa != nil {
			l, c := fa.Start()
			if st, ok := an.index().TypeAt(fa.Target, an.real, l, c); ok {
				return fieldTarget(an, tg, st, name)
			}
		}
		return nil
	}
	// A field name in a struct literal: `Point{x: 1}`.
	if next.Type == lexer.TOKEN_COLON {
		if lit, fi := structLitFieldAt(prog, an.real, tok.Line, tok.Col); lit != nil {
			l, c := lit.Start()
			if st, ok := an.index().TypeAt(lit, an.real, l, c); ok {
				return fieldTarget(an, tg, st, lit.Fields[fi].Name)
			}
			return nil
		}
	}
	switch prev.Type {
	case lexer.TOKEN_USE:
		tg.kind, tg.lib, tg.prefix = tLibrary, name, name
		return tg
	case lexer.TOKEN_AS:
		if prev2.Type == lexer.TOKEN_IDENT && at(i-3).Type == lexer.TOKEN_USE {
			tg.kind, tg.lib, tg.prefix = tLibrary, prev2.Lexeme, name
			return tg
		}
		if prev2.Type == lexer.TOKEN_STRING && at(i-3).Type == lexer.TOKEN_IMPORT {
			if mod := an.cfg.Modules[name]; mod != nil {
				tg.kind, tg.mod, tg.prefix = tModule, mod, name
				return tg
			}
			return nil
		}
	}
	// A struct field or parameter declaration: `name as T` inside a struct or
	// a parameter list.
	if next.Type == lexer.TOKEN_AS {
		if sd := structDeclaring(prog, an.real, tok); sd != nil {
			for k, f := range sd.Fields {
				if f.Line == tok.Line && f.Col == tok.Col {
					tg.kind, tg.sd, tg.fi, tg.owner = tField, sd, k, sd.Name
					tg.ftype = types.Type{Kind: types.TypeStruct, StructName: sd.Name}
					return tg
				}
			}
		}
		if m := methodDeclaringParam(prog, an.real, tok); m != nil {
			for _, b := range an.index().Bindings() {
				if b.Kind == lint.BindParam && b.Decl == parser.Node(m) && m.Params[b.Param].Line == tok.Line && m.Params[b.Param].Col == tok.Col {
					tg.kind, tg.b = tBinding, b
					return tg
				}
			}
		}
	}
	// A `def` / `def const` name.
	if prev.Type == lexer.TOKEN_DEFINE || (prev.Type == lexer.TOKEN_CONST && prev2.Type == lexer.TOKEN_DEFINE) {
		for _, b := range an.index().Bindings() {
			if ds, ok := b.Decl.(*parser.DefineStmt); ok && ds.Filename() == an.real && b.Name == name {
				l, c := ds.Start()
				if t, ok := nameTokenAfter(an.code, l, c, name); ok && t.Line == tok.Line && t.Col == tok.Col {
					tg.kind, tg.b, tg.def = tBinding, b, ds
					return tg
				}
			}
		}
	}
	// A for-each variable, catch variable or match binder at its declaration.
	for _, b := range an.index().Bindings() {
		if b.Name != name || b.Decl == nil || b.Decl.Filename() != an.real {
			continue
		}
		if loc, ok := s.bindingDecl(an, b); ok && loc.Line == tok.Line && loc.Col == tok.Col {
			tg.kind, tg.b = tBinding, b
			return tg
		}
	}
	if prev.Type == lexer.TOKEN_WHEN || (prev.Type == lexer.TOKEN_COMMA && inWhenList(toks, i)) {
		for _, ed := range prog.Enums {
			if vi := variantIndex(ed, name); vi >= 0 && an.armOf(tok, "", ed.Name) {
				tg.kind, tg.ed, tg.vi = tVariant, ed, vi
				return tg
			}
		}
		for prefix, mod := range an.cfg.Modules {
			for _, ed := range mod.Enums {
				if vi := variantIndex(ed, name); vi >= 0 && ed.Exported && an.armOf(tok, prefix, ed.Name) {
					tg.kind, tg.ed, tg.vi, tg.mod, tg.prefix = tVariant, ed, vi, mod, prefix
					return tg
				}
			}
		}
	}
	if next.Type == lexer.TOKEN_DOT {
		if _, ok := libraryOf(prog, name); ok && an.cfg.Modules[name] == nil {
			lib, _ := libraryOf(prog, name)
			tg.kind, tg.lib, tg.prefix = tLibrary, lib, name
			return tg
		}
		if mod := an.cfg.Modules[name]; mod != nil {
			tg.kind, tg.mod, tg.prefix = tModule, mod, name
			return tg
		}
	}
	for _, ed := range prog.Enums {
		for vi, v := range ed.Variants {
			if v.Line == tok.Line && v.Col == tok.Col && ed.Filename() == an.real {
				tg.kind, tg.ed, tg.vi = tVariant, ed, vi
				return tg
			}
		}
	}
	if sd := findStruct(prog, name); sd != nil && an.names().typeUse(toks, i, false) {
		tg.kind, tg.sd = tStruct, sd
		return tg
	}
	if ed := findEnum(prog, name); ed != nil && an.names().typeUse(toks, i, true) {
		tg.kind, tg.ed = tEnum, ed
		return tg
	}
	if m := findMethod(prog, name); m != nil {
		tg.kind, tg.m = tFunc, m
		return tg
	}
	if b := scopeLookup(an, name, tok.Line, tok.Col); b != nil {
		tg.kind, tg.b = tBinding, b
		return tg
	}
	return nil
}

// useAt returns the binding of the reference starting at (line, col) of the
// document.
func (an *lspAnalysis) useAt(line, col int) *lint.Binding {
	for _, u := range an.index().Uses {
		if u.Node.Filename() != an.real {
			continue
		}
		l, c := u.Node.Start()
		if l == line && c == col {
			return u.Binding
		}
	}
	return nil
}

// scopeLookup finds name among the bindings visible at (line, col).
func scopeLookup(an *lspAnalysis, name string, line, col int) *lint.Binding {
	for _, b := range an.index().ScopeAt(an.real, line, col) {
		if b.Name == name {
			return b
		}
	}
	return nil
}

// inWhenList reports whether toks[i] follows `when A,` in a match arm.
func inWhenList(toks []lexer.Token, i int) bool {
	for k := i - 1; k >= 0; k-- {
		switch toks[k].Type {
		case lexer.TOKEN_WHEN:
			return true
		case lexer.TOKEN_LBRACE, lexer.TOKEN_RBRACE, lexer.TOKEN_SEMI:
			return false
		}
	}
	return false
}

func findMethod(prog *parser.Program, name string) *parser.MethodDef {
	for _, m := range prog.Methods {
		if m != nil && m.Name == name {
			return m
		}
	}
	return nil
}

func findStruct(prog *parser.Program, name string) *parser.StructDef {
	for _, sd := range prog.Structs {
		if sd.Name == name {
			return sd
		}
	}
	return nil
}

func findEnum(prog *parser.Program, name string) *parser.EnumDef {
	for _, ed := range prog.Enums {
		if ed.Name == name {
			return ed
		}
	}
	return nil
}

func variantIndex(ed *parser.EnumDef, name string) int {
	for k, v := range ed.Variants {
		if v.Name == name {
			return k
		}
	}
	return -1
}

// libraryOf returns the library a `use` prefix names.
func libraryOf(prog *parser.Program, prefix string) (string, bool) {
	for _, im := range prog.Imports {
		if importPrefix(im) == prefix {
			return im.Name, true
		}
	}
	return "", false
}

func libMember(an *lspAnalysis, tg *lspTarget, lib, prefix, name string) *lspTarget {
	tg.lib, tg.prefix = lib, prefix
	switch {
	case len(libsig.Lookup(lib, name)) > 0:
		tg.kind = tLibFunc
	case an.cfg.LibConsts[lib+"."+name].Kind != types.TypeInvalid:
		tg.kind = tLibConst
	case an.cfg.LibStructs[lib+"."+name] != nil:
		tg.kind = tLibStruct
	default:
		return nil
	}
	return tg
}

func moduleMember(tg *lspTarget, mod *parser.Program, prefix, name string) *lspTarget {
	tg.mod, tg.prefix = mod, prefix
	for _, m := range mod.Methods {
		if m.Exported && m.Name == name {
			tg.kind, tg.m = tFunc, m
			return tg
		}
	}
	for _, sd := range mod.Structs {
		if sd.Exported && sd.Name == name {
			tg.kind, tg.sd = tStruct, sd
			return tg
		}
	}
	for _, ed := range mod.Enums {
		if ed.Exported && ed.Name == name {
			tg.kind, tg.ed = tEnum, ed
			return tg
		}
	}
	for _, st := range mod.TopLevel {
		if ds, ok := st.(*parser.DefineStmt); ok && ds.Exported && ds.VarName == name {
			tg.kind, tg.def = tModConst, ds
			return tg
		}
	}
	return nil
}

// fieldTarget resolves field name of the (normalised) struct type st.
func fieldTarget(an *lspAnalysis, tg *lspTarget, st types.Type, name string) *lspTarget {
	if st.Kind != types.TypeStruct {
		return nil
	}
	tg.kind, tg.ftype, tg.owner = tField, st, st.String()
	switch {
	case st.StructNS == "":
		tg.sd = findStruct(an.prog, st.StructName)
	case an.cfg.Modules[st.StructNS] != nil:
		tg.mod, tg.prefix = an.cfg.Modules[st.StructNS], st.StructNS
		tg.sd = findStruct(tg.mod, st.StructName)
	default:
		tg.lib = st.StructNS
	}
	if tg.sd != nil {
		for k, f := range tg.sd.Fields {
			if f.Name == name {
				tg.fi = k
				return tg
			}
		}
		return nil
	}
	tg.fields = an.index().Fields(st)
	for k, f := range tg.fields {
		if f.Name == name {
			tg.fi = k
			return tg
		}
	}
	return nil
}

// fieldAccessEndingAt finds the field access whose field name ends at (line,
// col) of file.
func fieldAccessEndingAt(prog *parser.Program, file string, line, col int, name string) *parser.FieldAccessExpr {
	var found *parser.FieldAccessExpr
	parser.Inspect(prog, func(n parser.Node) bool {
		if found != nil {
			return false
		}
		if n.Filename() != file && n.Filename() != "" {
			if _, ok := n.(*parser.Program); !ok {
				return false
			}
		}
		if fa, ok := n.(*parser.FieldAccessExpr); ok && fa.Field == name {
			if l, c := fa.End(); l == line && c == col {
				found = fa
				return false
			}
		}
		return true
	})
	return found
}

// structLitFieldAt finds the struct literal with a field named at (line, col).
func structLitFieldAt(prog *parser.Program, file string, line, col int) (*parser.StructLit, int) {
	var lit *parser.StructLit
	fi := -1
	parser.Inspect(prog, func(n parser.Node) bool {
		if lit != nil {
			return false
		}
		if sl, ok := n.(*parser.StructLit); ok && sl.Filename() == file {
			for k, f := range sl.Fields {
				if f.Line == line && f.Col == col {
					lit, fi = sl, k
					return false
				}
			}
		}
		return true
	})
	return lit, fi
}

// structDeclaring returns the struct whose declaration holds tok.
func structDeclaring(prog *parser.Program, file string, tok lexer.Token) *parser.StructDef {
	for _, sd := range prog.Structs {
		if sd.Filename() == file && nodeHolds(sd, tok.Line, tok.Col) {
			return sd
		}
	}
	return nil
}

// methodDeclaringParam returns the method whose parameter list holds tok.
func methodDeclaringParam(prog *parser.Program, file string, tok lexer.Token) *parser.MethodDef {
	for _, m := range prog.Methods {
		if m.Filename() == file {
			for _, p := range m.Params {
				if p.Line == tok.Line && p.Col == tok.Col {
					return m
				}
			}
		}
	}
	return nil
}

// nodeHolds reports whether (line, col) is within n's range.
func nodeHolds(n parser.Node, line, col int) bool {
	sl, sc := n.Start()
	el, ec := n.End()
	return (line > sl || line == sl && col >= sc) && (line < el || line == el && col < ec)
}

// resolveImport resolves an import path as lint does.
func (s *lspServer) resolveImport(an *lspAnalysis, path string) (string, error) {
	sm := module.ResolveSysmoddir(s.opts.sysmoddir, os.Getenv)
	search := append([]string{sm.Dir}, s.opts.includes...)
	return module.Resolve(path, an.baseDir, search, module.FindVendorRoot(s.opts.vendor, an.baseDir))
}

// ---- Locations ----

// declLoc is where a name is declared: its file and its name's first
// character, with the name's length.
type declLoc struct {
	File      string
	Line, Col int
	Len       int // in runes
}

func (s *lspServer) location(loc declLoc) (lspLocation, bool) {
	return s.newLocator().location(loc)
}

// locator converts the positions of one answer, reading and indexing each
// file once.
type locator struct {
	s     *lspServer
	files map[string]*locFile // nil: the file cannot be read
}

type locFile struct {
	uri string
	f   *lspFile
	ix  textIndex
}

func (s *lspServer) newLocator() *locator {
	return &locator{s: s, files: map[string]*locFile{}}
}

func (l *locator) file(path string) *locFile {
	lf, ok := l.files[path]
	if !ok {
		if f, readable := l.s.file(path); readable {
			lf = &locFile{uri: pathURI(path), f: f, ix: l.s.textIndexFor(f.text)}
		}
		l.files[path] = lf
	}
	return lf
}

func (l *locator) location(loc declLoc) (lspLocation, bool) {
	lf := l.file(loc.File)
	if lf == nil {
		return lspLocation{}, false
	}
	return lspLocation{URI: lf.uri, Range: lf.ix.rangeOf(loc.Line, loc.Col, loc.Line, loc.Col+loc.Len)}, true
}

// nodeNameLoc finds the name token of a declaration node in its file.
func (s *lspServer) nodeNameLoc(n parser.Node, name string) (declLoc, bool) {
	f, ok := s.file(n.Filename())
	if !ok {
		return declLoc{}, false
	}
	l, c := n.Start()
	t, ok := nameTokenAfter(f.toks, l, c, name)
	if !ok {
		return declLoc{}, false
	}
	return declLoc{n.Filename(), t.Line, t.Col, utf8.RuneCountInString(name)}, true
}

// bindingDecl is where a binding is declared.
func (s *lspServer) bindingDecl(an *lspAnalysis, b *lint.Binding) (declLoc, bool) {
	n := utf8.RuneCountInString(b.Name)
	switch d := b.Decl.(type) {
	case *parser.MethodDef:
		p := d.Params[b.Param]
		return declLoc{d.Filename(), p.Line, p.Col, n}, true
	case *parser.TryStmt:
		f, ok := s.file(d.Filename())
		if !ok {
			return declLoc{}, false
		}
		t, ok := nameTokenAfter(f.toks, d.CatchLine, d.CatchCol, b.Name)
		if !ok {
			return declLoc{}, false
		}
		return declLoc{d.Filename(), t.Line, t.Col, n}, true
	case *parser.MatchStmt:
		arm := d.Arms[b.Param]
		f, ok := s.file(d.Filename())
		if !ok {
			return declLoc{}, false
		}
		l, c := arm.Start()
		t, ok := nameTokenAfter(f.toks, l, c, b.Name)
		if !ok {
			return declLoc{}, false
		}
		return declLoc{d.Filename(), t.Line, t.Col, n}, true
	case nil:
		return declLoc{}, false
	default:
		return s.nodeNameLoc(d, b.Name)
	}
}

// declOf is where a target is declared; ok=false for a library member.
func (s *lspServer) declOf(an *lspAnalysis, tg *lspTarget) (declLoc, bool) {
	switch tg.kind {
	case tBinding:
		return s.bindingDecl(an, tg.b)
	case tFunc:
		return s.nodeNameLoc(tg.m, tg.m.Name)
	case tStruct:
		return s.nodeNameLoc(tg.sd, tg.sd.Name)
	case tEnum:
		return s.nodeNameLoc(tg.ed, tg.ed.Name)
	case tModConst:
		return s.nodeNameLoc(tg.def, tg.def.VarName)
	case tVariant:
		v := tg.ed.Variants[tg.vi]
		return declLoc{tg.ed.Filename(), v.Line, v.Col, utf8.RuneCountInString(v.Name)}, true
	case tField:
		if tg.sd == nil {
			return declLoc{}, false
		}
		f := tg.sd.Fields[tg.fi]
		file := f.File
		if file == "" {
			file = tg.sd.Filename()
		}
		return declLoc{file, f.Line, f.Col, utf8.RuneCountInString(f.Name)}, true
	case tFile:
		return declLoc{tg.path, 1, 1, 0}, true
	}
	return declLoc{}, false
}

// ---- Hover ----

func (s *lspServer) hover(params json.RawMessage) (any, *rpcError) {
	var p docParams
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	tg := s.target(d, p.Position)
	if tg == nil {
		return nil, nil
	}
	an := s.analysis(d)
	code, doc := s.describe(an, tg)
	if code == "" {
		return nil, nil
	}
	value := "```jennifer\n" + code + "\n```"
	if doc != "" {
		value += "\n\n" + doc
	}
	ix := s.index(d)
	t := tg.tok
	return map[string]any{
		"contents": map[string]any{"kind": "markdown", "value": value},
		"range":    ix.rangeOf(t.Line, t.Col, t.EndLine, t.EndCol),
	}, nil
}

// describe returns a target's declaration as code and its documentation.
func (s *lspServer) describe(an *lspAnalysis, tg *lspTarget) (string, string) {
	prefix := ""
	if tg.mod != nil && tg.prefix != "" {
		prefix = tg.prefix + "."
	}
	switch tg.kind {
	case tBinding:
		b := tg.b
		ty := typeText(b.Type)
		var code string
		switch {
		case b.Const:
			code = "def const " + b.Name
		case b.Kind == lint.BindParam:
			code = "(parameter) " + b.Name
		case b.Kind == lint.BindIter:
			code = "(for-each) " + b.Name
		case b.Kind == lint.BindCatch:
			code = "(catch) " + b.Name
		case b.Kind == lint.BindMatch:
			code = "(match binder) " + b.Name
		default:
			code = "def " + b.Name
		}
		if ty != "" {
			code += " as " + ty
		}
		doc := ""
		if b.Kind == lint.BindGlobal && b.Decl != nil {
			doc = s.docblock(b.Decl)
		}
		return code, doc
	case tFunc:
		return methodSignature(prefix, tg.m), s.docblock(tg.m)
	case tStruct:
		var sb strings.Builder
		sb.WriteString("def struct " + prefix + tg.sd.Name + " {")
		for k, f := range tg.sd.Fields {
			if k > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("\n    " + fieldSig(f))
		}
		sb.WriteString("\n}")
		return sb.String(), s.docblock(tg.sd)
	case tEnum:
		var sb strings.Builder
		sb.WriteString("def enum " + prefix + tg.ed.Name + " {")
		for k, v := range tg.ed.Variants {
			if k > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("\n    " + variantText(v))
		}
		sb.WriteString("\n}")
		return sb.String(), s.docblock(tg.ed)
	case tVariant:
		return prefix + tg.ed.Name + "." + variantText(tg.ed.Variants[tg.vi]), ""
	case tField:
		var f parser.StructField
		if tg.sd != nil {
			f = tg.sd.Fields[tg.fi]
		} else {
			f = tg.fields[tg.fi]
		}
		return "(field of " + tg.owner + ") " + fieldSig(f), ""
	case tModConst:
		return "def const " + prefix + tg.def.VarName + " as " + tg.def.VarType.String(), s.docblock(tg.def)
	case tLibFunc:
		var lines []string
		for _, sig := range libsig.Lookup(tg.lib, tg.name) {
			label, _ := libSigLabel(tg.prefix, tg.name, sig)
			lines = append(lines, label)
		}
		doc := librarySummary(tg.lib, tg.name)
		if dep, ok := libsig.Deprecated(tg.lib, tg.name); ok {
			doc = strings.TrimSpace(doc + "\n\n**Deprecated.** " + deprecationText(dep))
		}
		return strings.Join(lines, "\n"), doc
	case tLibConst:
		return "def const " + tg.prefix + "." + tg.name + " as " + an.cfg.LibConsts[tg.lib+"."+tg.name].String(), librarySummary(tg.lib, tg.name)
	case tLibStruct:
		sd := an.cfg.LibStructs[tg.lib+"."+tg.name]
		var sb strings.Builder
		sb.WriteString("def struct " + tg.prefix + "." + tg.name + " {")
		for k, f := range sd.Fields {
			if k > 0 {
				sb.WriteString(",")
			}
			sb.WriteString("\n    " + fieldSig(f))
		}
		sb.WriteString("\n}")
		return sb.String(), librarySummary(tg.lib, tg.name)
	case tLibrary:
		if tg.prefix != tg.lib {
			return "use " + tg.lib + " as " + tg.prefix + ";", ""
		}
		return "use " + tg.lib + ";", ""
	case tModule:
		return "import (module) " + tg.prefix, ""
	case tFile:
		return tg.path, ""
	}
	return "", ""
}

func deprecationText(d libsig.Deprecation) string {
	text := "Use " + d.Instead
	if d.Removed != "" {
		text += "; removed in " + d.Removed
	}
	return text + "."
}

func variantText(v parser.EnumVariant) string {
	if len(v.Fields) == 0 {
		return v.Name
	}
	var parts []string
	for _, f := range v.Fields {
		parts = append(parts, fieldSig(f))
	}
	return v.Name + " { " + strings.Join(parts, ", ") + " }"
}

// methodSignature renders `func name(a as T) as R`.
func methodSignature(prefix string, m *parser.MethodDef) string {
	label, _ := methodLabel(prefix, m)
	return "func " + label
}

// methodLabel renders `name(a as T, ...) as R` with each parameter's byte
// offsets in the label.
func methodLabel(prefix string, m *parser.MethodDef) (string, [][2]int) {
	var sb strings.Builder
	sb.WriteString(prefix + m.Name + m.TypeParamsText() + "(")
	var offs [][2]int
	for k, p := range m.Params {
		if k > 0 {
			sb.WriteString(", ")
		}
		a := sb.Len()
		sb.WriteString(p.Display())
		offs = append(offs, [2]int{a, sb.Len()})
	}
	sb.WriteString(")")
	if m.ReturnType != nil {
		sb.WriteString(" as " + m.ReturnType.String())
	}
	return sb.String(), offs
}

// libSigLabel renders `prefix.name(T1, T2?) R` with parameter byte offsets.
func libSigLabel(prefix, name string, sig libsig.Sig) (string, [][2]int) {
	var sb strings.Builder
	sb.WriteString(prefix + "." + name + "(")
	var offs [][2]int
	for k, p := range sig.Params {
		if k > 0 {
			sb.WriteString(", ")
		}
		a := sb.Len()
		sb.WriteString(libParamText(p))
		offs = append(offs, [2]int{a, sb.Len()})
	}
	sb.WriteString(")")
	switch {
	case sig.Ret == nil:
		sb.WriteString(" any")
	case len(sig.Ret) > 0:
		var rs []string
		for _, r := range sig.Ret {
			rs = append(rs, r.String())
		}
		sb.WriteString(" " + strings.Join(rs, "|"))
	}
	return sb.String(), offs
}

func libParamText(p libsig.Param) string {
	t := "any"
	if p.Alts != nil {
		var alts []string
		for _, a := range p.Alts {
			alts = append(alts, a.String())
		}
		t = strings.Join(alts, "|")
	}
	switch {
	case p.Variadic:
		t += "..."
	case p.Optional:
		t += "?"
	}
	return t
}

// docblock returns the `/** ... */` comment that ends on the line above n's
// start, as Markdown: the leading `*` dropped, `@tags` in bold.
func (s *lspServer) docblock(n parser.Node) string {
	f, ok := s.file(n.Filename())
	if !ok {
		return ""
	}
	lines := strings.Split(f.text, "\n")
	l, _ := n.Start()
	end := l - 2
	if end < 0 || end >= len(lines) || strings.TrimSpace(lines[end]) != "*/" && !strings.HasSuffix(strings.TrimSpace(lines[end]), "*/") {
		return ""
	}
	start := end
	for start >= 0 && !strings.HasPrefix(strings.TrimSpace(lines[start]), "/**") {
		start--
	}
	if start < 0 || end-start > 400 {
		return ""
	}
	var out []string
	for k := start; k <= end; k++ {
		body := strings.TrimSpace(lines[k])
		if k == start {
			body = strings.TrimPrefix(body, "/**")
		}
		if k == end {
			body = strings.TrimSuffix(body, "*/")
		}
		body = strings.TrimSpace(body)
		body = strings.TrimSpace(strings.TrimPrefix(body, "*"))
		if strings.HasPrefix(body, "@") {
			tag, rest, _ := strings.Cut(body, " ")
			body = "**" + tag + "** " + rest
		}
		out = append(out, body)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// ---- Definition ----

func (s *lspServer) definition(params json.RawMessage) (any, *rpcError) {
	var p docParams
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	tg := s.target(d, p.Position)
	if tg == nil {
		return nil, nil
	}
	loc, ok := s.declOf(s.analysis(d), tg)
	if !ok {
		return nil, nil
	}
	l, ok := s.location(loc)
	if !ok {
		return nil, nil
	}
	return l, nil
}

// ---- References ----

// refSite is one occurrence of a name: its file and the range of the name
// itself (without a variable's `$`).
type refSite struct {
	File      string
	Line, Col int
	Len       int
}

func (s *lspServer) references(params json.RawMessage) (any, *rpcError) {
	var p struct {
		docParams
		Context struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	tg := s.target(d, p.Position)
	if tg == nil {
		return nil, nil
	}
	an := s.analysis(d)
	sites, _ := s.refSites(an, tg)
	out := []lspLocation{}
	at := s.newLocator()
	decl, hasDecl := s.declOf(an, tg)
	for _, r := range sites {
		if hasDecl && r.File == decl.File && r.Line == decl.Line && r.Col == decl.Col {
			continue
		}
		if l, ok := at.location(declLoc(r)); ok {
			out = append(out, l)
		}
	}
	if p.Context.IncludeDeclaration && hasDecl && tg.kind != tFile {
		if l, ok := at.location(decl); ok {
			out = append([]lspLocation{l}, out...)
		}
	}
	return out, nil
}

// refSites lists the occurrences of a target in the document's unit (the
// file, what it includes, and a test overlay's module), declaration first
// when it is there. uncertain lists accesses of a field name whose struct
// the server cannot type: they may be uses of the field (rename refuses).
func (s *lspServer) refSites(an *lspAnalysis, tg *lspTarget) (sites []refSite, uncertain []refSite) {
	n := utf8.RuneCountInString(tg.name)
	seen := map[refSite]bool{}
	add := func(file string, line, col, length int) {
		if at := (refSite{File: file, Line: line, Col: col}); !seen[at] {
			seen[at] = true
			sites = append(sites, refSite{file, line, col, length})
		}
	}
	if decl, ok := s.declOf(an, tg); ok && tg.kind != tFile {
		add(decl.File, decl.Line, decl.Col, decl.Len)
	}
	unitToks := an.unit
	if unitToks == nil {
		unitToks = an.code
	}
	var names *nameUses
	switch tg.kind {
	case tStruct, tEnum, tVariant:
		unitToks, names = withSlotTokens(unitToks), an.names()
	}
	switch tg.kind {
	case tBinding:
		for _, u := range an.index().Uses {
			if u.Binding != tg.b {
				continue
			}
			l, c := u.Node.Start()
			if _, isConst := u.Node.(*parser.ConstRefExpr); isConst {
				add(u.Node.Filename(), l, c, n)
			} else {
				add(u.Node.Filename(), l, c+1, n) // after the `$`
			}
		}
	case tFunc:
		if tg.mod != nil {
			s.qualifiedSites(an, tg, add)
			break
		}
		bound := map[parser.Node]bool{}
		for _, u := range an.index().Uses {
			bound[u.Node] = true
		}
		isArm := func(file string, line, col int) bool {
			_, ok := an.names().arms[namePos{file, line, col}]
			return ok
		}
		parser.Inspect(an.prog, func(nd parser.Node) bool {
			switch x := nd.(type) {
			case *parser.CallExpr:
				if l, c := x.Start(); x.Callee == tg.name && !isArm(x.Filename(), l, c) {
					add(x.Filename(), l, c, n)
				}
			case *parser.ConstRefExpr:
				if l, c := x.Start(); x.Name == tg.name && !bound[x] && !isArm(x.Filename(), l, c) {
					add(x.Filename(), l, c, n)
				}
			}
			return true
		})
	case tStruct, tEnum:
		if tg.mod != nil {
			s.qualifiedSites(an, tg, add)
			break
		}
		for k, t := range unitToks {
			if t.Type != lexer.TOKEN_IDENT || t.Lexeme != tg.name {
				continue
			}
			if names.typeUse(unitToks, k, tg.kind == tEnum) {
				add(t.File, t.Line, t.Col, n)
			}
		}
	case tVariant:
		for k, t := range unitToks {
			if t.Type != lexer.TOKEN_IDENT || t.Lexeme != tg.name {
				continue
			}
			qualified := k >= 2 && unitToks[k-1].Type == lexer.TOKEN_DOT && unitToks[k-2].Lexeme == tg.ed.Name
			inWhen := k >= 1 && (unitToks[k-1].Type == lexer.TOKEN_WHEN || unitToks[k-1].Type == lexer.TOKEN_COMMA && inWhenList(unitToks, k))
			if !qualified && !(inWhen && an.armOf(t, tg.prefix, tg.ed.Name)) {
				continue
			}
			if tg.mod != nil && qualified && !(k >= 4 && unitToks[k-3].Type == lexer.TOKEN_DOT && unitToks[k-4].Lexeme == tg.prefix) {
				continue
			}
			add(t.File, t.Line, t.Col, n)
		}
	case tField:
		parser.Inspect(an.prog, func(nd parser.Node) bool {
			switch x := nd.(type) {
			case *parser.FieldAccessExpr:
				if x.Field != tg.name {
					return true
				}
				l, c := x.Start()
				el, ec := x.End()
				st, ok := an.index().TypeAt(x.Target, x.Filename(), l, c)
				switch {
				case ok && st.Equal(tg.ftype):
					add(x.Filename(), el, ec-n, n)
				case !ok:
					uncertain = append(uncertain, refSite{x.Filename(), el, ec - n, n})
				}
			case *parser.StructLit:
				l, c := x.Start()
				st, ok := an.index().TypeAt(x, x.Filename(), l, c)
				if !ok || !st.Equal(tg.ftype) {
					return true
				}
				for _, f := range x.Fields {
					if f.Name == tg.name {
						add(x.Filename(), f.Line, f.Col, n)
					}
				}
			}
			return true
		})
	case tLibFunc, tLibConst, tLibStruct, tModConst:
		s.qualifiedSites(an, tg, add)
	case tLibrary, tModule:
		toks := withSlotTokens(an.code)
		for k, t := range toks {
			if t.Type == lexer.TOKEN_IDENT && t.Lexeme == tg.prefix && (k+1 < len(toks) && toks[k+1].Type == lexer.TOKEN_DOT) && (k == 0 || toks[k-1].Type != lexer.TOKEN_DOT) {
				add(t.File, t.Line, t.Col, utf8.RuneCountInString(tg.prefix))
			}
		}
	}
	return sites, uncertain
}

// withSlotTokens returns toks with the tokens of each interpolation slot after
// the string that holds them (a string token itself is one token, whatever it
// interpolates). The string's token stands before every slot, so the tokens of
// one slot never look adjacent to those of another.
func withSlotTokens(toks []lexer.Token) []lexer.Token {
	first := -1
	for k, t := range toks {
		if t.Type == lexer.TOKEN_STRING_INTERP {
			first = k
			break
		}
	}
	if first < 0 {
		return toks
	}
	out := append(make([]lexer.Token, 0, len(toks)+len(toks)/4), toks[:first]...)
	for _, t := range toks[first:] {
		out = append(out, t)
		if t.Type != lexer.TOKEN_STRING_INTERP {
			continue
		}
		for _, p := range t.Parts {
			if !p.IsExpr {
				continue
			}
			slot, err := lexer.TokenizeAt(p.Text, t.File, p.Line, p.Col)
			if err != nil {
				continue
			}
			for _, st := range withSlotTokens(slot) {
				if st.Type != lexer.TOKEN_EOF && !isTriviaToken(st.Type) {
					out = append(out, st)
				}
			}
			out = append(out, t)
		}
	}
	return out
}

// qualifiedSites adds the `prefix.name` occurrences in the document.
func (s *lspServer) qualifiedSites(an *lspAnalysis, tg *lspTarget, add func(string, int, int, int)) {
	n := utf8.RuneCountInString(tg.name)
	toks := withSlotTokens(an.code)
	for k := 2; k < len(toks); k++ {
		t := toks[k]
		if t.Lexeme == tg.name && toks[k-1].Type == lexer.TOKEN_DOT && toks[k-2].Lexeme == tg.prefix && (k < 3 || toks[k-3].Type != lexer.TOKEN_DOT) {
			add(t.File, t.Line, t.Col, n)
		}
	}
}

// ---- Rename ----

func (s *lspServer) prepareRename(params json.RawMessage) (any, *rpcError) {
	var p docParams
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	tg := s.target(d, p.Position)
	if tg == nil {
		return nil, reqFailed("no name here that can be renamed")
	}
	if err := s.renamable(s.analysis(d), tg); err != nil {
		return nil, reqFailed("%v", err)
	}
	ix := s.index(d)
	t := tg.tok
	r := ix.rangeOf(t.Line, t.Col, t.EndLine, t.EndCol)
	if t.Type == lexer.TOKEN_VARREF {
		r = ix.rangeOf(t.Line, t.Col+1, t.EndLine, t.EndCol)
	}
	return map[string]any{"range": r, "placeholder": tg.name}, nil
}

// renamable refuses what rename cannot change safely.
func (s *lspServer) renamable(an *lspAnalysis, tg *lspTarget) error {
	switch tg.kind {
	case tBinding:
		if tg.b.Kind == lint.BindGlobal && tg.b.Decl != nil {
			if ds, ok := tg.b.Decl.(*parser.DefineStmt); ok && ds.Exported {
				return fmt.Errorf("%s is exported; the modules that import it are not renamed", tg.name)
			}
		}
		return nil
	case tFunc, tStruct, tEnum:
		if tg.mod != nil {
			return fmt.Errorf("%s is declared in another module", tg.name)
		}
		exported := (tg.m != nil && tg.m.Exported) || (tg.sd != nil && tg.sd.Exported) || (tg.ed != nil && tg.ed.Exported)
		if exported {
			return fmt.Errorf("%s is exported; the modules that import it are not renamed", tg.name)
		}
		return nil
	case tField:
		if tg.sd == nil || tg.mod != nil {
			return fmt.Errorf("the field %s belongs to a struct declared elsewhere", tg.name)
		}
		if tg.sd.Exported {
			return fmt.Errorf("%s is a field of an exported struct; the modules that import it are not renamed", tg.name)
		}
		return nil
	}
	return fmt.Errorf("%s cannot be renamed here", tg.name)
}

func (s *lspServer) rename(params json.RawMessage) (any, *rpcError) {
	var p struct {
		docParams
		NewName string `json:"newName"`
	}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	tg := s.target(d, p.Position)
	if tg == nil {
		return nil, reqFailed("no name here that can be renamed")
	}
	an := s.analysis(d)
	if err := s.renamable(an, tg); err != nil {
		return nil, reqFailed("%v", err)
	}
	newName := strings.TrimPrefix(p.NewName, "$")
	if err := s.checkNewName(an, tg, newName); err != nil {
		return nil, reqFailed("%v", err)
	}
	sites, uncertain := s.refSites(an, tg)
	if len(uncertain) > 0 {
		u := uncertain[0]
		return nil, reqFailed("%s:%d:%d accesses a field %s of a value whose struct the server cannot tell; rename it by hand", filepath.Base(u.File), u.Line, u.Col, tg.name)
	}
	outer, err := s.outerSites(d, an, tg, newName)
	if err != nil {
		return nil, reqFailed("%v", err)
	}
	seen := map[refSite]bool{}
	for _, r := range sites {
		seen[r] = true
	}
	for _, r := range outer {
		if !seen[r] {
			seen[r] = true
			sites = append(sites, r)
		}
	}
	changes := map[string][]lspTextEdit{}
	at := s.newLocator()
	checked := map[string]bool{an.real: true}
	for _, r := range sites {
		lf := at.file(r.File)
		if lf == nil {
			return nil, reqFailed("cannot read %s", r.File)
		}
		if !checked[r.File] {
			checked[r.File] = true
			if err := s.diskMatches(r.File, lf.f.text); err != nil {
				return nil, reqFailed("%v", err)
			}
		}
		uri := lf.uri
		if r.File == an.real {
			uri = d.uri
		}
		changes[uri] = append(changes[uri], lspTextEdit{Range: lf.ix.rangeOf(r.Line, r.Col, r.Line, r.Col+r.Len), NewText: newName})
	}
	return lspWorkspaceEdit{Changes: changes}, nil
}

// outerSites lists the occurrences of a renamed target in the units that hold
// the document without being its own: the `_test.j` overlay of its module and
// the files that include it. A local name cannot be used there. A unit that
// does not parse, or whose uses cannot all be told, refuses the rename: the
// edit would leave it broken.
func (s *lspServer) outerSites(d *lspDoc, an *lspAnalysis, tg *lspTarget, newName string) ([]refSite, error) {
	if tg.kind == tBinding && tg.b.Kind != lint.BindGlobal {
		return nil, nil
	}
	decl, ok := s.declOf(an, tg)
	if !ok {
		return nil, nil
	}
	var sites []refSite
	var broken []string          // units that do not check on their own
	covered := map[string]bool{} // the files of those that do
	for _, path := range outerUnits(an.real, decl.File) {
		od, err := s.docAt(path)
		if err != nil {
			return nil, err
		}
		oan := s.analysis(od)
		base := filepath.Base(path)
		if !oan.run.checked {
			broken = append(broken, path)
			continue
		}
		for _, t := range oan.unit {
			covered[t.File] = true
		}
		otg := s.sameTarget(oan, tg, decl.File)
		if otg == nil {
			// The unit is read from disk, where the name may not be yet.
			if err := s.diskMatches(an.real, d.text); err != nil {
				return nil, err
			}
			continue
		}
		found, uncertain := s.refSites(oan, otg)
		if len(uncertain) > 0 {
			u := uncertain[0]
			return nil, fmt.Errorf("%s:%d:%d accesses a field %s of a value whose struct the server cannot tell; rename it by hand", filepath.Base(u.File), u.Line, u.Col, tg.name)
		}
		if err := s.checkNewName(oan, otg, newName); err != nil {
			return nil, fmt.Errorf("in %s: %w", base, err)
		}
		for _, r := range found {
			// The document's own uses are those of its current text.
			if r.File != an.real {
				sites = append(sites, r)
			}
		}
	}
	// The overlay of an included file may name what only the whole unit
	// declares; that unit's own overlay then includes it and was searched.
	for _, path := range broken {
		if !covered[path] {
			return nil, fmt.Errorf("%s uses this file but has errors; fix it first or rename by hand", filepath.Base(path))
		}
	}
	return sites, nil
}

// outerUnits lists the files whose units hold one of files: the overlay of a
// module and the files that include one, and theirs in turn.
func outerUnits(files ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range files {
		seen[f] = true
	}
	for queue := files; len(queue) > 0; queue = queue[1:] {
		visit := func(path, _ string) bool {
			if !seen[path] {
				seen[path] = true
				out, queue = append(out, path), append(queue, path)
			}
			return true
		}
		if overlay := strings.TrimSuffix(queue[0], ".j") + "_test.j"; overlayBaseFor(overlay) == queue[0] {
			if info, err := os.Stat(overlay); err == nil && info.Mode().IsRegular() {
				visit(overlay, "")
			}
		}
		eachIncluder(queue[0], 2, visit)
	}
	return out
}

// docAt returns the open document at path, or one made from the file on disk.
func (s *lspServer) docAt(path string) (*lspDoc, error) {
	for _, d := range s.docs {
		if module.RealPath(d.path) == path {
			return d, nil
		}
	}
	b, err := readSourceBeside(path)
	if err != nil {
		return nil, err
	}
	d := &lspDoc{uri: pathURI(path), path: path}
	d.setText(string(b))
	return d, nil
}

// sameTarget finds tg, a top-level name or a struct's field declared in file,
// in another unit that holds that file; nil when it is not declared there.
func (s *lspServer) sameTarget(an *lspAnalysis, tg *lspTarget, file string) *lspTarget {
	out := &lspTarget{kind: tg.kind, name: tg.name}
	switch tg.kind {
	case tBinding:
		for _, b := range an.index().Bindings() {
			if b.Kind == lint.BindGlobal && b.Name == tg.name && b.Decl != nil && b.Decl.Filename() == file {
				out.b = b
				return out
			}
		}
	case tFunc:
		if out.m = findMethod(an.prog, tg.name); out.m != nil && out.m.Filename() == file {
			return out
		}
	case tStruct:
		if out.sd = findStruct(an.prog, tg.name); out.sd != nil && out.sd.Filename() == file {
			return out
		}
	case tEnum:
		if out.ed = findEnum(an.prog, tg.name); out.ed != nil && out.ed.Filename() == file {
			return out
		}
	case tField:
		sd := findStruct(an.prog, tg.sd.Name)
		if sd == nil || sd.Filename() != file {
			return nil
		}
		for k, f := range sd.Fields {
			if f.Name == tg.name {
				out.sd, out.fi, out.owner = sd, k, sd.Name
				out.ftype = types.Type{Kind: types.TypeStruct, StructName: sd.Name}
				return out
			}
		}
	}
	return nil
}

// diskMatches refuses a rename into a file open with unsaved changes: the
// unit was read from disk, so its positions are those of the saved text.
func (s *lspServer) diskMatches(path, text string) error {
	b, err := readSourceBeside(path)
	if err != nil {
		return err
	}
	if string(b) != text {
		return fmt.Errorf("%s has unsaved changes; save it first", filepath.Base(path))
	}
	return nil
}

// checkNewName refuses a name the language does not accept for the target or
// one that is already taken where the target is visible.
func (s *lspServer) checkNewName(an *lspAnalysis, tg *lspTarget, name string) error {
	isConst := tg.kind == tBinding && tg.b.Const
	switch {
	case isConst:
		if !isConstName(name) {
			return fmt.Errorf("%q is not a constant name (UPPER_CASE letters, digits and `_`)", name)
		}
	default:
		if !validIdent(name) {
			return fmt.Errorf("%q is not a name (a letter, then letters and digits, at most 64)", name)
		}
		if isConstName(name) && len(name) > 1 {
			return fmt.Errorf("%q is all upper case, which makes it a constant", name)
		}
	}
	for _, k := range lexer.Keywords() {
		if k == name {
			return fmt.Errorf("%q is a keyword", name)
		}
	}
	if name == tg.name {
		return fmt.Errorf("the name is already %q", name)
	}
	prog := an.prog
	switch tg.kind {
	case tBinding:
		sites, _ := s.refSites(an, tg)
		for _, r := range sites {
			for _, b := range an.index().ScopeAt(r.File, r.Line, r.Col) {
				if b.Name == name && b != tg.b {
					return fmt.Errorf("%q is already bound where %s is used", name, tg.name)
				}
			}
		}
		if isConst && (findMethod(prog, name) != nil) {
			return fmt.Errorf("a function %q exists", name)
		}
		if tg.b.Kind == lint.BindGlobal && findMethod(prog, name) != nil {
			return fmt.Errorf("a function %q exists", name)
		}
	case tFunc:
		if findMethod(prog, name) != nil {
			return fmt.Errorf("a function %q exists", name)
		}
		for _, b := range an.index().Bindings() {
			if b.Kind == lint.BindGlobal && b.Name == name {
				return fmt.Errorf("a top-level %q exists", name)
			}
		}
	case tStruct, tEnum:
		if findStruct(prog, name) != nil || findEnum(prog, name) != nil {
			return fmt.Errorf("a type %q exists", name)
		}
	case tField:
		for _, f := range tg.sd.Fields {
			if f.Name == name {
				return fmt.Errorf("%s already has a field %q", tg.sd.Name, name)
			}
		}
	}
	return nil
}

// validIdent reports a letter-initial name of letters and digits, at most 64.
func validIdent(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for k, r := range s {
		isLetter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !isLetter && (k == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// ---- Signature help ----

func (s *lspServer) signatureHelp(params json.RawMessage) (any, *rpcError) {
	var p docParams
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	an := s.analysis(d)
	ix := s.index(d)
	line, col := ix.fromLSP(p.Position)
	toks := an.code
	// The tokens before the cursor.
	end := sort.Search(len(toks), func(i int) bool {
		t := toks[i]
		return t.EndLine > line || (t.EndLine == line && t.EndCol > col)
	})
	depth, active := 0, 0
	open := -1
	for k := end - 1; k >= 0 && open < 0; k-- {
		switch toks[k].Type {
		case lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET, lexer.TOKEN_RBRACE:
			depth++
		case lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET, lexer.TOKEN_LBRACE:
			if depth == 0 {
				if toks[k].Type != lexer.TOKEN_LPAREN {
					return nil, nil
				}
				open = k
			} else {
				depth--
			}
		case lexer.TOKEN_COMMA:
			if depth == 0 {
				active++
			}
		case lexer.TOKEN_SEMI:
			if depth == 0 {
				return nil, nil
			}
		}
	}
	callee := beforeTypeArgs(toks, open-1)
	if callee < 0 || toks[callee].Type != lexer.TOKEN_IDENT && !nameLike(toks[callee]) {
		return nil, nil
	}
	tg := s.resolveToken(an, toks, callee)
	if tg == nil {
		return nil, nil
	}
	type sigInfo struct {
		Label         string           `json:"label"`
		Documentation map[string]any   `json:"documentation,omitempty"`
		Parameters    []map[string]any `json:"parameters"`
	}
	var sigs []sigInfo
	activeSig := 0
	// Parameter offsets count in the negotiated position unit.
	params2 := func(label string, offs [][2]int) []map[string]any {
		out := []map[string]any{}
		for _, o := range offs {
			out = append(out, map[string]any{"label": []int{ix.units(label[:o[0]]), ix.units(label[:o[1]])}})
		}
		return out
	}
	doc := func(text string) map[string]any {
		if text == "" {
			return nil
		}
		return map[string]any{"kind": "markdown", "value": text}
	}
	switch tg.kind {
	case tFunc:
		prefix := ""
		if tg.mod != nil {
			prefix = tg.prefix + "."
		}
		label, offs := methodLabel(prefix, tg.m)
		sigs = append(sigs, sigInfo{Label: label, Documentation: doc(s.docblock(tg.m)), Parameters: params2(label, offs)})
	case tLibFunc:
		found := false
		for k, sig := range libsig.Lookup(tg.lib, tg.name) {
			label, offs := libSigLabel(tg.prefix, tg.name, sig)
			sigs = append(sigs, sigInfo{Label: label, Documentation: doc(librarySummary(tg.lib, tg.name)), Parameters: params2(label, offs)})
			if !found && sig.Accepts(active+1) {
				activeSig, found = k, true
			}
		}
	default:
		return nil, nil
	}
	activeParam := active
	if tg.kind == tFunc && tg.m.FuncVariadic() {
		activeParam = min(activeParam, len(tg.m.Params)-1)
	}
	if tg.kind == tLibFunc {
		sig := libsig.Lookup(tg.lib, tg.name)[activeSig]
		if n := len(sig.Params); n > 0 && sig.Params[n-1].Variadic && activeParam >= n {
			activeParam = n - 1
		}
	}
	return map[string]any{"signatures": sigs, "activeSignature": activeSig, "activeParameter": activeParam}, nil
}

// beforeTypeArgs returns the index of the token before the type arguments that
// end at toks[k] (`f` for the `]` of `f[list of int](`), k when none end there.
func beforeTypeArgs(toks []lexer.Token, k int) int {
	if k < 0 || toks[k].Type != lexer.TOKEN_RBRACKET {
		return k
	}
	depth := 0
	for ; k >= 0; k-- {
		switch toks[k].Type {
		case lexer.TOKEN_RBRACKET:
			depth++
		case lexer.TOKEN_LBRACKET:
			if depth--; depth == 0 {
				return k - 1
			}
		}
	}
	return -1
}

// fieldSig is a struct or variant field as declared: `name as T`, with
// ` init DEFAULT` when it declares a default.
func fieldSig(f parser.StructField) string {
	if f.DefaultText != "" {
		return f.Name + " as " + f.Type.String() + " init " + f.DefaultText
	}
	return f.Name + " as " + f.Type.String()
}
