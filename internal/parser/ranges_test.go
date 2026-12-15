// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"jennifer-lang.dev/jennifer/internal/lexer"
)

// rangeText is the source text of [start, end) (1-based lines, rune columns).
func rangeText(src string, sl, sc, el, ec int) string {
	lines := strings.SplitAfter(src, "\n")
	var b strings.Builder
	for ln := sl; ln <= el && ln-1 < len(lines); ln++ {
		r := []rune(lines[ln-1])
		from, to := 0, len(r)
		if ln == sl {
			from = sc - 1
		}
		if ln == el {
			to = ec - 1
		}
		if from < 0 || to > len(r) || from > to {
			return "<bad range>"
		}
		b.WriteString(string(r[from:to]))
	}
	return b.String()
}

func nodeText(src string, n Node) string {
	sl, sc := n.Start()
	el, ec := n.End()
	return rangeText(src, sl, sc, el, ec)
}

// walkNodes visits every node reachable from n (pre-order, struct fields in
// declaration order) with its parent.
func walkNodes(n Node, visit func(n, parent Node)) {
	seen := map[uintptr]bool{}
	var walkValue func(v reflect.Value, parent Node)
	var collect func(n Node, v reflect.Value, parent Node)
	collect = func(n Node, v reflect.Value, parent Node) {
		visit(n, parent)
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if !f.IsExported() || f.Anonymous {
				continue
			}
			walkValue(v.Field(i), n)
		}
	}
	walkValue = func(v reflect.Value, parent Node) {
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				walkValue(v.Elem(), parent)
			}
		case reflect.Ptr:
			if v.IsNil() || seen[v.Pointer()] {
				return
			}
			seen[v.Pointer()] = true
			if n, ok := v.Interface().(Node); ok && v.Elem().Kind() == reflect.Struct {
				collect(n, v.Elem(), parent)
				return
			}
			walkValue(v.Elem(), parent)
		case reflect.Struct:
			if n, ok := v.Interface().(Node); ok {
				collect(n, v, parent)
				return
			}
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).IsExported() {
					walkValue(v.Field(i), parent)
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				walkValue(v.Index(i), parent)
			}
		}
	}
	v := reflect.ValueOf(n)
	seen[v.Pointer()] = true
	collect(n, v.Elem(), nil)
}

func typeName(n Node) string {
	t := reflect.TypeOf(n)
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	return t.Name()
}

