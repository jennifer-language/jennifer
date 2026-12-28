// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// applyEdits applies non-overlapping protocol edits (UTF-16 positions) to text.
func applyEdits(t *testing.T, text string, edits []lspTextEdit) string {
	t.Helper()
	ix := textIndex{text: text, lines: lineStarts(text)}
	sort.Slice(edits, func(i, j int) bool {
		a, b := edits[i].Range.Start, edits[j].Range.Start
		return a.Line > b.Line || (a.Line == b.Line && a.Character > b.Character)
	})
	for _, e := range edits {
		sl, sc := ix.fromLSP(e.Range.Start)
		el, ec := ix.fromLSP(e.Range.End)
		a, b := ix.offset(sl, sc), ix.offset(el, ec)
		text = text[:a] + e.NewText + text[b:]
		ix = textIndex{text: text, lines: lineStarts(text)}
	}
	return text
}

func TestLSPFormatting(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "use io;\nfunc  f( a as int ) {\nio.printf( \"%v\", $a );\n}\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	edits := decode[[]lspTextEdit](t, c.request("textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "options": map[string]any{"tabSize": 4, "insertSpaces": true}}))
	got := applyEdits(t, src, edits)
	want, err := formatText(src, "a.j")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("formatted:\n%s\nwant:\n%s", got, want)
	}
	// A formatted text needs no edit; a text that does not lex is refused.
	c.change(uri, 2, want)
	if edits := decode[[]lspTextEdit](t, c.request("textDocument/formatting", map[string]any{"textDocument": map[string]any{"uri": uri}})); len(edits) != 0 {
		t.Errorf("edits on a formatted file: %+v", edits)
	}
	c.change(uri, 3, "def s as string init \"open;\n")
	if _, e := c.call("textDocument/formatting", map[string]any{"textDocument": map[string]any{"uri": uri}}); e == nil || e.Code != rpcRequestFailed {
		t.Errorf("formatting a text that does not lex: %+v", e)
	}
}

// symbolNames flattens a document's symbols to "name/child" strings.
func symbolNames(syms []lspSymbol) []string {
	var out []string
	for _, s := range syms {
		out = append(out, s.Name)
		for _, ch := range s.Children {
			out = append(out, s.Name+"/"+ch.Name)
		}
	}
	return out
}

func TestLSPDocumentSymbols(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "use io;\ndef const MAX as int init 3;\ndef struct Point { x as int, y as int };\n" +
		"def enum Shape { Dot, Circle { r as float } };\n" +
		"func area(s as Shape) as float {\n    return 0.0;\n}\n" +
		"func broken() {\n    def x as int init ;\n}\n" +
		"func after() {\n    io.printf(\"%v\", 1);\n}\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	syms := decode[[]lspSymbol](t, c.request("textDocument/documentSymbol", map[string]any{"textDocument": map[string]any{"uri": uri}}))
	got := strings.Join(symbolNames(syms), " ")
	want := "io MAX Point Point/x Point/y Shape Shape/Dot Shape/Circle area broken after"
	if got != want {
		t.Errorf("symbols = %q\nwant      %q", got, want)
	}
	for _, s := range syms {
		if s.Name == "area" {
			if s.SelectionRange.Start != (lspPosition{4, 5}) || s.Range.Start != (lspPosition{4, 0}) || s.Range.End != (lspPosition{6, 1}) {
				t.Errorf("area ranges: %+v", s)
			}
			if s.Detail != "func area(s as Shape) as float" {
				t.Errorf("area detail %q", s.Detail)
			}
		}
	}
}

// decodeTokens turns semantic token data into "text:type[+mods]" entries.
func decodeTokens(t *testing.T, text string, data []int) []string {
	t.Helper()
	lines := strings.Split(text, "\n")
	var out []string
	line, char := 0, 0
	for k := 0; k+4 < len(data); k += 5 {
		if data[k] > 0 {
			line += data[k]
			char = data[k+1]
		} else {
			char += data[k+1]
		}
		ix := textIndex{text: lines[line], lines: []int{0}}
		_, sc := ix.fromLSP(lspPosition{0, char})
		_, ec := ix.fromLSP(lspPosition{0, char + data[k+2]})
		r := []rune(lines[line])
		entry := string(r[sc-1:ec-1]) + ":" + semTokenTypes[data[k+3]]
		for b, m := range semTokenModifiers {
			if data[k+4]&(1<<b) != 0 {
				entry += "+" + m
			}
		}
		out = append(out, entry)
	}
	return out
}

