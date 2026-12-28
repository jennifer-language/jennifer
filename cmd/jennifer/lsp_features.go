// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"encoding/json"
	"io"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/fix"
	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/lint"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// lsp_features.go answers the requests that need no name resolution:
// formatting, document symbols, semantic tokens and code actions.

type lspTextEdit struct {
	Range   lspRange `json:"range"`
	NewText string   `json:"newText"`
}

// minimalEdit is the one edit that turns old into new: the span between their
// common prefix and suffix, on character boundaries. nil when they are equal.
func minimalEdit(ix textIndex, old, new string) []lspTextEdit {
	if old == new {
		return []lspTextEdit{}
	}
	p := 0
	for p < len(old) && p < len(new) && old[p] == new[p] {
		p++
	}
	for p > 0 && (p < len(old) && !utf8.RuneStart(old[p]) || old[p-1] == '\r') {
		p--
	}
	sfx := 0
	for sfx < len(old)-p && sfx < len(new)-p && old[len(old)-1-sfx] == new[len(new)-1-sfx] {
		sfx++
	}
	for sfx > 0 && (!utf8.RuneStart(old[len(old)-sfx]) || old[len(old)-sfx] == '\n' && len(old)-sfx > 0 && old[len(old)-sfx-1] == '\r') {
		sfx--
	}
	sl, sc := ix.posAt(p)
	el, ec := ix.posAt(len(old) - sfx)
	return []lspTextEdit{{Range: ix.rangeOf(sl, sc, el, ec), NewText: new[p : len(new)-sfx]}}
}

// ---- Formatting ----

// formatting formats the whole document as `jennifer fmt` would.
func (s *lspServer) formatting(params json.RawMessage) (any, *rpcError) {
	var p struct{}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	formatted, err := formatText(d.text, d.path)
	if err != nil {
		return nil, reqFailed("%v", err)
	}
	return minimalEdit(s.index(d), d.text, formatted), nil
}

// formatText is `jennifer fmt` on a text: it refuses a text that does not lex
// or nests too deep, and a result whose tokens differ.
func formatText(text, path string) (string, error) {
	tokens, err := lexer.TokenizeWithFile(text, path)
	if err != nil {
		return "", err
	}
	if t, deep := tooDeepBracket(tokens); deep {
		return "", &lspPosError{t.Line, t.Col, "bracket nesting exceeds " + itoa(limits.MaxNestingDepth) + " levels"}
	}
	out := formatTokens(tokens)
	if !sameCodeTokens(text, out) {
		return "", &lspPosError{1, 1, "internal error: formatting would change the tokens (please report this)"}
	}
	return out, nil
}

type lspPosError struct {
	line, col int
	msg       string
}

func (e *lspPosError) Error() string { return itoa(e.line) + ":" + itoa(e.col) + ": " + e.msg }

// ---- Document symbols ----

type lspSymbol struct {
	Name           string      `json:"name"`
	Detail         string      `json:"detail,omitempty"`
	Kind           int         `json:"kind"`
	Range          lspRange    `json:"range"`
	SelectionRange lspRange    `json:"selectionRange"`
	Children       []lspSymbol `json:"children,omitempty"`
}

// Symbol kinds.
const (
	symModule     = 2
	symNamespace  = 3
	symField      = 8
	symEnum       = 10
	symFunction   = 12
	symVariable   = 13
	symConstant   = 14
	symEnumMember = 22
	symStruct     = 23
)

// documentSymbol lists the file's own declarations, in source order: what
// the recovering parse kept, so a file being typed still has its outline.
func (s *lspServer) documentSymbol(params json.RawMessage) (any, *rpcError) {
	var p struct{}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	an := s.analysis(d)
	ix := s.index(d)
	out := []lspSymbol{}
	for _, n := range topDecls(an.prog, an.real) {
		if sym, ok := declSymbol(an, ix, n); ok {
			out = append(out, sym)
		}
	}
	return out, nil
}

// topDecls returns prog's declarations in file, sorted by position.
func topDecls(prog *parser.Program, file string) []parser.Node {
	var out []parser.Node
	parser.Inspect(prog, func(n parser.Node) bool {
		if _, ok := n.(*parser.Program); ok {
			return true
		}
		if n.Filename() == file {
			out = append(out, n)
		}
		return false
	})
	sort.SliceStable(out, func(i, j int) bool {
		al, ac := out[i].Start()
		bl, bc := out[j].Start()
		return al < bl || (al == bl && ac < bc)
	})
	return out
}