// rangeCases: for each node kind, a program and the source text of every node
// of that kind in it, in walk order (a parent before its children, fields in
// declaration order).
var rangeCases = []struct {
	kind string
	src  string
	want []string
}{
	{"Program", "use io;\nfunc f() {}\n", []string{"use io;\nfunc f() {}\n"}},
	{"ImportStmt", "use io;\nuse task as t;", []string{"use io;", "use task as t;"}},
	{"ModuleImportStmt", `import "m.j" as mm;`, []string{`import "m.j" as mm;`}},
	{"StructDef", "def struct P {\n  x as int,\n};\nexport def struct Q { y as P };", []string{"def struct P {\n  x as int,\n};", "export def struct Q { y as P };"}},
	{"EnumDef", "def enum E { A, B { n as int } };", []string{"def enum E { A, B { n as int } };"}},
	{"MethodDef", "func f(a as int) as int {\n  return $a;\n}\nexport func g() {}", []string{"func f(a as int) as int {\n  return $a;\n}", "export func g() {}"}},
	{"Block", "func f() { if (true) { g(); } }", []string{"{ if (true) { g(); } }", "{ g(); }"}},
	{"DefineStmt", "def x as int init 1 + 2;\ndef y as string;\nexport def const MAX as int init 3;", []string{"def x as int init 1 + 2;", "def y as string;", "export def const MAX as int init 3;"}},
	{"AssignStmt", "$x = 1;\nfor ($x = 0; $x < 3; $x = $x + 1) {}", []string{"$x = 1;", "$x = 0;", "$x = $x + 1"}},
	{"IndexAssignStmt", "$xs[0][$i + 1] = 2;", []string{"$xs[0][$i + 1] = 2;"}},
	{"AppendStmt", "$xs[] = 1;\n$s.items[] = 2;", []string{"$xs[] = 1;", "$s.items[] = 2;"}},
	{"FieldAssignStmt", "$p.a.b = 1;", []string{"$p.a.b = 1;"}},
	{"IfStmt", "if ($a) { f(); } elseif ($b) { g(); } else { h(); }", []string{"if ($a) { f(); } elseif ($b) { g(); } else { h(); }"}},
	{"MatchStmt", "match ($x) {\n  when 1, 2 { f(); }\n  else { g(); }\n}", []string{"match ($x) {\n  when 1, 2 { f(); }\n  else { g(); }\n}"}},
	{"MatchArm", "match ($x) {\n  when 1, 2 { f(); }\n  when Shape.Circle(c) { g(); }\n}", []string{"when 1, 2 { f(); }", "when Shape.Circle(c) { g(); }"}},
	{"WhileStmt", "while ($x < 3) { $x = $x + 1; }", []string{"while ($x < 3) { $x = $x + 1; }"}},
	{"ForStmt", "for (def i as int init 0; $i < 3; $i = $i + 1) { f(); }", []string{"for (def i as int init 0; $i < 3; $i = $i + 1) { f(); }"}},
	{"ForEachStmt", "for (def v in $xs) { f($v); }", []string{"for (def v in $xs) { f($v); }"}},
	{"ReturnStmt", "func f() { return; }\nfunc g() as int { return 1 + 2; }", []string{"return;", "return 1 + 2;"}},
	{"BreakStmt", "while (true) { break; }", []string{"break;"}},
	{"ContinueStmt", "while (true) { continue ; }", []string{"continue ;"}},
	{"RepeatStmt", "repeat { f(); } until ($x > 1);", []string{"repeat { f(); } until ($x > 1);"}},
	{"ExitStmt", "exit;\nexit 2;", []string{"exit;", "exit 2;"}},
	{"TryStmt", "try { f(); } catch (e) { g(); }", []string{"try { f(); } catch (e) { g(); }"}},
	{"ThrowStmt", `throw Error{kind: "x", message: "y"};`, []string{`throw Error{kind: "x", message: "y"};`}},
	{"DeferStmt", "func f() { defer g(); errdefer io.close($h); }", []string{"defer g();", "errdefer io.close($h);"}},
	{"ExprStmt", "f(1);\n$xs[0] + 1;\n(1);", []string{"f(1);", "$xs[0] + 1;", "(1);"}},
	{"IntLit", "def x as int init -9223372036854775808 + 0x1F;", []string{"-9223372036854775808", "0x1F"}},
	{"FloatLit", "def f as float init 1.5e3 + 1_000.0;", []string{"1.5e3", "1_000.0"}},
	{"StringLit", "def s as string init 'a\nb' + \"\\u00e9\";", []string{"'a\nb'", "\"\\u00e9\""}},
	{"InterpStringExpr", "def s as string init \"a {$x + 1}\n b\";", []string{"\"a {$x + 1}\n b\""}},
	{"BoolLit", "def b as bool init true or false;", []string{"true", "false"}},
	{"NullLit", "def n as string init null;", []string{"null"}},
	{"ListLit", "def l as list of list of int init [1, [2],];", []string{"[1, [2],]", "[2]"}},
	{"MapLit", `def m as map of string to int init {"a": 1};`, []string{`{"a": 1}`}},
	{"IndexExpr", "f($xs[0][1 + 1]);", []string{"$xs[0][1 + 1]", "$xs[0]"}},
	{"RangeExpr", "for (def i in 0..len($xs)) {}", []string{"0..len($xs)"}},
	{"SliceExpr", "f($s[1..], $s[..2]);", []string{"$s[1..]", "$s[..2]"}},
	{"StructLit", "f(P{x: 1}, ns.P{x: 1}, mod.Shape.Circle{r: 1}, mod.Shape.Empty);", []string{"P{x: 1}", "ns.P{x: 1}", "mod.Shape.Circle{r: 1}", "mod.Shape.Empty"}},
	{"FieldAccessExpr", "f($p.a.b, ORIGIN.x);", []string{"$p.a.b", "$p.a", "ORIGIN.x"}},
	{"VarExpr", "f($x, $yy);", []string{"$x", "$yy"}},
	{"ConstRefExpr", "f(MAX, ORIGIN.x);", []string{"MAX", "ORIGIN"}},
	{"CallExpr", "f(1, g());", []string{"f(1, g())", "g()"}},
	{"CallValueExpr", "f($fn(1)(2));", []string{"$fn(1)(2)", "$fn(1)"}},
	{"LenExpr", "f(len($xs));", []string{"len($xs)"}},
	{"SpawnExpr", "def t as task of int init spawn { return 1; };", []string{"spawn { return 1; }"}},
	{"FuncLit", "def g as func init func(n as int) as int { return $n; };", []string{"func(n as int) as int { return $n; }"}},
	{"QualifiedCallExpr", "io.print(1);\ntask.wait($t);", []string{"io.print(1)", "task.wait($t)"}},
	{"QualifiedConstRefExpr", "f(math.PI, Shape.Empty);", []string{"math.PI", "Shape.Empty"}},
	{"UnaryExpr", "f(not -~$x);", []string{"not -~$x", "-~$x", "~$x"}},
	{"BinaryExpr", "f((1 + 2) * 3 - $y);", []string{"(1 + 2) * 3 - $y", "(1 + 2) * 3", "(1 + 2)"}},
}

