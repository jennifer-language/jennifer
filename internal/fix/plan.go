// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fix

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// Site is one use of a deprecated API with a rule: a qualified call (Call), a
// field named in a struct literal (Lit and Field, its index), or a field read
// or set through a value of the struct's type (Access).
type Site struct {
	Rule   *Rule
	Prefix string // the namespace the call or literal is written with
	Call   *parser.QualifiedCallExpr
	// Ref is the function named as a value (`def f as func init
	// json.decodeWith;`), where Call is nil.
	Ref    *parser.QualifiedConstRefExpr
	Lit    *parser.StructLit
	Field  int
	Access *parser.FieldAccessExpr
	// Method and Param name a function parameter the site renames
	// (ShadowingParam, M32.25).
	Method *parser.MethodDef
	Param  int
	// InString marks a site inside an interpolation slot of a cooked string.
	InString bool
	// InWhen marks a site inside a `when` value, where a struct literal must
	// stand in parentheses: a bare `{` opens the arm's body.
	InWhen bool
}

// Node is the site's AST node, for its position.
func (s Site) Node() parser.Node {
	switch {
	case s.Call != nil:
		return s.Call
	case s.Ref != nil:
		return s.Ref
	case s.Lit != nil:
		return s.Lit
	case s.Method != nil:
		return s.Method
	}
	return s.Access
}

// Pos is the site's anchor: the call, the field name, or the access.
func (s Site) Pos() (int, int) {
	if s.Lit != nil {
		f := s.Lit.Fields[s.Field]
		return f.Line, f.Col
	}
	if s.Method != nil {
		p := s.Method.Params[s.Param]
		return p.Line, p.Col
	}
	return s.Node().Pos()
}

// Env is what a rewrite needs to know about the file beyond the site: the
// prefix each builtin library is in scope under, the value of each
// integer constant declared at top level, and the program.
type Env struct {
	Libs      map[string]string // library name -> prefix ("" or absent: not in scope)
	IntConsts map[string]int64
	// Prog is the analyzed program, for a rule that must look past its site
	// (planAttach); nil when not known.
	Prog *parser.Program
}

// Edit replaces the bytes [Start, End) of a source with Text.
type Edit struct {
	Start, End int
	Text       string
}

// Source is a file's text with its line index; positions are 1-based lines
// and 1-based columns in runes, as the parser records them. Line 1 starts after
// a leading BOM, which the lexer drops.
type Source struct {
	Text  string
	lines []int // byte offset of each line's start
}

// bom is the byte order mark a UTF-8 file may start with.
const bom = "\uFEFF"

// NewSource indexes text.
func NewSource(text string) *Source {
	s := &Source{Text: text, lines: []int{0}}
	if strings.HasPrefix(text, bom) {
		s.lines[0] = len(bom)
	}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			s.lines = append(s.lines, i+1)
		}
	}
	return s
}

// Offset converts a line and rune column to a byte offset.
func (s *Source) Offset(line, col int) (int, error) {
	if line < 1 || line > len(s.lines) || col < 1 {
		return 0, fmt.Errorf("position %d:%d is outside the file", line, col)
	}
	off := s.lines[line-1]
	for c := 1; c < col; c++ {
		if off >= len(s.Text) || s.Text[off] == '\n' {
			return 0, fmt.Errorf("position %d:%d is past the end of its line", line, col)
		}
		_, w := utf8.DecodeRuneInString(s.Text[off:])
		off += w
	}
	return off, nil
}

// span returns a node's byte range [start, end).
func (s *Source) span(n parser.Node) (int, int, error) {
	sl, sc := n.Start()
	el, ec := n.End()
	a, err := s.Offset(sl, sc)
	if err != nil {
		return 0, 0, err
	}
	b, err := s.Offset(el, ec)
	if err != nil {
		return 0, 0, err
	}
	if b <= a {
		return 0, 0, fmt.Errorf("node at %d:%d has no source range", sl, sc)
	}
	return a, b, nil
}

// errUnplaceable wraps the reason a site cannot be rewritten.
type errUnplaceable struct{ reason string }

func (e *errUnplaceable) Error() string { return e.reason }

func unplaceable(format string, args ...any) error {
	return &errUnplaceable{fmt.Sprintf(format, args...)}
}

// planCtx is one site being planned.
type planCtx struct {
	src  *Source
	site Site
	env  *Env
	p    string // the prefix
}