func declSymbol(an *lspAnalysis, ix textIndex, n parser.Node) (lspSymbol, bool) {
	sym := lspSymbol{Range: ix.nodeRange(n)}
	sel := func(name string) lspRange {
		if r, ok := nameRange(an.code, ix, n, name); ok {
			return r
		}
		return lspRange{Start: sym.Range.Start, End: sym.Range.Start}
	}
	switch n := n.(type) {
	case *parser.MethodDef:
		sym.Name, sym.Kind, sym.Detail = n.Name, symFunction, methodSignature("", n)
		sym.SelectionRange = sel(n.Name)
	case *parser.StructDef:
		sym.Name, sym.Kind, sym.SelectionRange = n.Name, symStruct, sel(n.Name)
		for _, f := range n.Fields {
			r := ix.rangeOf(f.Line, f.Col, f.Line, f.Col+utf8.RuneCountInString(f.Name))
			sym.Children = append(sym.Children, lspSymbol{Name: f.Name, Kind: symField, Detail: typeText(f.Type), Range: r, SelectionRange: r})
		}
	case *parser.EnumDef:
		sym.Name, sym.Kind, sym.SelectionRange = n.Name, symEnum, sel(n.Name)
		for _, v := range n.Variants {
			r := ix.rangeOf(v.Line, v.Col, v.Line, v.Col+utf8.RuneCountInString(v.Name))
			sym.Children = append(sym.Children, lspSymbol{Name: v.Name, Kind: symEnumMember, Range: r, SelectionRange: r})
		}
	case *parser.DefineStmt:
		sym.Name, sym.Kind, sym.Detail = n.VarName, symVariable, typeText(n.VarType)
		if n.IsConst {
			sym.Kind = symConstant
		}
		sym.SelectionRange = sel(n.VarName)
	case *parser.ImportStmt:
		sym.Name, sym.Kind = n.Name, symNamespace
		if n.AsName != "" {
			sym.Detail = "as " + n.AsName
		}
		sym.SelectionRange = sym.Range
	case *parser.ModuleImportStmt:
		sym.Name, sym.Kind = n.Path, symModule
		if n.AsName != "" {
			sym.Detail = "as " + n.AsName
		}
		sym.SelectionRange = sym.Range
	default:
		return sym, false
	}
	return sym, true
}

// typeText renders a declared type; "" when there is none.
func typeText(t types.Type) string {
	if t.Kind == types.TypeInvalid {
		return ""
	}
	return t.String()
}

// nameRange finds the token spelling name at or after n's start (the name of
// a declaration) in toks.
func nameRange(toks []lexer.Token, ix textIndex, n parser.Node, name string) (lspRange, bool) {
	sl, sc := n.Start()
	t, ok := nameTokenAfter(toks, sl, sc, name)
	if !ok {
		return lspRange{}, false
	}
	return ix.rangeOf(t.Line, t.Col, t.EndLine, t.EndCol), true
}

// nameTokenAfter is the first token at or after (line, col) spelling name,
// within a short window (a declaration's name follows its keyword).
func nameTokenAfter(toks []lexer.Token, line, col int, name string) (lexer.Token, bool) {
	i := sort.Search(len(toks), func(i int) bool {
		t := toks[i]
		return t.Line > line || (t.Line == line && t.Col >= col)
	})
	for k := i; k < len(toks) && k < i+64; k++ {
		if toks[k].Lexeme == name && (toks[k].Type == lexer.TOKEN_IDENT || lexer.IsKeyword(toks[k].Type)) {
			return toks[k], true
		}
	}
	return lexer.Token{}, false
}

// ---- Semantic tokens ----

var semTokenTypes = []string{
	"namespace", "type", "struct", "enum", "enumMember", "function", "variable",
	"parameter", "property", "keyword", "comment", "string", "number", "operator",
}

const (
	semNamespace = iota
	semType
	semStruct
	semEnum
	semEnumMember
	semFunction
	semVariable
	semParameter
	semProperty
	semKeyword
	semComment
	semString
	semNumber
	semOperator
)

var semTokenModifiers = []string{"declaration", "readonly", "defaultLibrary", "documentation"}

const (
	modDeclaration = 1 << iota
	modReadonly
	modDefaultLibrary
	modDocumentation
)

// semSpan is one classified span of the text, in byte offsets.
type semSpan struct {
	start, end int
	typ, mods  int
}

