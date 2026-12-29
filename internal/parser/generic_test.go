// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/types"
)

// nodeSamples holds one value of every statement and expression kind that can
// stand in a function's body.
var nodeSamples = []any{
	&Block{}, &DefineStmt{}, &AssignStmt{}, &IndexAssignStmt{}, &AppendStmt{}, &FieldAssignStmt{}, &IfStmt{}, &MatchStmt{},
	&WhileStmt{}, &ForStmt{}, &ForEachStmt{}, &ReturnStmt{}, &BreakStmt{}, &ContinueStmt{}, &RepeatStmt{}, &ExitStmt{}, &TryStmt{},
	&ThrowStmt{}, &DeferStmt{}, &ExprStmt{},
	&IntLit{}, &FloatLit{}, &StringLit{}, &BoolLit{}, &NullLit{}, &InterpStringExpr{}, &VarExpr{}, &ConstRefExpr{}, &ListLit{},
	&MapLit{}, &IndexExpr{}, &RangeExpr{}, &SliceExpr{}, &StructLit{}, &FieldAccessExpr{}, &CallExpr{}, &CallValueExpr{},
	&QualifiedCallExpr{}, &QualifiedConstRefExpr{}, &LenExpr{}, &SpawnExpr{}, &FuncLit{}, &UnaryExpr{}, &BinaryExpr{}, &PreEval{},
}

// declKinds are the statement kinds no function body holds.
var declKinds = map[string]bool{
	"ImportStmt": true, "ModuleImportStmt": true, "StructDef": true, "EnumDef": true, "MethodDef": true,
}

// An instance is a copy of the function with its type parameters replaced, so
// the copier must reach every child of every node: a missed one would keep the
// type parameter and fail at run time only there. Each child slot of each kind
// gets an expression that mentions T; none may be left.
func TestInstanceReachesEveryNode(t *testing.T) {
	f, err := goparser.ParseFile(token.NewFileSet(), "ast.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, s := range nodeSamples {
		have[reflect.TypeOf(s).Elem().Name()] = true
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || (fn.Name.Name != "stmtNode" && fn.Name.Name != "exprNode") {
			continue
		}
		name := fn.Recv.List[0].Type.(*ast.StarExpr).X.(*ast.Ident).Name
		if !have[name] && !declKinds[name] {
			t.Errorf("node kind %s has no sample here: add it, and a case to instantiator if it has children", name)
		}
	}

	tv := Type{Kind: TypeVar, StructName: "T"}
	marker := func() *CallExpr { return &CallExpr{Callee: "f", TypeArgs: []Type{tv}} }
	fill := func(field reflect.Value) bool {
		block := &Block{Stmts: []Stmt{&ExprStmt{Expr: marker()}}}
		var v any
		switch field.Interface().(type) {
		case Type:
			v = tv
		case []Type:
			v = []Type{tv}
		case []Expr:
			v = []Expr{&IntLit{}, marker()}
		case []Stmt:
			v = block.Stmts
		case *Block:
			v = block
		case []*Block:
			v = []*Block{block}
		case *IndexExpr:
			v = &IndexExpr{Target: marker(), Index: &IntLit{}}
		case *FieldAccessExpr:
			v = &FieldAccessExpr{Target: marker()}
		case []InterpPart:
			v = []InterpPart{{Expr: marker()}}
		case []StructLitField:
			v = []StructLitField{{Expr: marker()}}
		case *DefineStmt:
			v = &DefineStmt{VarType: tv}
		case *AssignStmt:
			v = &AssignStmt{Value: marker()}
		case []MatchArm:
			v = []MatchArm{{Values: []Expr{marker()}, Body: block}}
		case *MethodDef:
			v = &MethodDef{Literal: true, Params: []Param{{Type: tv}}, ReturnType: &tv, Body: block}
		default:
			switch field.Type() {
			case reflect.TypeOf((*Expr)(nil)).Elem():
				v = marker()
			case reflect.TypeOf((*Stmt)(nil)).Elem():
				v = &ExprStmt{Expr: marker()}
			default:
				return false
			}
		}
		field.Set(reflect.ValueOf(v))
		return true
	}
	// What the resolver sets: pointers into the tree, and a folded literal.
	links := map[string]bool{"ReturnStmt.Func": true, "CallExpr.Method": true, "UnaryExpr.Folded": true, "BinaryExpr.Folded": true}
	for _, s := range nodeSamples {
		typ := reflect.TypeOf(s).Elem()
		for k := 0; k < typ.NumField(); k++ {
			name := typ.Name() + "." + typ.Field(k).Name
			if !typ.Field(k).IsExported() || links[name] {
				continue
			}
			node := reflect.New(typ)
			if ia, ok := node.Interface().(*IndexAssignStmt); ok {
				ia.Target = &IndexExpr{}
			}
			if fa, ok := node.Interface().(*FieldAssignStmt); ok {
				fa.Target = &FieldAccessExpr{}
			}
			if fl, ok := node.Interface().(*FuncLit); ok {
				fl.Method = &MethodDef{Literal: true}
			}
			if !fill(node.Elem().Field(k)) {
				continue
			}
			var body Stmt
			if st, ok := node.Interface().(Stmt); ok {
				body = st
			} else {
				body = &ExprStmt{Expr: node.Interface().(Expr)}
			}
			before := dumpTypes(body)
			b := types.NewBinding([]types.TypeParam{{Name: "T"}})
			b.Bind("T", Type{Kind: TypeInt})
			c := &instantiator{b: b}
			if got := dumpTypes(c.stmt(body)); strings.Contains(got, "T") || !strings.Contains(got, "int") {
				t.Errorf("%s: the copy has types %q", name, got)
			}
			if dumpTypes(body) != before {
				t.Errorf("%s: the original changed", name)
			}
		}
	}
}