// Plan computes the edits that rewrite one site. An error is the reason the
// site cannot be placed; it is listed, never guessed around.
func Plan(src *Source, site Site, env *Env) ([]Edit, error) {
	if site.InString {
		return nil, unplaceable("inside a string interpolation; rewrite it by hand")
	}
	if env == nil {
		env = &Env{}
	}
	c := &planCtx{src: src, site: site, env: env, p: site.Prefix}
	r := site.Rule
	if site.Call != nil && !r.Shape && r.Arity > 0 && len(site.Call.Args) != r.Arity {
		return nil, unplaceable("`%s.%s` takes %d arguments, this call passes %d", c.p, r.Name, r.Arity, len(site.Call.Args))
	}
	if site.Ref != nil && r.Kind != KindRename {
		return nil, unplaceable("`%s.%s` is used as a function value, and its replacement is called differently: %s", c.p, r.Name, strings.ReplaceAll(r.To, "{p}", c.p))
	}
	return r.plan(c)
}

// text returns a node's source text.
func (c *planCtx) text(n parser.Node) (string, error) {
	a, b, err := c.src.span(n)
	if err != nil {
		return "", err
	}
	return c.src.Text[a:b], nil
}

// calleeEdit renames the function the site calls or names as a value,
// checking the source spells it `prefix.name` where the parser put it.
func (c *planCtx) calleeEdit(to string) (Edit, error) {
	var name string
	if c.site.Ref != nil {
		name = c.site.Ref.Name
	} else {
		name = c.site.Call.Callee
	}
	a, _, err := c.src.span(c.site.Node())
	if err != nil {
		return Edit{}, err
	}
	head := c.p + "." + name
	if !strings.HasPrefix(c.src.Text[a:], head) {
		return Edit{}, unplaceable("the function is not written `%s` at its position", head)
	}
	start := a + len(c.p) + 1
	return Edit{start, start + len(name), to}, nil
}

// noComment refuses a stretch of source an edit drops or moves that holds a
// comment: outside the arguments a `#` or `/*` can only start one.
func (c *planCtx) noComment(a, b int) error {
	gap := c.src.Text[a:b]
	if strings.Contains(gap, "#") || strings.Contains(gap, "/*") {
		return unplaceable("a comment inside the call would be lost; rewrite it by hand")
	}
	return nil
}

// closeParen returns the offset of the call's `)`, which must follow the last
// argument with only blanks and a trailing comma between.
func (c *planCtx) closeParen() (int, error) {
	call := c.site.Call
	_, b, err := c.src.span(call)
	if err != nil {
		return 0, err
	}
	if c.src.Text[b-1] != ')' {
		return 0, unplaceable("the call does not end in `)` where the parser put it")
	}
	return b - 1, nil
}

func planRename(to string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		e, err := c.calleeEdit(to)
		if err != nil {
			return nil, err
		}
		return []Edit{e}, nil
	}
}

// wrapLast renames the call and wraps its last argument in before ... after.
func (c *planCtx) wrapLast(to, before, after string) ([]Edit, error) {
	e, err := c.calleeEdit(to)
	if err != nil {
		return nil, err
	}
	args := c.site.Call.Args
	a, b, err := c.src.span(args[len(args)-1])
	if err != nil {
		return nil, err
	}
	return []Edit{e, {a, a, before}, {b, b, after}}, nil
}

// planDropLast renames the call and drops its last argument with the comma
// before it.
func planDropLast(to string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		e, err := c.calleeEdit(to)
		if err != nil {
			return nil, err
		}
		args := c.site.Call.Args
		if len(args) < 2 {
			return nil, unplaceable("`%s.%s` has no argument to drop", c.p, c.site.Rule.Name)
		}
		_, a, err := c.src.span(args[len(args)-2])
		if err != nil {
			return nil, err
		}
		_, b, err := c.src.span(args[len(args)-1])
		if err != nil {
			return nil, err
		}
		if err := c.noComment(a, b); err != nil {
			return nil, err
		}
		return []Edit{e, {a, b, ""}}, nil
	}
}

// literal is the edits that make a struct literal of the site, in parentheses
// where they are needed.
func (c *planCtx) literal(edits ...Edit) ([]Edit, error) {
	if !c.site.InWhen {
		return edits, nil
	}
	a, _, err := c.src.span(c.site.Node())
	if err != nil {
		return nil, err
	}
	first, last := &edits[0], &edits[len(edits)-1]
	first.Text = "(" + c.src.Text[a:first.Start] + first.Text
	first.Start = a
	last.Text += ")"
	return edits, nil
}