// semanticTokens classifies the lexer's tokens, using the parse for what
// names are (a library prefix, a parameter, a struct or enum name).
func (s *lspServer) semanticTokens(params json.RawMessage) (any, *rpcError) {
	var p struct{}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	an := s.analysis(d)
	ix := s.index(d)
	spans := classify(an, ix, an.run.raw, newSemNames(an))
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	data := []int{}
	prevLine, prevChar := 0, 0
	lastEnd := -1
	for _, sp := range spans {
		if sp.start < lastEnd || sp.end <= sp.start {
			continue // overlapping or empty
		}
		lastEnd = sp.end
		// One entry per line the span covers (clients need not support
		// multi-line tokens).
		for a := sp.start; a < sp.end; {
			b := strings.IndexByte(d.text[a:sp.end], '\n')
			pieceEnd := sp.end
			if b >= 0 {
				pieceEnd = a + b
			}
			piece := strings.TrimSuffix(d.text[a:pieceEnd], "\r")
			if piece != "" {
				l, c := ix.posAt(a)
				pos := ix.toLSP(l, c)
				length := ix.units(piece)
				dl := pos.Line - prevLine
				dc := pos.Character
				if dl == 0 {
					dc -= prevChar
				}
				data = append(data, dl, dc, length, sp.typ, sp.mods)
				prevLine, prevChar = pos.Line, pos.Character
			}
			if b < 0 {
				break
			}
			a = pieceEnd + 1
		}
	}
	return map[string]any{"data": data}, nil
}

// semNames is what the parse says about the file's names.
type semNames struct {
	libs, mods, structs, enums, variants, funcs map[string]bool
	params                                      map[[2]int]bool // positions of parameter references
	consts                                      map[[2]int]bool
}

func newSemNames(an *lspAnalysis) *semNames {
	n := &semNames{libs: map[string]bool{}, mods: map[string]bool{}, structs: map[string]bool{}, enums: map[string]bool{},
		variants: map[string]bool{}, funcs: map[string]bool{}, params: map[[2]int]bool{}, consts: map[[2]int]bool{}}
	for _, im := range an.prog.Imports {
		n.libs[importPrefix(im)] = true
	}
	for _, mi := range an.prog.ModuleImports {
		if p, ok := modulePrefix(mi); ok {
			n.mods[p] = true
		}
	}
	for _, sd := range an.prog.Structs {
		n.structs[sd.Name] = true
	}
	for _, ed := range an.prog.Enums {
		n.enums[ed.Name] = true
		for _, v := range ed.Variants {
			n.variants[v.Name] = true
		}
	}
	for _, m := range an.prog.Methods {
		n.funcs[m.Name] = true
	}
	for _, u := range an.index().Uses {
		if u.Node.Filename() != an.real {
			continue
		}
		l, c := u.Node.Start()
		switch {
		case u.Binding.Kind == lint.BindParam:
			n.params[[2]int{l, c}] = true
		case u.Binding.Const:
			n.consts[[2]int{l, c}] = true
		}
	}
	return n
}