func TestLSPSemanticTokens(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "/** Doc. */\nuse strings as str;\ndef struct P { x as int };\nfunc f(a as int) as string {\n" +
		"    # note\n    def p as P init P{x: $a};\n    return str.upper(\"v{$p.x}é\") + \"🙂\";\n}\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	res := decode[struct {
		Data []int `json:"data"`
	}](t, c.request("textDocument/semanticTokens/full", map[string]any{"textDocument": map[string]any{"uri": uri}}))
	got := strings.Join(decodeTokens(t, src, res.Data), " ")
	for _, want := range []string{
		"/** Doc. */:comment+documentation", "use:keyword", "strings:namespace+defaultLibrary", "str:namespace",
		"P:struct+declaration", "x:property+declaration", "int:type", "f:function+declaration",
		"a:parameter+declaration", "# note:comment", "p:variable+declaration", "x:property",
		"$a:parameter", "str:namespace+defaultLibrary", "upper:function+defaultLibrary",
		"\"v{:string", "$p:variable", "}é\":string", "\"🙂\":string", "+:operator",
	} {
		if !strings.Contains(" "+got+" ", " "+want+" ") {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
}

// ---- Hover, signature help, completion ----

func hoverText(t *testing.T, c *lspClient, uri string, p map[string]any) string {
	t.Helper()
	raw := c.request("textDocument/hover", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": p})
	if string(raw) == "null" {
		return ""
	}
	h := decode[struct {
		Contents struct {
			Value string `json:"value"`
		} `json:"contents"`
	}](t, raw)
	return h.Contents.Value
}

const navSrc = `use strings;
use io;

/**
 * Adds two numbers.
 * @param a the first
 */
func add(a as int, b as int) as int {
    return $a + $b;
}

def struct Point { x as int, label as string };

func show(p as Point) {
    def total as int init add($p.x, 2);
    io.printf("%s %d", strings.upper($p.label), $total);
}
`

func TestLSPHover(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	uri, _ := c.open(filepath.Join(dir, "a.j"), navSrc)
	cases := []struct {
		needle string
		n, off int
		want   []string
	}{
		{"add($p", 0, 1, []string{"func add(a as int, b as int) as int", "Adds two numbers.", "**@param** a the first"}},
		{"strings.upper", 0, 9, []string{"strings.upper(string) string", "Returns the string converted to upper case"}},
		{"$total)", 0, 2, []string{"def total as int"}},
		{"$p.label", 0, 4, []string{"(field of Point) label as string"}},
		{"Point)", 0, 1, []string{"def struct Point {", "x as int"}},
		{"$a + ", 0, 1, []string{"(parameter) a as int"}},
		{"use io", 0, 5, []string{"use io;"}},
	}
	for _, tc := range cases {
		got := hoverText(t, c, uri, lspPos(t, navSrc, tc.needle, tc.n, tc.off, false))
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("hover at %q: %q lacks %q", tc.needle, got, w)
			}
		}
	}
	if got := hoverText(t, c, uri, pos(1, 7)); got != "" {
		t.Errorf("hover on `;`: %q", got)
	}
}

func TestLSPSignatureHelp(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := navSrc + "func g() {\n    add(1, \n    strings.indexOf(\"a\", \"b\", \n}\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	type sigHelp struct {
		Signatures []struct {
			Label      string `json:"label"`
			Parameters []struct {
				Label [2]int `json:"label"`
			} `json:"parameters"`
		} `json:"signatures"`
		ActiveSignature int `json:"activeSignature"`
		ActiveParameter int `json:"activeParameter"`
	}
	h := decode[sigHelp](t, c.request("textDocument/signatureHelp", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "add(1, ", 0, 7, false)}))
	if len(h.Signatures) != 1 || h.Signatures[0].Label != "add(a as int, b as int) as int" || h.ActiveParameter != 1 {
		t.Fatalf("add: %+v", h)
	}
	p := h.Signatures[0].Parameters[1].Label
	if got := h.Signatures[0].Label[p[0]:p[1]]; got != "b as int" {
		t.Errorf("parameter 1 label = %q", got)
	}
	h = decode[sigHelp](t, c.request("textDocument/signatureHelp", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "\"b\", ", 0, 5, false)}))
	if len(h.Signatures) == 0 || h.Signatures[0].Label != "strings.indexOf(string, string, int?) int" || h.ActiveParameter != 2 {
		t.Errorf("strings.indexOf: %+v", h)
	}
}