// planLiteral replaces a call without arguments by an empty literal of the
// module's struct typ: `barcode.defaults()` becomes `barcode.Options{}`.
func planLiteral(typ string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		if n := len(c.site.Call.Args); n != 0 {
			return nil, unplaceable("`%s.%s` takes no arguments, this call passes %d", c.p, c.site.Rule.Name, n)
		}
		e, err := c.calleeEdit(typ)
		if err != nil {
			return nil, err
		}
		end, err := c.closeParen()
		if err != nil {
			return nil, err
		}
		if err := c.noComment(e.End, end); err != nil {
			return nil, err
		}
		return c.literal(e, Edit{e.End, end + 1, "{}"})
	}
}

// maxNameLen is the longest identifier the lexer reads.
const maxNameLen = 64

// planRenameParam renames a function parameter that shares a global's name
// (M32.25) to `<name>Arg`, or `<name>Arg2`, ... when that word already occurs
// in the file: the parameter and each `$name` in the body, read or assigned
// (`$name = ...` included). With no shadowing in
// the body, every such reference is the parameter. A parameter not written
// in lowerCamelCase (a constant-style name, read bare) is left to a person.
func planRenameParam(c *planCtx) ([]Edit, error) {
	m := c.site.Method
	p := m.Params[c.site.Param]
	if p.Name == "" || p.Name[0] < 'a' || p.Name[0] > 'z' {
		return nil, unplaceable("parameter `%s` is not a lowerCamelCase name; rename it by hand", p.Name)
	}
	name := p.Name + "Arg"
	for n := 2; wordIn(c.src.Text, name); n++ {
		name = fmt.Sprintf("%sArg%d", p.Name, n)
	}
	if len(name) > maxNameLen {
		return nil, unplaceable("parameter `%s` renamed to `%s` is longer than %d characters; rename it by hand", p.Name, name, maxNameLen)
	}
	at, err := c.src.Offset(p.Line, p.Col)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(c.src.Text[at:], p.Name) {
		return nil, unplaceable("parameter `%s` is not written where the parser put it", p.Name)
	}
	edits := []Edit{{at, at + len(p.Name), name}}
	if e, ok := docParamEdit(c.src, m, p.Name, name); ok {
		edits = append(edits, e)
	}
	seen := map[int]bool{}
	var bad error
	parser.Inspect(m.Body, func(n parser.Node) bool {
		if bad != nil {
			return false
		}
		// A read, and a write that names the binding bare (`$n = ...`,
		// which the parser keeps as a name, not a VarExpr).
		var ref parser.Node
		switch v := n.(type) {
		case *parser.VarExpr:
			if v.Name == p.Name {
				ref = v
			}
		case *parser.AssignStmt:
			if v.VarName == p.Name {
				ref = v
			}
		}
		if ref == nil {
			return true
		}
		line, col := ref.Pos()
		o, err := c.src.Offset(line, col)
		if err != nil {
			bad = err
			return false
		}
		if !strings.HasPrefix(c.src.Text[o:], "$"+p.Name) {
			bad = unplaceable("a use of `$%s` is not written where the parser put it", p.Name)
			return false
		}
		if !seen[o] {
			seen[o] = true
			edits = append(edits, Edit{o + 1, o + 1 + len(p.Name), name})
		}
		return true
	})
	if bad != nil {
		return nil, bad
	}
	return edits, nil
}

// docParamEdit renames `@param old` in the docblock right above the function
// (`/** ... */`, then only blanks and an `export` before `func`), so the docs
// check keeps matching the declaration.
func docParamEdit(src *Source, m *parser.MethodDef, old, name string) (Edit, bool) {
	line, col := m.Pos()
	at, err := src.Offset(line, col)
	if err != nil {
		return Edit{}, false
	}
	head := strings.TrimRight(src.Text[:at], " \t\r\n")
	head = strings.TrimSuffix(head, "export")
	head = strings.TrimRight(head, " \t\r\n")
	if !strings.HasSuffix(head, "*/") {
		return Edit{}, false
	}
	open := strings.LastIndex(head, "/**")
	if open < 0 {
		return Edit{}, false
	}
	doc := head[open:]
	tag := "@param " + old
	for i := 0; ; {
		j := strings.Index(doc[i:], tag)
		if j < 0 {
			return Edit{}, false
		}
		end := i + j + len(tag)
		if end == len(doc) || doc[end] == ' ' || doc[end] == '\t' || doc[end] == '\n' || doc[end] == '\r' {
			o := open + i + j + len("@param ")
			return Edit{o, o + len(old), name}, true
		}
		i = end
	}
}