// TestNodeRanges checks the [Start, End) text of every node kind.
func TestNodeRanges(t *testing.T) {
	for _, c := range rangeCases {
		prog, err := Parse(c.src)
		if err != nil {
			t.Errorf("%s: parse: %v", c.kind, err)
			continue
		}
		var got []string
		walkNodes(prog, func(n, _ Node) {
			if typeName(n) == c.kind {
				got = append(got, nodeText(c.src, n))
			}
		})
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got  %q\n want %q", c.kind, got, c.want)
		}
	}
}

// TestNodeRangesInsideInterpolation: a slot's expressions carry ranges in the
// file, not in the slot.
func TestNodeRangesInsideInterpolation(t *testing.T) {
	src := "def s as string init \"é {$x + f(1)} {\n$y}\";"
	prog, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	walkNodes(prog, func(n, _ Node) {
		switch n.(type) {
		case *BinaryExpr, *CallExpr, *VarExpr:
			got = append(got, nodeText(src, n))
		}
	})
	want := []string{"$x + f(1)", "$x", "f(1)", "$y"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestPreEvalRange: a PreEval is not built from source; its range is empty at
// its position.
func TestPreEvalRange(t *testing.T) {
	pe := NewPreEval(1, "x.j", 3, 4)
	if l, c := pe.Start(); l != 3 || c != 4 {
		t.Errorf("Start = %d:%d", l, c)
	}
	if l, c := pe.End(); l != 3 || c != 4 {
		t.Errorf("End = %d:%d", l, c)
	}
}

// TestRangeTableCoversEveryNode fails when ast.go gains a node type the range
// table does not cover.
func TestRangeTableCoversEveryNode(t *testing.T) {
	fset := token.NewFileSet()
	f, err := goparser.ParseFile(fset, "ast.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{"PreEval": true} // TestPreEvalRange
	for _, c := range rangeCases {
		covered[c.kind] = true
	}
	var missing []string
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || (fd.Name.Name != "stmtNode" && fd.Name.Name != "exprNode") {
			continue
		}
		star, ok := fd.Recv.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		name := star.X.(*ast.Ident).Name
		if !covered[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("node types with no range case: %v", missing)
	}
}

// TestNodeSizeGrowth: the range adds 16 bytes (four int32s, two ints' worth)
// to every node.
func TestNodeSizeGrowth(t *testing.T) {
	if got := unsafe.Sizeof(pos{}); got != unsafe.Sizeof(struct {
		File      string
		Line, Col int
	}{})+16 {
		t.Errorf("pos is %d bytes", got)
	}
}

// corpusFiles is the fixed corpus: copies of workspace sources in testdata.
func corpusFiles(t testing.TB) map[string]string {
	t.Helper()
	files, _ := filepath.Glob("testdata/corpus/*.j")
	if len(files) == 0 {
		t.Fatal("no corpus files in testdata/corpus")
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = string(b)
	}
	return out
}

func before(l1, c1, l2, c2 int) bool { return l1 < l2 || (l1 == l2 && c1 <= c2) }

// TestRangeInvariants over the corpus: every node's range is non-empty, lies
// inside its parent's, holds balanced brackets, and a statement's ends with
// its `;` or `}`.
func TestRangeInvariants(t *testing.T) {
	for name, src := range corpusFiles(t) {
		prog, err := Parse(src)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		bad := 0
		walkNodes(prog, func(n, parent Node) {
			if bad > 5 {
				return
			}
			sl, sc := n.Start()
			el, ec := n.End()
			fail := func(why string) {
				bad++
				pl, pc := n.Pos()
				t.Errorf("%s: %s at %d:%d: %s: %q", name, typeName(n), pl, pc, why, nodeText(src, n))
			}
			if !before(sl, sc, el, ec) || (sl == el && sc == ec) {
				fail("empty range")
				return
			}
			if pl, pc := n.Pos(); !before(sl, sc, pl, pc) {
				fail("Pos before Start")
			}
			if parent != nil {
				psl, psc := parent.Start()
				pel, pec := parent.End()
				if !before(psl, psc, sl, sc) || !before(el, ec, pel, pec) {
					fail("outside its parent " + typeName(parent))
				}
			}
			text := nodeText(src, n)
			toks, err := lexer.Tokenize(text)
			if err != nil {
				fail("range does not lex: " + err.Error())
				return
			}
			depth := 0
			for _, tk := range toks {
				switch tk.Type {
				case lexer.TOKEN_LPAREN, lexer.TOKEN_LBRACKET, lexer.TOKEN_LBRACE:
					depth++
				case lexer.TOKEN_RPAREN, lexer.TOKEN_RBRACKET, lexer.TOKEN_RBRACE:
					depth--
				}
				if depth < 0 {
					break
				}
			}
			if depth != 0 {
				fail("unbalanced brackets")
			}
			if _, isStmt := n.(Stmt); isStmt {
				if _, step := parent.(*ForStmt); !step && !strings.HasSuffix(text, ";") && !strings.HasSuffix(text, "}") {
					fail("statement does not end with `;` or `}`")
				}
			}
		})
	}
}

// TestTokenEnds: each token's end is just past its last character, for
// multi-line, interpolated and non-ASCII text too.
func TestTokenEnds(t *testing.T) {
	src := "def s as string init \"é{$x}\n\";\n/* a\n b */ 'x\ny' # c\n$v1 0x1F"
	toks, err := lexer.Tokenize(src)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tk := range toks {
		if tk.Type == lexer.TOKEN_BLANK_LINE {
			continue
		}
		got = append(got, rangeText(src, tk.Line, tk.Col, tk.EndLine, tk.EndCol))
	}
	want := []string{"def", "s", "as", "string", "init", "\"é{$x}\n\"", ";", "/* a\n b */", "'x\ny'", "# c", "$v1", "0x1F", ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