// A generic function shows its type parameters, also for a call that names its
// type arguments.
func TestLSPGenericFunction(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "func sorted[T ordered](xs as list of T, n as int) as list of T {\n    return $xs;\n}\n" +
		"def a as list of int init sorted([1], 2);\ndef b as list of int init sorted[int]([], 3);\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	type sigHelp struct {
		Signatures []struct {
			Label string `json:"label"`
		} `json:"signatures"`
		ActiveParameter int `json:"activeParameter"`
	}
	const label = "sorted[T ordered](xs as list of T, n as int) as list of T"
	for _, at := range []string{"([1], 2", "([], 3"} {
		h := decode[sigHelp](t, c.request("textDocument/signatureHelp", map[string]any{
			"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, at, 0, len(at), false)}))
		if len(h.Signatures) != 1 || h.Signatures[0].Label != label || h.ActiveParameter != 1 {
			t.Errorf("%s: %+v", at, h)
		}
	}
}

// Every argument a variadic parameter collects highlights that parameter.
func TestLSPVariadicFunction(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "func f(a as int, ...xs as list of int) {\n    return;\n}\nf(1, 2, 3, 4);\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	h := decode[struct {
		Signatures []struct {
			Label string `json:"label"`
		} `json:"signatures"`
		ActiveParameter int `json:"activeParameter"`
	}](t, c.request("textDocument/signatureHelp", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "(1, 2, 3, 4", 0, 11, false)}))
	if len(h.Signatures) != 1 || h.Signatures[0].Label != "f(a as int, ...xs as list of int)" || h.ActiveParameter != 1 {
		t.Errorf("%+v", h)
	}
}

type completionList struct {
	Items []lspCompletionItem `json:"items"`
}

func completionLabels(t *testing.T, c *lspClient, uri string, p map[string]any) []string {
	t.Helper()
	l := decode[completionList](t, c.request("textDocument/completion", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": p}))
	var out []string
	for _, it := range l.Items {
		out = append(out, it.Label)
	}
	return out
}

func hasAll(got []string, want ...string) bool {
	set := map[string]bool{}
	for _, g := range got {
		set[g] = true
	}
	for _, w := range want {
		if !set[w] {
			return false
		}
	}
	return true
}

func TestLSPCompletion(t *testing.T) {
	dir := writeTemp(t, map[string]string{"geo.j": "export def struct Pt { x as int };\nexport def const ORIGIN as int init 0;\nexport func dist(a as Pt) as int {\n    return 0;\n}\nfunc hidden() {\n}\n"})
	c := startLSP(t, nil)
	// Each case is the file being typed: the line with the cursor does not
	// parse, the rest does.
	head := "use strings;\nimport \"./geo.j\";\ndef struct Point { x as int, label as string };\ndef enum Color { Red, Green };\n" +
		"func show(p as Point, count as int) {\n    def total as int init 1;\n"
	cases := []struct {
		line string
		want []string
		not  []string
	}{
		{"    io.printf(\"%v\", $", []string{"$p", "$count", "$total"}, nil},
		{"    io.printf(\"%v\", $to", []string{"$total"}, []string{"$p"}},
		{"    strings.up", []string{"upper"}, []string{"lower"}},
		{"    $p.", []string{"x", "label"}, nil},
		{"    geo.", []string{"dist", "Pt", "ORIGIN"}, []string{"hidden"}},
		{"    Color.", []string{"Red", "Green"}, nil},
		{"    sh", []string{"show"}, nil},
	}
	for k, tc := range cases {
		src := head + tc.line + "\n}\n"
		path := filepath.Join(dir, "c"+string(rune('a'+k))+".j")
		uri, _ := c.open(path, src)
		got := completionLabels(t, c, uri, lspPos(t, src, tc.line, 0, len(tc.line), false))
		if !hasAll(got, tc.want...) {
			t.Errorf("after %q: %v lacks %v", tc.line, got, tc.want)
		}
		for _, n := range tc.not {
			if hasAll(got, n) {
				t.Errorf("after %q: %v offers %q", tc.line, got, n)
			}
		}
	}
}

// ---- Definition across files ----

func definitionOf(t *testing.T, c *lspClient, uri string, p map[string]any) (lspLocation, bool) {
	t.Helper()
	raw := c.request("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": uri}, "position": p})
	if string(raw) == "null" {
		return lspLocation{}, false
	}
	return decode[lspLocation](t, raw), true
}