// classify turns tokens into spans. Interpolation slots are lexed and
// classified in place.
func classify(an *lspAnalysis, ix textIndex, raw []lexer.Token, names *semNames) []semSpan {
	var spans []semSpan
	add := func(t lexer.Token, typ, mods int) {
		a := ix.offset(t.Line, t.Col)
		b := ix.offset(t.EndLine, t.EndCol)
		if t.EndLine == 0 {
			return
		}
		spans = append(spans, semSpan{a, b, typ, mods})
	}
	// Context: what each open bracket belongs to.
	type ctx int
	const (
		ctxBlock ctx = iota
		ctxStruct
		ctxParams
		ctxParen
	)
	var stack []ctx
	top := func() ctx {
		if len(stack) == 0 {
			return ctxBlock
		}
		return stack[len(stack)-1]
	}
	var code []lexer.Token
	for _, t := range raw {
		if !isTriviaToken(t.Type) {
			code = append(code, t)
		}
	}
	ci := 0 // index in code of the next code token
	prevCode := func(k int) lexer.Token {
		if ci-1-k >= 0 && ci-1-k < len(code) {
			return code[ci-1-k]
		}
		return lexer.Token{}
	}
	nextCode := func() lexer.Token {
		if ci+1 < len(code) {
			return code[ci+1]
		}
		return lexer.Token{}
	}
	for _, t := range raw {
		switch t.Type {
		case lexer.TOKEN_COMMENT_LINE, lexer.TOKEN_COMMENT_SHEBANG:
			add(t, semComment, 0)
			continue
		case lexer.TOKEN_COMMENT_BLOCK:
			mods := 0
			if strings.HasPrefix(t.Lexeme, "/**") {
				mods = modDocumentation
			}
			add(t, semComment, mods)
			continue
		case lexer.TOKEN_BLANK_LINE, lexer.TOKEN_EOF:
			continue
		}
		prev, prev2, next := prevCode(0), prevCode(1), nextCode()
		switch t.Type {
		case lexer.TOKEN_INT, lexer.TOKEN_FLOAT:
			add(t, semNumber, 0)
		case lexer.TOKEN_STRING:
			add(t, semString, 0)
		case lexer.TOKEN_STRING_INTERP:
			spans = append(spans, interpSpans(an, ix, t, names)...)
		case lexer.TOKEN_VARREF:
			switch {
			case names.params[[2]int{t.Line, t.Col}]:
				add(t, semParameter, 0)
			default:
				add(t, semVariable, 0)
			}
		case lexer.TOKEN_LBRACE:
			switch {
			case prev.Type == lexer.TOKEN_IDENT && (prev2.Type == lexer.TOKEN_STRUCT || prev2.Type == lexer.TOKEN_ENUM):
				stack = append(stack, ctxStruct)
			default:
				stack = append(stack, ctxBlock)
			}
		case lexer.TOKEN_LPAREN:
			if prev.Type == lexer.TOKEN_IDENT && prev2.Type == lexer.TOKEN_FUNC {
				stack = append(stack, ctxParams)
			} else {
				stack = append(stack, ctxParen)
			}
		case lexer.TOKEN_RBRACE, lexer.TOKEN_RPAREN:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case lexer.TOKEN_IDENT:
			typ, mods := classifyName(t, prev, prev2, next, top() == ctxStruct, top() == ctxParams, names)
			add(t, typ, mods)
		default:
			if lexer.IsKeyword(t.Type) {
				if prev.Type == lexer.TOKEN_DOT || (next.Type == lexer.TOKEN_COLON && top() != ctxBlock) {
					// A keyword-spelled name: `json.map`, `Written{bytes: 0}`.
					typ, mods := classifyName(t, prev, prev2, next, top() == ctxStruct, top() == ctxParams, names)
					add(t, typ, mods)
				} else if isTypeKeyword(t.Type) || (t.Type == lexer.TOKEN_NULL && prev.Type == lexer.TOKEN_AS) {
					add(t, semType, 0)
				} else {
					add(t, semKeyword, 0)
				}
			} else if isOperatorToken(t.Type) {
				add(t, semOperator, 0)
			}
		}
		ci++
	}
	return spans
}