// dumpTypes lists every declared type in the tree below v.
func dumpTypes(v any) string {
	var out []string
	var walk func(v reflect.Value, depth int)
	walk = func(v reflect.Value, depth int) {
		if depth > 40 {
			return
		}
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !v.IsNil() {
				walk(v.Elem(), depth+1)
			}
		case reflect.Slice:
			for k := 0; k < v.Len(); k++ {
				walk(v.Index(k), depth+1)
			}
		case reflect.Struct:
			if v.Type() == reflect.TypeOf(Type{}) {
				if t := v.Interface().(Type); t.Kind != TypeInvalid {
					out = append(out, t.String())
				}
				return
			}
			for k := 0; k < v.NumField(); k++ {
				if v.Type().Field(k).IsExported() {
					walk(v.Field(k), depth+1)
				}
			}
		}
	}
	walk(reflect.ValueOf(v), 0)
	return strings.Join(out, " ")
}

func parseGeneric(t *testing.T, src string) *Program {
	t.Helper()
	p, err := Parse(src)
	if err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	if err := Resolve(p); err != nil {
		t.Fatalf("%s: %v", src, err)
	}
	return p
}

func bindTo(m *MethodDef, ts ...Type) *types.Binding {
	return &types.Binding{Params: m.TypeParams, Types: ts}
}