// Go to definition follows a call into an `import`ed module (local, from the
// system module dir, and a vendored deck), into an `include`d file, and to
// a local variable's `def`.
func TestLSPDefinitionAcrossFiles(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"proj/lib.j":                         "export func helper(a as int) as int {\n    return $a;\n}\n",
		"proj/part.inc.j":                    "func fromInclude() {\n}\n",
		"proj/vendor/acme/util/util.j":       "export def struct Box { v as int };\nexport func wrap(v as int) as Box {\n    return Box{v: $v};\n}\n",
		"proj/vendor/acme/util/deck.toml.no": "",
	})
	c := startLSP(t, nil)
	src := "use io;\nimport \"./lib.j\";\nimport \"@acme/util/\";\nimport \"csv.j\";\ninclude \"part.inc.j\";\n" +
		"def n as int init lib.helper(1);\nfromInclude();\ndef b as util.Box init util.wrap($n);\n" +
		"io.printf(\"%d %s\", $b.v, csv.format([[\"a\"]]));\n"
	main := filepath.Join(dir, "proj", "main.j")
	uri, diags := c.open(main, src)
	for _, d := range diags {
		if strings.HasPrefix(d.Code, "L00") {
			t.Fatalf("source error: %+v", d)
		}
	}
	mods, _ := filepath.Abs("../../modules")
	csvLine := 0
	csvSrc := readFileT(t, filepath.Join(mods, "csv.j"))
	for k, l := range strings.Split(csvSrc, "\n") {
		if strings.Contains(l, "func format(") {
			csvLine = k
			break
		}
	}
	cases := []struct {
		needle string
		off    int
		file   string
		line   int
	}{
		{"helper(1)", 0, filepath.Join(dir, "proj", "lib.j"), 0},
		{"fromInclude();", 0, filepath.Join(dir, "proj", "part.inc.j"), 0},
		{"wrap($n)", 0, filepath.Join(dir, "proj", "vendor", "acme", "util", "util.j"), 1},
		{"Box init", 0, filepath.Join(dir, "proj", "vendor", "acme", "util", "util.j"), 0},
		{"format([[", 0, filepath.Join(mods, "csv.j"), csvLine},
		{"$n)", 1, main, 5},
		{"v, csv", 0, filepath.Join(dir, "proj", "vendor", "acme", "util", "util.j"), 0},
		{"\"./lib.j\"", 1, filepath.Join(dir, "proj", "lib.j"), 0},
	}
	for _, tc := range cases {
		loc, ok := definitionOf(t, c, uri, lspPos(t, src, tc.needle, 0, tc.off, false))
		if !ok {
			t.Errorf("no definition for %q", tc.needle)
			continue
		}
		want := pathURI(realPathT(tc.file))
		if loc.URI != want || loc.Range.Start.Line != tc.line {
			t.Errorf("definition of %q = %s:%d, want %s:%d", tc.needle, loc.URI, loc.Range.Start.Line, want, tc.line)
		}
	}
}

// ---- References and rename ----