// wordIn reports whether w occurs in text as a whole identifier.
func wordIn(text, w string) bool {
	isIdent := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	for i := 0; ; {
		j := strings.Index(text[i:], w)
		if j < 0 {
			return false
		}
		a, b := i+j, i+j+len(w)
		if (a == 0 || !isIdent(text[a-1])) && (b == len(text) || !isIdent(text[b])) {
			return true
		}
		i = a + 1
	}
}

func planDialect(to string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		return c.wrapLast(to, c.p+".dialect(", ")")
	}
}

// planOptions moves the trailing argument into field of an opts literal. A
// literal "" meant the default, which the field now declares (M32.12) and
// refuses when written out: that argument is dropped instead.
func planOptions(to, opts, field string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		args := c.site.Call.Args
		if s, ok := args[len(args)-1].(*parser.StringLit); ok && s.Value == "" && len(args) >= 2 {
			return planDropLast(to)(c)
		}
		return c.wrapLast(to, c.p+"."+opts+"{"+field+": ", "}")
	}
}

// planReadAll moves readAll's cap into net.ReadOptions. A negative cap meant
// none, which ReadOptions spells math.MAX_INT (a negative maxBytes throws), so
// the cap must be a literal or an integer constant whose sign is known.
func planReadAll(c *planCtx) ([]Edit, error) {
	arg := c.site.Call.Args[1]
	v, ok := c.intValue(arg)
	if !ok {
		return nil, unplaceable("the cap is not an integer literal or constant, and a negative cap (none) becomes `math.MAX_INT`; rewrite it by hand")
	}
	if v >= 0 {
		return c.wrapLast("readAll", c.p+".ReadOptions{maxBytes: ", "}")
	}
	m := c.env.Libs["math"]
	if m == "" {
		return nil, unplaceable("a negative cap (none) becomes `math.MAX_INT`, and the file has no `use math;`")
	}
	e, err := c.calleeEdit("readAll")
	if err != nil {
		return nil, err
	}
	a, b, err := c.src.span(arg)
	if err != nil {
		return nil, err
	}
	return []Edit{e, {a, b, c.p + ".ReadOptions{maxBytes: " + m + ".MAX_INT}"}}, nil
}

// intValue is the value of an integer literal, a negated one, or a top-level
// integer constant.
func (c *planCtx) intValue(e parser.Expr) (int64, bool) {
	switch n := e.(type) {
	case *parser.IntLit:
		return n.Value, true
	case *parser.UnaryExpr:
		if lit, ok := n.Operand.(*parser.IntLit); ok && n.Op == parser.OpNeg {
			return -lit.Value, true
		}
	case *parser.ConstRefExpr:
		v, ok := c.env.IntConsts[n.Name]
		return v, ok
	}
	return 0, false
}

// planCalendar turns `ical.calendarWith(prodid)` into the literal
// `ical.Calendar{prodid: prodid}` (a bundled module's literal may leave out
// the empty lists).
func planCalendar(c *planCtx) ([]Edit, error) {
	call := c.site.Call
	a, _, err := c.src.span(call)
	if err != nil {
		return nil, err
	}
	if _, err := c.calleeEdit(""); err != nil {
		return nil, err
	}
	argA, argB, err := c.src.span(call.Args[0])
	if err != nil {
		return nil, err
	}
	cp, err := c.closeParen()
	if err != nil {
		return nil, err
	}
	if err := c.noComment(a, argA); err != nil {
		return nil, err
	}
	if err := c.noComment(argB, cp); err != nil {
		return nil, err
	}
	return c.literal(Edit{a, argA, c.p + ".Calendar{prodid: "}, Edit{argB, cp + 1, "}"})
}