// classifyName classifies an identifier from its neighbours.
func classifyName(t, prev, prev2, next lexer.Token, inStruct, inParams bool, n *semNames) (int, int) {
	name := t.Lexeme
	upper := isConstName(name)
	capital := name != "" && unicode.IsUpper([]rune(name)[0])
	switch {
	case prev.Type == lexer.TOKEN_DOT:
		head := ""
		if prev2.Type == lexer.TOKEN_IDENT {
			head = prev2.Lexeme
		}
		switch {
		case next.Type == lexer.TOKEN_LPAREN:
			if n.libs[head] {
				return semFunction, modDefaultLibrary
			}
			return semFunction, 0
		case upper:
			if n.libs[head] {
				return semVariable, modReadonly | modDefaultLibrary
			}
			return semVariable, modReadonly
		case n.enums[head]:
			return semEnumMember, 0
		case capital:
			if n.libs[head] {
				return semStruct, modDefaultLibrary
			}
			return semType, 0
		case n.libs[head] && next.Type != lexer.TOKEN_DOT:
			return semFunction, modDefaultLibrary // a library function used as a value
		}
		return semProperty, 0
	case prev.Type == lexer.TOKEN_USE:
		return semNamespace, modDefaultLibrary
	case prev.Type == lexer.TOKEN_AS && (prev2.Type == lexer.TOKEN_IDENT || prev2.Type == lexer.TOKEN_STRING) && next.Type == lexer.TOKEN_SEMI:
		return semNamespace, 0 // `use x as y;`, `import "p" as y;`
	case next.Type == lexer.TOKEN_DOT:
		switch {
		case n.libs[name]:
			return semNamespace, modDefaultLibrary
		case n.mods[name]:
			return semNamespace, 0
		case n.enums[name]:
			return semEnum, 0
		}
		return semNamespace, 0
	case prev.Type == lexer.TOKEN_FUNC:
		return semFunction, modDeclaration
	case prev.Type == lexer.TOKEN_STRUCT:
		return semStruct, modDeclaration
	case prev.Type == lexer.TOKEN_ENUM:
		return semEnum, modDeclaration
	case prev.Type == lexer.TOKEN_DEFINE:
		return semVariable, modDeclaration
	case prev.Type == lexer.TOKEN_CONST:
		return semVariable, modDeclaration | modReadonly
	case (next.Type == lexer.TOKEN_AS || next.Type == lexer.TOKEN_QUESTION) && inParams:
		return semParameter, modDeclaration
	case next.Type == lexer.TOKEN_AS && inStruct:
		return semProperty, modDeclaration
	case next.Type == lexer.TOKEN_COLON && inStruct:
		return semProperty, 0
	case next.Type == lexer.TOKEN_LPAREN:
		if n.variants[name] && prev.Type == lexer.TOKEN_WHEN {
			return semEnumMember, 0
		}
		return semFunction, 0
	case upper:
		return semVariable, modReadonly
	case n.structs[name]:
		return semStruct, 0
	case n.enums[name]:
		return semEnum, 0
	case n.variants[name]:
		return semEnumMember, 0
	case inStruct && capital:
		return semEnumMember, modDeclaration
	case capital:
		return semType, 0
	case n.funcs[name]:
		return semFunction, 0
	}
	return semVariable, 0
}

// isConstName reports an all-uppercase constant name.
func isConstName(s string) bool {
	return parser.IsValidConstName(s) && strings.ToUpper(s) == s && strings.IndexFunc(s, unicode.IsLetter) >= 0
}

func isTypeKeyword(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_INT_TYPE, lexer.TOKEN_FLOAT_TYPE, lexer.TOKEN_STRING_TYPE, lexer.TOKEN_BOOL_TYPE,
		lexer.TOKEN_BYTES_TYPE, lexer.TOKEN_LIST, lexer.TOKEN_MAP, lexer.TOKEN_TASK:
		return true
	}
	return false
}

func isOperatorToken(t lexer.TokenType) bool {
	switch t {
	case lexer.TOKEN_ASSIGN, lexer.TOKEN_PLUS, lexer.TOKEN_MINUS, lexer.TOKEN_STAR, lexer.TOKEN_SLASH,
		lexer.TOKEN_PERCENT, lexer.TOKEN_DIV, lexer.TOKEN_LT, lexer.TOKEN_GT, lexer.TOKEN_LE, lexer.TOKEN_GE,
		lexer.TOKEN_EQ, lexer.TOKEN_NEQ, lexer.TOKEN_BIT_AND, lexer.TOKEN_BIT_OR, lexer.TOKEN_BIT_XOR,
		lexer.TOKEN_BIT_NOT, lexer.TOKEN_SHL, lexer.TOKEN_SHR, lexer.TOKEN_DOTDOT, lexer.TOKEN_ELLIPSIS:
		return true
	}
	return false
}

// interpSpans splits a cooked string with slots into its string pieces and
// the classified tokens of each slot's expression.
func interpSpans(an *lspAnalysis, ix textIndex, t lexer.Token, names *semNames) []semSpan {
	start := ix.offset(t.Line, t.Col)
	end := ix.offset(t.EndLine, t.EndCol)
	var out []semSpan
	cur := start
	for _, p := range t.Parts {
		if !p.IsExpr {
			continue
		}
		a := ix.offset(p.Line, p.Col)
		b := a + len(p.Text)
		if a < cur || b > end {
			continue
		}
		out = append(out, semSpan{cur, a, semString, 0})
		toks, err := lexer.TokenizeAt(p.Text, t.File, p.Line, p.Col)
		if err == nil {
			out = append(out, classify(an, ix, toks, names)...)
		}
		cur = b
	}
	out = append(out, semSpan{cur, end, semString, 0})
	return out
}

// ---- Code actions ----

type lspCodeAction struct {
	Title       string            `json:"title"`
	Kind        string            `json:"kind"`
	Diagnostics []lspDiagnostic   `json:"diagnostics,omitempty"`
	IsPreferred bool              `json:"isPreferred,omitempty"`
	Edit        *lspWorkspaceEdit `json:"edit,omitempty"`
}