func TestLSPReferencesAndRename(t *testing.T) {
	dir := writeTemp(t, map[string]string{
		"part.inc.j": "func twice(n as int) as int {\n    return add($n, $n);\n}\n",
	})
	c := startLSP(t, nil)
	src := "include \"part.inc.j\";\n" + navSrc + "func h() {\n    def q as Point init Point{x: 1, label: \"a\"};\n    $q.x = twice($q.x);\n    show($q);\n}\nh();\n"
	path := filepath.Join(dir, "a.j")
	uri, _ := c.open(path, src)
	refs := func(needle string, off int) []lspLocation {
		t.Helper()
		return decode[[]lspLocation](t, c.request("textDocument/references", map[string]any{
			"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, needle, 0, off, false),
			"context": map[string]any{"includeDeclaration": true}}))
	}
	// A function: its declaration, the call in this file and the one in the include.
	got := refs("add($p", 1)
	if len(got) != 3 {
		t.Fatalf("references of add: %+v", got)
	}
	inInclude := 0
	for _, l := range got {
		if strings.HasSuffix(l.URI, "part.inc.j") {
			inInclude++
		}
	}
	if inInclude != 1 {
		t.Errorf("references of add in part.inc.j: %d", inInclude)
	}
	// A field: the declaration, two typed accesses, a literal field.
	if got := refs("x as int, label", 0); len(got) != 5 {
		t.Errorf("references of Point.x: %d %+v", len(got), got)
	}
	// Rename a local: every use, without the `$`.
	edit := decode[lspWorkspaceEdit](t, c.request("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "$q.x =", 0, 1, false), "newName": "pt"}))
	renamed := applyEdits(t, src, edit.Changes[uri])
	if strings.Contains(renamed, "$q") || strings.Count(renamed, "$pt") != 3 || !strings.Contains(renamed, "def pt as Point") {
		t.Errorf("rename q -> pt:\n%s", renamed)
	}
	// Rename a field through its declaration: the literal and the accesses follow.
	edit = decode[lspWorkspaceEdit](t, c.request("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "label as string", 0, 0, false), "newName": "name"}))
	renamed = applyEdits(t, src, edit.Changes[uri])
	if strings.Contains(renamed, "label") || !strings.Contains(renamed, "$p.name") || !strings.Contains(renamed, "name: \"a\"") {
		t.Errorf("rename label -> name:\n%s", renamed)
	}
	// Rename a function used from the include: both files change.
	edit = decode[lspWorkspaceEdit](t, c.request("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "func add", 0, 5, false), "newName": "plus"}))
	incURI := pathURI(realPathT(filepath.Join(dir, "part.inc.j")))
	if len(edit.Changes[uri]) != 2 || len(edit.Changes[incURI]) != 1 {
		t.Errorf("rename add -> plus: %+v", edit.Changes)
	}
	// Refused: a keyword, a taken name, a library function.
	for _, tc := range []struct {
		needle, name string
		off          int
	}{
		{"$q.x =", "if", 1},
		{"$q.x =", "p", 1}, // free here; but taken? no: q's scope has no p
		{"func add", "show", 5},
		{"strings.upper", "big", 9},
	} {
		_, e := c.call("textDocument/rename", map[string]any{
			"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, tc.needle, 0, tc.off, false), "newName": tc.name})
		if tc.name == "p" {
			if e != nil {
				t.Errorf("rename q -> p refused: %s", e.Message)
			}
			continue
		}
		if e == nil {
			t.Errorf("rename at %q to %q was not refused", tc.needle, tc.name)
		}
	}
	// prepareRename gives the name without the `$`.
	pr := decode[struct {
		Range       lspRange `json:"range"`
		Placeholder string   `json:"placeholder"`
	}](t, c.request("textDocument/prepareRename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, "$total)", 0, 3, false)}))
	if pr.Placeholder != "total" || pr.Range.End.Character-pr.Range.Start.Character != 5 {
		t.Errorf("prepareRename: %+v", pr)
	}
}

// ---- Code actions ----

func TestLSPCodeActions(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	src := "# pragma-jennifer-version: >=0.26.0\nuse io;\nuse decimal;\nio.printf(\"%v\", decimal.div(1, 3, 2));\n"
	uri, diags := c.open(filepath.Join(dir, "a.j"), src)
	var dep *lspDiagnostic
	for k := range diags {
		if diags[k].Code == "L302" {
			dep = &diags[k]
		}
	}
	if dep == nil {
		t.Fatalf("no L302 among %+v", diags)
	}
	acts := decode[[]lspCodeAction](t, c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "range": dep.Range,
		"context": map[string]any{"diagnostics": []any{dep}}}))
	var quick, all *lspCodeAction
	for k := range acts {
		switch acts[k].Kind {
		case "quickfix":
			quick = &acts[k]
		case "source.fixAll":
			all = &acts[k]
		}
	}
	if quick == nil || all == nil || len(quick.Diagnostics) != 1 {
		t.Fatalf("actions: %+v", acts)
	}
	for _, a := range []*lspCodeAction{quick, all} {
		got := applyEdits(t, src, a.Edit.Changes[uri])
		if !strings.Contains(got, "decimal.divRound(1, 3, 2)") || !strings.Contains(got, "# pragma-jennifer-version: >=0.29.0\n") {
			t.Errorf("%s:\n%s", a.Kind, got)
		}
	}
	// Nothing to offer on a file without deprecated uses.
	c.change(uri, 2, "use io;\nio.printf(\"%v\", 1);\n")
	acts = decode[[]lspCodeAction](t, c.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "range": lspRange{}, "context": map[string]any{"diagnostics": []any{}}}))
	if len(acts) != 0 {
		t.Errorf("actions on a clean file: %+v", acts)
	}
}

// ---- Positions ----

// Positions count UTF-16 units by default and UTF-8 bytes when negotiated:
// a name after a string with an astral character and accents is found at
// the same place either way, and diagnostics land on the right column.
func TestLSPPositionEncodings(t *testing.T) {
	dir := writeTemp(t, nil)
	src := "use io;\ndef s as string init \"äö🙂\"; def n as int init 1;\nio.printf(\"%s %d\", $s, $n);\nio.printf(\"🙂🙂\", 1 +);\n"
	for _, enc := range []string{"utf-16", "utf-8"} {
		utf8 := enc == "utf-8"
		init := map[string]any{"capabilities": map[string]any{"general": map[string]any{"positionEncodings": []string{enc}}}}
		c := startLSP(t, init)
		uri, diags := c.open(filepath.Join(dir, "a"+enc+".j"), src)
		// The parse error is at `)` after `1 +`.
		want := lspPos(t, src, ");\n", 1, 0, utf8)
		if len(diags) != 1 || diags[0].Range.Start.Character != want["character"] || diags[0].Range.Start.Line != want["line"] {
			t.Fatalf("%s: diagnostics %+v, want at %v", enc, diags, want)
		}
		// Definition of $n from its use: the `n` after the emoji string.
		loc, ok := definitionOf(t, c, uri, lspPos(t, src, "$n)", 0, 1, utf8))
		wantDef := lspPos(t, src, "n as int", 0, 0, utf8)
		if !ok || loc.Range.Start.Line != wantDef["line"] || loc.Range.Start.Character != wantDef["character"] {
			t.Errorf("%s: definition %+v, want %v", enc, loc, wantDef)
		}
		if got := hoverText(t, c, uri, lspPos(t, src, "$n)", 0, 2, utf8)); !strings.Contains(got, "def n as int") {
			t.Errorf("%s: hover %q", enc, got)
		}
		// A position inside the surrogate pair counts as the character's start.
		if !utf8 {
			ix := textIndex{text: "\"🙂x", lines: []int{0}}
			if l, col := ix.fromLSP(lspPosition{0, 2}); l != 1 || col != 2 {
				t.Errorf("inside a surrogate pair: %d:%d", l, col)
			}
		}
		c.shutdown()
	}
}

func TestLSPTextIndexConversions(t *testing.T) {
	text := "\ufeffaé🙂b\r\nx\n"
	ix := textIndex{text: text, lines: lineStarts(text)}
	// Line 1 starts after the BOM; columns count runes.
	cases := []struct {
		line, col int
		u16, u8   int
	}{{1, 1, 0, 0}, {1, 2, 1, 1}, {1, 3, 2, 3}, {1, 4, 4, 7}, {1, 5, 5, 8}, {2, 1, 0, 0}, {2, 2, 1, 1}}
	for _, c := range cases {
		if p := ix.toLSP(c.line, c.col); p.Character != c.u16 {
			t.Errorf("utf-16 %d:%d -> %d, want %d", c.line, c.col, p.Character, c.u16)
		}
		if l, col := ix.fromLSP(lspPosition{c.line - 1, c.u16}); l != c.line || col != c.col {
			t.Errorf("utf-16 back %d -> %d:%d", c.u16, l, col)
		}
		ix8 := ix
		ix8.utf8 = true
		if p := ix8.toLSP(c.line, c.col); p.Character != c.u8 {
			t.Errorf("utf-8 %d:%d -> %d, want %d", c.line, c.col, p.Character, c.u8)
		}
		if l, col := ix8.fromLSP(lspPosition{c.line - 1, c.u8}); l != c.line || col != c.col {
			t.Errorf("utf-8 back %d -> %d:%d", c.u8, l, col)
		}
	}
	// Past the end of a line clamps to it; past the last line to the end.
	if l, col := ix.fromLSP(lspPosition{0, 99}); l != 1 || col != 5 {
		t.Errorf("clamp: %d:%d", l, col)
	}
}

func readFileT(t *testing.T, p string) string {
	t.Helper()
	b, err := readSource(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func realPathT(p string) string {
	abs, _ := filepath.Abs(p)
	r, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return abs
	}
	return r
}