// planAppendFlagged swaps appendWith's flags and message into appendFlagged's
// order. The swap changes which argument is evaluated first (swapSafe).
func planAppendFlagged(c *planCtx) ([]Edit, error) {
	e, err := c.calleeEdit("appendFlagged")
	if err != nil {
		return nil, err
	}
	flags, msg := c.site.Call.Args[2], c.site.Call.Args[3]
	if !swapSafe(flags, msg) {
		return nil, unplaceable("swapping the flags and the message would change the order their calls run in; rewrite it by hand")
	}
	fa, fb, err := c.src.span(flags)
	if err != nil {
		return nil, err
	}
	ma, mb, err := c.src.span(msg)
	if err != nil {
		return nil, err
	}
	if err := c.noComment(fb, ma); err != nil {
		return nil, err
	}
	return []Edit{e, {fa, fb, c.src.Text[ma:mb]}, {ma, mb, c.src.Text[fa:fb]}}, nil
}

// planHeaders turns `x.clientWith(endpoint, {"A": a, "B": b})` into
// `x.withHeader(x.withHeader(x.client(endpoint), "A", a), "B", b)`: the
// headers must be a map literal, and with two or more their names must be
// string literals that differ in more than letter case (withHeader replaces
// a header of the same name in any case, the map kept both).
func planHeaders(base string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		call := c.site.Call
		if _, err := c.calleeEdit(""); err != nil {
			return nil, err
		}
		m, ok := call.Args[1].(*parser.MapLit)
		if !ok {
			return nil, unplaceable("the headers are not a map literal; call `%s.withHeader` per header by hand", c.p)
		}
		a, b, err := c.src.span(call)
		if err != nil {
			return nil, err
		}
		pieces := []parser.Node{call.Args[0]}
		seen := map[string]bool{}
		for i, k := range m.Keys {
			pieces = append(pieces, k, m.Values[i])
			if len(m.Keys) < 2 {
				continue
			}
			lit, ok := k.(*parser.StringLit)
			if !ok {
				return nil, unplaceable("a header name is not a string literal; call `%s.withHeader` per header by hand", c.p)
			}
			low := strings.ToLower(lit.Value)
			if seen[low] {
				return nil, unplaceable("two headers differ only in letter case, which withHeader would merge")
			}
			seen[low] = true
		}
		texts := make([]string, len(pieces))
		at := a
		for i, n := range pieces {
			pa, pb, err := c.src.span(n)
			if err != nil {
				return nil, err
			}
			if pa < at {
				return nil, unplaceable("the call's parts are out of source order")
			}
			if err := c.noComment(at, pa); err != nil {
				return nil, err
			}
			texts[i], at = c.src.Text[pa:pb], pb
		}
		if err := c.noComment(at, b); err != nil {
			return nil, err
		}
		out := c.p + "." + base + "(" + texts[0] + ")"
		for i := 1; i < len(texts); i += 2 {
			out = c.p + ".withHeader(" + out + ", " + texts[i] + ", " + texts[i+1] + ")"
		}
		return []Edit{{a, b, out}}, nil
	}
}

// planMqttConnect folds connectWith's will and clean-session flag into the
// options literal: `x.connect(x.Options{..., will: w, resumeSession: ...})`.
// The options must be an `Options` literal that sets neither field yet.
func planMqttConnect(c *planCtx) ([]Edit, error) {
	call := c.site.Call
	e, err := c.calleeEdit("connect")
	if err != nil {
		return nil, err
	}
	lit, ok := call.Args[0].(*parser.StructLit)
	if !ok || lit.NS != c.p || lit.Name != "Options" || lit.Enum != "" || lit.Bare {
		return nil, unplaceable("the options are not a `%s.Options{...}` literal; set `will` and `resumeSession` on them and call `%s.connect` by hand", c.p, c.p)
	}
	for _, f := range lit.Fields {
		if f.Name == "will" || f.Name == "resumeSession" {
			return nil, unplaceable("the options literal already sets `%s`, which connectWith overrides", f.Name)
		}
	}
	willText, err := c.text(call.Args[1])
	if err != nil {
		return nil, err
	}
	fields := ", will: " + willText
	switch clean := call.Args[2].(type) {
	case *parser.BoolLit:
		if !clean.Value {
			fields += ", resumeSession: true"
		}
	default:
		t, err := c.text(clean)
		if err != nil {
			return nil, err
		}
		if !simpleOperand(clean) {
			t = "(" + t + ")"
		}
		fields += ", resumeSession: not " + t
	}
	// Insert after the last field, or just inside `{` of an empty literal.
	la, lb, err := c.src.span(lit)
	if err != nil {
		return nil, err
	}
	at := 0
	if n := len(lit.Fields); n > 0 {
		_, at, err = c.src.span(lit.Fields[n-1].Expr)
		if err != nil {
			return nil, err
		}
	} else {
		brace := strings.IndexByte(c.src.Text[la:lb], '{')
		if brace < 0 {
			return nil, unplaceable("the options literal has no `{` where the parser put it")
		}
		at = la + brace + 1
		fields = strings.TrimPrefix(fields, ", ")
	}
	wa, wb, err := c.src.span(call.Args[1])
	if err != nil {
		return nil, err
	}
	ca, lastB, err := c.src.span(call.Args[2])
	if err != nil {
		return nil, err
	}
	if err := c.noComment(lb, wa); err != nil {
		return nil, err
	}
	if err := c.noComment(wb, ca); err != nil {
		return nil, err
	}
	return []Edit{e, {at, at, fields}, {lb, lastB, ""}}, nil
}