type lspWorkspaceEdit struct {
	Changes map[string][]lspTextEdit `json:"changes"`
}

// codeAction offers `jennifer fix`'s rewrites: one per deprecated use in the
// requested range (raising the file's version pragma as fix does), and one
// that rewrites the whole file.
func (s *lspServer) codeAction(params json.RawMessage) (any, *rpcError) {
	var p struct {
		Range   lspRange `json:"range"`
		Context struct {
			Diagnostics []lspDiagnostic `json:"diagnostics"`
			Only        []string        `json:"only"`
		} `json:"context"`
	}
	d, e := s.docFor(params, &p)
	if e != nil {
		return nil, e
	}
	wantQuick, wantAll := true, true
	if len(p.Context.Only) > 0 {
		wantQuick, wantAll = false, false
		for _, k := range p.Context.Only {
			if k == "quickfix" || strings.HasPrefix("quickfix", k) {
				wantQuick = true
			}
			if k == "source.fixAll" || k == "source" || strings.HasPrefix("source.fixAll", k) {
				wantAll = true
			}
		}
	}
	out := []lspCodeAction{}
	an := s.analysis(d)
	if an.run.prog == nil || !an.run.checked {
		return out, nil // fix rewrites only a file that parses
	}
	ix := s.index(d)
	fx := &fixer{opts: fixOptions{mods: s.opts}, out: io.Discard, errw: io.Discard}
	floor, err := fixFloor(d.text, an.baseDir)
	if err != nil {
		return out, nil
	}
	inh := fx.inherited(an.real)
	analyze := func(text string) ([]fix.Site, *fix.Env, error) {
		return fx.analyze(text, an.real, an.baseDir, inh, true)
	}
	sites, env, err := analyze(d.text)
	if err != nil {
		return out, nil
	}
	l1, c1 := ix.fromLSP(p.Range.Start)
	l2, c2 := ix.fromLSP(p.Range.End)
	src := fix.NewSource(d.text)
	uri := d.uri
	if wantQuick {
		for _, site := range sites {
			line, col := site.Pos()
			sl, sc := site.Node().Start()
			el, ec := site.Node().End()
			if !rangesMeet(sl, sc, el, ec, l1, c1, l2, c2) {
				continue
			}
			if ok, _ := floor.Gate(site.Rule); !ok {
				continue
			}
			edits, err := fix.Plan(src, site, env)
			if err != nil {
				continue
			}
			text, err := fix.Apply(d.text, edits)
			if err != nil {
				continue
			}
			text, _, err = fixRaiseFloor(text, floor, []*fix.Rule{site.Rule})
			if err != nil {
				continue
			}
			act := lspCodeAction{
				Title: "Rewrite: " + site.Rule.Message(site.Prefix), Kind: "quickfix", IsPreferred: true,
				Edit: &lspWorkspaceEdit{Changes: map[string][]lspTextEdit{uri: minimalEdit(ix, d.text, text)}},
			}
			for _, dg := range p.Context.Diagnostics {
				dl, dc := ix.fromLSP(dg.Range.Start)
				if dl == line && dc == col {
					act.Diagnostics = append(act.Diagnostics, dg)
				}
			}
			out = append(out, act)
		}
	}
	if wantAll && len(sites) > 0 {
		res, err := fix.Rewrite(d.text, analyze, floor.Gate)
		if err == nil && len(res.Applied) > 0 {
			if text, _, err := fixRaiseFloor(res.Text, floor, res.Applied); err == nil && text != d.text {
				out = append(out, lspCodeAction{
					Title: "Rewrite every deprecated use (jennifer fix)", Kind: "source.fixAll",
					Edit: &lspWorkspaceEdit{Changes: map[string][]lspTextEdit{uri: minimalEdit(ix, d.text, text)}},
				})
			}
		}
	}
	return out, nil
}

// rangesMeet reports whether [a1, a2) and [b1, b2] (parser positions) meet.
func rangesMeet(al1, ac1, al2, ac2, bl1, bc1, bl2, bc2 int) bool {
	less := func(l1, c1, l2, c2 int) bool { return l1 < l2 || (l1 == l2 && c1 < c2) }
	return !less(al2, ac2, bl1, bc1) && !less(bl2, bc2, al1, ac1)
}