// Instances are kept per binding, share what mentions no type parameter, and
// check their returns against their own result type.
func TestInstanceCacheAndSharing(t *testing.T) {
	p := parseGeneric(t, `func f[T](x as T) as T { def n as int init 1; def y as T init $x; return $y; }`)
	m := p.Methods[0]
	a := m.Instance(bindTo(m, PrimitiveType(TypeInt)), nil)
	if b := m.Instance(bindTo(m, PrimitiveType(TypeInt)), nil); a != b {
		t.Error("the same binding made a second instance")
	}
	s := m.Instance(bindTo(m, PrimitiveType(TypeString)), nil)
	if s == a || s.Params[0].Type.Kind != TypeString || a.Params[0].Type.Kind != TypeInt || m.Params[0].Type.Kind != TypeVar {
		t.Errorf("parameter types: %v %v %v", s.Params[0].Type, a.Params[0].Type, m.Params[0].Type)
	}
	if a.Body.Stmts[0] != m.Body.Stmts[0] || a.Body.Stmts[1] == m.Body.Stmts[1] {
		t.Error("only statements that mention T are copied")
	}
	if a.Body.Stmts[2].(*ReturnStmt).Func != a || len(a.TypeParams) != 0 {
		t.Error("the instance's return is not checked against the instance")
	}
	for k := 0; k < 2*maxInstances; k++ {
		typ := StructType("S" + strings.Repeat("x", k))
		if in := m.Instance(bindTo(m, typ), nil); !in.Params[0].Type.Equal(typ) {
			t.Fatalf("instance %d takes %s", k, in.Params[0].Type)
		}
	}
	if n := len(*m.instances.list.Load()); n > maxInstances {
		t.Errorf("%d instances kept", n)
	}
}

func TestGenericSyntaxErrors(t *testing.T) {
	for src, want := range map[string]string{
		`func f[](x as int) {}`:                 "names no type parameter",
		`func f[T, T](x as T) {}`:               "declared twice",
		`func f[T sortable](x as T) {}`:         "a constraint is `ordered` or `number`",
		`func f[a_b](x as a_b) {}`:              "may not contain `_`",
		`func f[channel](x as channel) {}`:      "which is a type",
		`func f[int](x as int) {}`:              "reserved word",
		`func f[T](x as int) {}`:                "neither a parameter's type nor the result's",
		`func F[T](x as T) {}`:                  "needs a lower-case letter",
		`func f[T(x as T) {}`:                   "constraint",
		`func f() {} def a as int init f[int];`: "cannot appear in expression position",
	} {
		_, err := Parse(src)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", src, err, want)
		}
	}
	// Outside its function the name is an ordinary type name again.
	p, err := Parse(`func g[T](x as T) {} func h(x as T) {}`)
	if err != nil {
		t.Fatal(err)
	}
	if k := p.Methods[1].Params[0].Type.Kind; k != TypeStruct {
		t.Errorf("T outside its function has kind %v", k)
	}
	// Brackets after a constant or a variable still index.
	if _, err := Parse(`def const MAX as list of func init [f]; MAX[0]; $fs[0](1); f[1];`); err != nil {
		t.Error(err)
	}
}

// Brackets after a constant's field index it, whatever the index is spelled
// like; after an alias's function they hold type arguments, also when the alias
// is named in capitals.
func TestTypeArgsOrConstField(t *testing.T) {
	const pre = "use math as LIB;\nimport \"./m.j\" as MOD;\n"
	for expr, wantCall := range map[string]bool{
		`CFG.table[KEY](1)`:        false,
		`CFG.table[Kind.RED](1)`:   false,
		`CFG.table[0](1)`:          false,
		`"{CFG.table[KEY](1)}"`:    false,
		`mod.f[Point](1)`:          true,
		`mod.f[int, string](1)`:    true,
		`MOD.f[Point](1)`:          true,
		`LIB.f[Point](1)`:          true,
		`"{MOD.f[Point](1)}"`:      true,
		`mod.CFG.table[KEY](1)`:    false,
		`mod.f[list of Point](1)`:  true,
		`$c.table[KEY](1)`:         false,
		`CFG.sub.table[KEY](1)(2)`: false,
	} {
		prog, err := Parse(pre + "def v as int init " + expr + ";")
		if err != nil {
			t.Errorf("%s: %v", expr, err)
			continue
		}
		e := prog.TopLevel[0].(*DefineStmt).InitExpr
		if s, ok := e.(*InterpStringExpr); ok {
			e = s.Parts[0].Expr
		}
		if c, ok := e.(*QualifiedCallExpr); ok != wantCall || ok && len(c.TypeArgs) == 0 {
			t.Errorf("%s parsed as %T", expr, e)
		}
	}
}