func planFieldRename(to string) func(*planCtx) ([]Edit, error) {
	return func(c *planCtx) ([]Edit, error) {
		if c.site.Lit != nil {
			for _, f := range c.site.Lit.Fields {
				if f.Name == to {
					return nil, unplaceable("the literal sets `%s` too; remove `%s` by hand", to, c.site.Rule.Field)
				}
			}
		}
		a, err := c.fieldNameAt()
		if err != nil {
			return nil, err
		}
		return []Edit{{a, a + len(c.site.Rule.Field), to}}, nil
	}
}

// fieldNameAt finds the deprecated field's name in the source: the literal
// entry's name, or the last name of an access.
func (c *planCtx) fieldNameAt() (int, error) {
	name := c.site.Rule.Field
	var at int
	if c.site.Lit != nil {
		f := c.site.Lit.Fields[c.site.Field]
		a, err := c.src.Offset(f.Line, f.Col)
		if err != nil {
			return 0, err
		}
		at = a
	} else {
		_, b, err := c.src.span(c.site.Access)
		if err != nil {
			return 0, err
		}
		at = b - len(name)
	}
	if at < 0 || !strings.HasPrefix(c.src.Text[at:], name) {
		return 0, unplaceable("the field is not written `%s` at its position", name)
	}
	return at, nil
}

// planTLSField moves websocket.Options' caCert / skipVerify into tlsOptions.
// An access becomes `.tlsOptions.caCert`. In a literal, the first deprecated
// field becomes `tlsOptions: net.TLSOptions{...}` holding them all and the
// others go; every site of one literal plans the same edits.
func planTLSField(c *planCtx) ([]Edit, error) {
	if c.site.Access != nil {
		a, err := c.fieldNameAt()
		if err != nil {
			return nil, err
		}
		return []Edit{{a, a, "tlsOptions."}}, nil
	}
	lit := c.site.Lit
	net := c.env.Libs["net"]
	if net == "" {
		return nil, unplaceable("`tlsOptions` is a `net.TLSOptions`, and the file has no `use net;`")
	}
	var moved []int
	for i, f := range lit.Fields {
		switch f.Name {
		case "tlsOptions":
			return nil, unplaceable("the literal sets `tlsOptions` and the deprecated `%s`; merge them by hand", lit.Fields[c.site.Field].Name)
		case "caCert", "skipVerify":
			moved = append(moved, i)
		}
	}
	// Every moved field after the first now runs before the fields between
	// it and the first.
	first := moved[0]
	for _, j := range moved[1:] {
		for i := first + 1; i < j; i++ {
			if !contains(moved, i) && !swapSafe(lit.Fields[i].Expr, lit.Fields[j].Expr) {
				return nil, unplaceable("moving the TLS fields would change the order the literal's calls run in; rewrite it by hand")
			}
		}
	}
	var inner []string
	for _, i := range moved {
		t, err := c.text(lit.Fields[i].Expr)
		if err != nil {
			return nil, err
		}
		inner = append(inner, lit.Fields[i].Name+": "+t)
	}
	var edits []Edit
	for k, i := range moved {
		f := lit.Fields[i]
		na, err := c.src.Offset(f.Line, f.Col)
		if err != nil {
			return nil, err
		}
		if !strings.HasPrefix(c.src.Text[na:], f.Name) {
			return nil, unplaceable("the field is not written `%s` at its position", f.Name)
		}
		_, eb, err := c.src.span(f.Expr)
		if err != nil {
			return nil, err
		}
		if k == 0 {
			edits = append(edits, Edit{na, eb, "tlsOptions: " + net + ".TLSOptions{" + strings.Join(inner, ", ") + "}"})
			continue
		}
		// Drop `, name: expr` from the end of the field before.
		_, pb, err := c.src.span(lit.Fields[i-1].Expr)
		if err != nil {
			return nil, err
		}
		if err := c.noComment(pb, na); err != nil {
			return nil, err
		}
		edits = append(edits, Edit{pb, eb, ""})
	}
	return edits, nil
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// swapSafe reports whether a and b may run in either order: neither runs any
// code, or one of them reads nothing a call in the other could change.
func swapSafe(a, b parser.Expr) bool {
	return inert(a) && inert(b) || constant(a) || constant(b)
}

// constant reports whether e is inert and reads no variable: its value is
// the same whenever it runs.
func constant(e parser.Expr) bool {
	reads := false
	if !inertExpr(e, &reads) {
		return false
	}
	return !reads
}

// inert reports whether evaluating e runs no code of the program's and has
// no effect: a literal, a variable, a constant, a field of one, or a list,
// map or struct literal, a string interpolation or a negation of those. A
// call elsewhere may still change a variable it reads (swapSafe).
func inert(e parser.Expr) bool {
	var reads bool
	return inertExpr(e, &reads)
}

// inertExpr is inert, setting *reads when e reads a variable.
func inertExpr(e parser.Expr, reads *bool) bool {
	inert := func(x parser.Expr) bool { return inertExpr(x, reads) }
	switch n := e.(type) {
	case *parser.VarExpr:
		*reads = true
		return true
	case *parser.IntLit, *parser.FloatLit, *parser.StringLit, *parser.BoolLit, *parser.NullLit,
		*parser.ConstRefExpr, *parser.QualifiedConstRefExpr:
		return true
	case *parser.FieldAccessExpr:
		return inert(n.Target)
	case *parser.UnaryExpr:
		return inert(n.Operand)
	case *parser.InterpStringExpr:
		for _, p := range n.Parts {
			if p.Expr != nil && !inert(p.Expr) {
				return false
			}
		}
		return true
	case *parser.ListLit:
		for _, x := range n.Elements {
			if !inert(x) {
				return false
			}
		}
		return true
	case *parser.MapLit:
		for i := range n.Keys {
			if !inert(n.Keys[i]) || !inert(n.Values[i]) {
				return false
			}
		}
		return true
	case *parser.StructLit:
		for _, f := range n.Fields {
			if !inert(f.Expr) {
				return false
			}
		}
		return true
	}
	return false
}

// simpleOperand reports whether `not` can take e's text without parentheses.
func simpleOperand(e parser.Expr) bool {
	switch e.(type) {
	case *parser.VarExpr, *parser.ConstRefExpr, *parser.FieldAccessExpr, *parser.BoolLit,
		*parser.CallExpr, *parser.QualifiedCallExpr:
		return true
	}
	return false
}

// Apply applies non-overlapping edits to text. Identical edits (two sites of
// one literal) count once; overlapping different edits are an error.
func Apply(text string, edits []Edit) (string, error) {
	es := append([]Edit(nil), edits...)
	sort.SliceStable(es, func(i, j int) bool {
		if es[i].Start != es[j].Start {
			return es[i].Start < es[j].Start
		}
		return es[i].End < es[j].End
	})
	var b strings.Builder
	at := 0
	var prev *Edit
	for i := range es {
		e := &es[i]
		if prev != nil && *prev == *e {
			continue
		}
		doubleInsert := prev != nil && e.Start == e.End && prev.Start == prev.End && e.Start == prev.Start
		if e.Start < at || doubleInsert {
			return "", errors.New("fix: overlapping edits")
		}
		b.WriteString(text[at:e.Start])
		b.WriteString(e.Text)
		at = e.End
		prev = e
	}
	b.WriteString(text[at:])
	return b.String(), nil
}

// IsUnplaceable reports whether err is a site's reason for not being placed
// (rather than a malformed position).
func IsUnplaceable(err error) bool {
	var u *errUnplaceable
	return errors.As(err, &u)
}
