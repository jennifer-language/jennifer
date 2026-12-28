// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// commaNL is the ",\n" suffix every object field emitter leaves behind; endObj
// strips it before the closing brace.
var commaNL = []byte(",\n")

// emitNode writes the JSON form of any AST node into b, with the given
// indent level (each level = two spaces). The format mirrors the AST
// struct shapes so the output is one-to-one with what the parser built;
// every node carries a "type" tag and source position. Hand-rolled (no
// reflect / no encoding/json) so the dump path stays TinyGo-friendly.
func emitNode(b *bytes.Buffer, n parser.Node, indent int) {
	switch v := n.(type) {
	case *parser.Program:
		startObj(b, indent)
		emitTypeAndPos(b, "Program", v, indent+1)
		emitNodeListField(b, "imports", asNodes(v.Imports), indent+1)
		emitNodeListField(b, "moduleImports", asNodes(v.ModuleImports), indent+1)
		// Type declarations are hoisted out of TopLevel by the parser, so they
		// have to be emitted from their own lists or they vanish from the dump.
		emitNodeListField(b, "structs", asNodes(v.Structs), indent+1)
		emitNodeListField(b, "enums", asNodes(v.Enums), indent+1)
		emitNodeListField(b, "methods", asNodes(v.Methods), indent+1)
		emitStmtListField(b, "topLevel", v.TopLevel, indent+1)
		endObj(b, indent)

	case *parser.ImportStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ImportStmt", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		if v.AsName != "" {
			emitStringField(b, "as", v.AsName, indent+1)
		}
		endObj(b, indent)

	case *parser.ModuleImportStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ModuleImportStmt", v, indent+1)
		emitStringField(b, "path", v.Path, indent+1)
		if v.AsName != "" {
			emitStringField(b, "as", v.AsName, indent+1)
		}
		endObj(b, indent)

	case *parser.StructDef:
		startObj(b, indent)
		emitTypeAndPos(b, "StructDef", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		emitBoolField(b, "exported", v.Exported, indent+1)
		emitFieldsField(b, "fields", v.Fields, indent+1)
		endObj(b, indent)

	case *parser.EnumDef:
		startObj(b, indent)
		emitTypeAndPos(b, "EnumDef", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		emitBoolField(b, "exported", v.Exported, indent+1)
		writeIndent(b, indent+1)
		b.WriteString("\"variants\": ")
		if len(v.Variants) == 0 {
			b.WriteString("[],\n")
		} else {
			b.WriteString("[\n")
			for i, vr := range v.Variants {
				writeIndent(b, indent+2)
				b.WriteString("{\n")
				emitStringField(b, "name", vr.Name, indent+3)
				emitFieldsField(b, "fields", vr.Fields, indent+3)
				trimTrailingComma(b)
				writeIndent(b, indent+2)
				b.WriteByte('}')
				if i < len(v.Variants)-1 {
					b.WriteString(",\n")
				} else {
					b.WriteByte('\n')
				}
			}
			writeIndent(b, indent+1)
			b.WriteString("],\n")
		}
		endObj(b, indent)

	case *parser.MethodDef:
		startObj(b, indent)
		emitTypeAndPos(b, "MethodDef", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		emitBoolField(b, "exported", v.Exported, indent+1)
		if len(v.TypeParams) > 0 {
			ps := make([]string, len(v.TypeParams))
			for k, p := range v.TypeParams {
				ps[k] = p.String()
			}
			emitStringsField(b, "typeParams", ps, indent+1)
		}
		emitParamsField(b, "params", v.Params, indent+1)
		if v.ReturnType != nil {
			emitStringField(b, "returnType", v.ReturnType.String(), indent+1)
		}
		emitNodeField(b, "body", v.Body, indent+1)
		endObj(b, indent)

	case *parser.Block:
		startObj(b, indent)
		emitTypeAndPos(b, "Block", v, indent+1)
		emitStmtListField(b, "stmts", v.Stmts, indent+1)
		endObj(b, indent)

	case *parser.DefineStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "DefineStmt", v, indent+1)
		emitBoolField(b, "isConst", v.IsConst, indent+1)
		emitBoolField(b, "exported", v.Exported, indent+1)
		emitStringField(b, "varName", v.VarName, indent+1)
		emitStringField(b, "varType", v.VarType.String(), indent+1)
		if v.InitExpr != nil {
			emitNodeField(b, "init", v.InitExpr, indent+1)
		} else {
			emitNullField(b, "init", indent+1)
		}
		endObj(b, indent)

	case *parser.AssignStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "AssignStmt", v, indent+1)
		emitStringField(b, "varName", v.VarName, indent+1)
		emitNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.IfStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "IfStmt", v, indent+1)
		emitNodeField(b, "cond", v.Cond, indent+1)
		emitNodeField(b, "then", v.Then, indent+1)
		emitNodeListField(b, "elseIfConds", asNodes(v.ElseIfs), indent+1)
		emitNodeListField(b, "elseIfBodies", asNodes(v.ElseIfBodies), indent+1)
		if v.Else != nil {
			emitNodeField(b, "else", v.Else, indent+1)
		} else {
			emitNullField(b, "else", indent+1)
		}
		endObj(b, indent)
	case *parser.MatchStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "MatchStmt", v, indent+1)
		emitNodeField(b, "subject", v.Subject, indent+1)
		emitNodeListField(b, "arms", asNodes(v.Arms), indent+1)
		if v.Else != nil {
			emitNodeField(b, "else", v.Else, indent+1)
		} else {
			emitNullField(b, "else", indent+1)
		}
		endObj(b, indent)
	case parser.MatchArm:
		startObj(b, indent)
		emitTypeAndPos(b, "MatchArm", v, indent+1)
		if v.Variant != "" {
			// enum-pattern arm (`when Circle(c)`): the resolver replaced the
			// value list with a variant tag and an optional payload binder.
			emitStringField(b, "variant", v.Variant, indent+1)
			if v.Bind != "" {
				emitStringField(b, "bind", v.Bind, indent+1)
			}
		} else {
			emitNodeListField(b, "values", asNodes(v.Values), indent+1)
		}
		emitNodeField(b, "body", v.Body, indent+1)
		endObj(b, indent)

	case *parser.WhileStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "WhileStmt", v, indent+1)
		emitNodeField(b, "cond", v.Cond, indent+1)
		emitNodeField(b, "body", v.Body, indent+1)
		endObj(b, indent)

	case *parser.ForStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ForStmt", v, indent+1)
		emitOptionalNodeField(b, "init", v.Init, indent+1)
		emitOptionalNodeField(b, "cond", v.Cond, indent+1)
		emitOptionalNodeField(b, "step", v.Step, indent+1)
		emitNodeField(b, "body", v.Body, indent+1)
		endObj(b, indent)

	case *parser.ReturnStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ReturnStmt", v, indent+1)
		emitOptionalNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.BreakStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "BreakStmt", v, indent+1)
		endObj(b, indent)

	case *parser.ContinueStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ContinueStmt", v, indent+1)
		endObj(b, indent)

	case *parser.RepeatStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "RepeatStmt", v, indent+1)
		emitNodeField(b, "body", v.Body, indent+1)
		emitNodeField(b, "cond", v.Cond, indent+1)
		endObj(b, indent)

	case *parser.ExitStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ExitStmt", v, indent+1)
		emitOptionalNodeField(b, "code", v.Code, indent+1)
		endObj(b, indent)

	case *parser.ExprStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ExprStmt", v, indent+1)
		emitNodeField(b, "expr", v.Expr, indent+1)
		endObj(b, indent)

	case *parser.DeferStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "DeferStmt", v, indent+1)
		emitBoolField(b, "onError", v.OnError, indent+1)
		emitNodeField(b, "call", v.Call, indent+1)
		endObj(b, indent)

	case *parser.IntLit:
		startObj(b, indent)
		emitTypeAndPos(b, "IntLit", v, indent+1)
		emitField(b, "value", strconv.FormatInt(v.Value, 10), indent+1)
		endObj(b, indent)

	case *parser.FloatLit:
		startObj(b, indent)
		emitTypeAndPos(b, "FloatLit", v, indent+1)
		emitField(b, "value", strconv.FormatFloat(v.Value, 'g', -1, 64), indent+1)
		endObj(b, indent)

	case *parser.StringLit:
		startObj(b, indent)
		emitTypeAndPos(b, "StringLit", v, indent+1)
		emitStringField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.InterpStringExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "InterpStringExpr", v, indent+1)
		writeIndent(b, indent+1)
		b.WriteString("\"parts\": ")
		if len(v.Parts) == 0 {
			b.WriteString("[],\n")
		} else {
			b.WriteString("[\n")
			for i, part := range v.Parts {
				writeIndent(b, indent+2)
				startObj(b, indent+2)
				if part.Expr == nil {
					emitStringField(b, "lit", part.Lit, indent+3)
				} else {
					emitNodeField(b, "expr", part.Expr, indent+3)
				}
				endObj(b, indent+2)
				if i < len(v.Parts)-1 {
					b.WriteString(",\n")
				} else {
					b.WriteByte('\n')
				}
			}
			writeIndent(b, indent+1)
			b.WriteString("],\n")
		}
		endObj(b, indent)

	case *parser.BoolLit:
		startObj(b, indent)
		emitTypeAndPos(b, "BoolLit", v, indent+1)
		emitBoolField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.NullLit:
		startObj(b, indent)
		emitTypeAndPos(b, "NullLit", v, indent+1)
		endObj(b, indent)

	case *parser.VarExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "VarExpr", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		endObj(b, indent)

	case *parser.ConstRefExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "ConstRefExpr", v, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		endObj(b, indent)

	case *parser.CallExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "CallExpr", v, indent+1)
		emitStringField(b, "callee", v.Callee, indent+1)
		emitTypeArgs(b, v.TypeArgs, indent+1)
		emitNodeListField(b, "args", asNodes(v.Args), indent+1)
		if v.Spread {
			emitField(b, "spread", "true", indent+1)
		}
		endObj(b, indent)

	case *parser.CallValueExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "CallValueExpr", v, indent+1)
		emitNodeField(b, "callee", v.Callee, indent+1)
		emitNodeListField(b, "args", asNodes(v.Args), indent+1)
		if v.Spread {
			emitField(b, "spread", "true", indent+1)
		}
		endObj(b, indent)

	case *parser.FuncLit:
		startObj(b, indent)
		emitTypeAndPos(b, "FuncLit", v, indent+1)
		emitParamsField(b, "params", v.Method.Params, indent+1)
		if v.Method.ReturnType != nil {
			emitStringField(b, "returnType", v.Method.ReturnType.String(), indent+1)
		}
		emitNodeField(b, "body", v.Method.Body, indent+1)
		endObj(b, indent)

	case *parser.SpawnExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "SpawnExpr", v, indent+1)
		emitNodeListField(b, "body", asNodes(v.Body), indent+1)
		endObj(b, indent)

	case *parser.QualifiedCallExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "QualifiedCallExpr", v, indent+1)
		emitStringField(b, "prefix", v.Prefix, indent+1)
		emitStringField(b, "callee", v.Callee, indent+1)
		emitTypeArgs(b, v.TypeArgs, indent+1)
		emitNodeListField(b, "args", asNodes(v.Args), indent+1)
		if v.Spread {
			emitField(b, "spread", "true", indent+1)
		}
		endObj(b, indent)

	case *parser.QualifiedConstRefExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "QualifiedConstRefExpr", v, indent+1)
		emitStringField(b, "prefix", v.Prefix, indent+1)
		emitStringField(b, "name", v.Name, indent+1)
		endObj(b, indent)

	case *parser.BinaryExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "BinaryExpr", v, indent+1)
		emitStringField(b, "op", v.Op.String(), indent+1)
		emitNodeField(b, "left", v.Left, indent+1)
		emitNodeField(b, "right", v.Right, indent+1)
		endObj(b, indent)

	case *parser.UnaryExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "UnaryExpr", v, indent+1)
		emitStringField(b, "op", v.Op.String(), indent+1)
		emitNodeField(b, "operand", v.Operand, indent+1)
		endObj(b, indent)

	case *parser.ListLit:
		startObj(b, indent)
		emitTypeAndPos(b, "ListLit", v, indent+1)
		emitNodeListField(b, "elements", asNodes(v.Elements), indent+1)
		endObj(b, indent)

	case *parser.MapLit:
		startObj(b, indent)
		emitTypeAndPos(b, "MapLit", v, indent+1)
		emitNodeListField(b, "keys", asNodes(v.Keys), indent+1)
		emitNodeListField(b, "values", asNodes(v.Values), indent+1)
		endObj(b, indent)

	case *parser.IndexExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "IndexExpr", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitNodeField(b, "index", v.Index, indent+1)
		endObj(b, indent)

	case *parser.RangeExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "RangeExpr", v, indent+1)
		emitNodeField(b, "lo", v.Lo, indent+1)
		emitNodeField(b, "hi", v.Hi, indent+1)
		endObj(b, indent)

	case *parser.SliceExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "SliceExpr", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitOptionalNodeField(b, "lo", v.Lo, indent+1)
		emitOptionalNodeField(b, "hi", v.Hi, indent+1)
		endObj(b, indent)

	case *parser.AppendStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "AppendStmt", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.IndexAssignStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "IndexAssignStmt", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.ForEachStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ForEachStmt", v, indent+1)
		emitStringField(b, "varName", v.VarName, indent+1)
		emitNodeField(b, "coll", v.Coll, indent+1)
		emitNodeField(b, "body", v.Body, indent+1)
		endObj(b, indent)

	case *parser.FieldAssignStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "FieldAssignStmt", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.TryStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "TryStmt", v, indent+1)
		emitNodeField(b, "body", v.Body, indent+1)
		emitStringField(b, "catchName", v.CatchName, indent+1)
		emitNodeField(b, "catchBody", v.CatchBody, indent+1)
		endObj(b, indent)

	case *parser.ThrowStmt:
		startObj(b, indent)
		emitTypeAndPos(b, "ThrowStmt", v, indent+1)
		emitNodeField(b, "value", v.Value, indent+1)
		endObj(b, indent)

	case *parser.StructLit:
		startObj(b, indent)
		emitTypeAndPos(b, "StructLit", v, indent+1)
		if v.NS != "" {
			emitStringField(b, "ns", v.NS, indent+1)
		}
		if v.Enum != "" {
			emitStringField(b, "enum", v.Enum, indent+1)
		}
		emitStringField(b, "name", v.Name, indent+1)
		emitLitFieldsField(b, "fields", v.Fields, indent+1)
		endObj(b, indent)

	case *parser.FieldAccessExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "FieldAccessExpr", v, indent+1)
		emitNodeField(b, "target", v.Target, indent+1)
		emitStringField(b, "field", v.Field, indent+1)
		endObj(b, indent)

	case *parser.LenExpr:
		startObj(b, indent)
		emitTypeAndPos(b, "LenExpr", v, indent+1)
		emitNodeField(b, "operand", v.Operand, indent+1)
		endObj(b, indent)

	default:
		// Forward-compat: unknown node kind shows up as a small object with
		// just its Go type name. We hit this if a new AST node lands without
		// a case here; the test suite should fail loudly long before this
		// ever ships, but having a graceful fallback beats a panic.
		startObj(b, indent)
		writeIndent(b, indent+1)
		fmt.Fprintf(b, "\"type\": %q\n", fmt.Sprintf("%T", n))
		endObj(b, indent)
	}
}

// --- emitter primitives ---

const indentUnit = "  "

// fieldBuf records a pending field so we know whether to add a trailing
// comma to the previous entry when the next one is added. Each
// emit*Field call goes through emitField / multi-line helpers, all of
// which manage commas via b's tail.
//
// We keep this simple by always writing fields in a fixed order per node
// and tracking comma state with a helper that strips/appends as needed.
// startObj resets the per-object pending state.

func startObj(b *bytes.Buffer, indent int) {
	b.WriteByte('{')
	b.WriteByte('\n')
}

func endObj(b *bytes.Buffer, indent int) {
	// Drop the trailing ",\n" that the last field left behind, if any.
	trimTrailingComma(b)
	writeIndent(b, indent)
	b.WriteByte('}')
}

// trimTrailingComma removes a trailing ",\n" (the suffix every field emitter
// writes) so the closing `}` stays valid JSON. bytes.Buffer.Truncate drops the
// two bytes in O(1); a strings.Builder has no truncate and would rebuild the
// whole buffer per object close, making the dump O(n^2) in its own size.
func trimTrailingComma(b *bytes.Buffer) {
	if bytes.HasSuffix(b.Bytes(), commaNL) {
		b.Truncate(b.Len() - 2)
		b.WriteByte('\n')
	}
}

// maxIndentDepth caps the cosmetic indentation so the dump stays O(nodes), not
// O(nodes * depth): without it, a pathologically deep tree (a 50k-operator
// chain) indents each node by its depth and OOMs. Indentation past this adds no
// clarity, and JSON ignores whitespace, so a deeper node is still valid - just
// no further indented.
const maxIndentDepth = 64

func writeIndent(b *bytes.Buffer, indent int) {
	if indent > maxIndentDepth {
		indent = maxIndentDepth
	}
	for i := 0; i < indent; i++ {
		b.WriteString(indentUnit)
	}
}

// emitField writes `"key": rawValue,\n` at the given indent. `rawValue`
// is already in JSON form (e.g. a quoted string, a number, true/false,
// null, or a serialized object/array).
func emitField(b *bytes.Buffer, key, rawValue string, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: %s,\n", key, rawValue)
}

// emitStringsField writes a list of strings on one line.
func emitStringsField(b *bytes.Buffer, key string, items []string, indent int) {
	quoted := make([]string, len(items))
	for k, it := range items {
		quoted[k] = jsonString(it)
	}
	emitField(b, key, "["+strings.Join(quoted, ", ")+"]", indent)
}

// emitTypeArgs writes a call's type arguments, `f[int](...)`, when it has any.
func emitTypeArgs(b *bytes.Buffer, ts []parser.Type, indent int) {
	if len(ts) == 0 {
		return
	}
	names := make([]string, len(ts))
	for k, t := range ts {
		names[k] = t.String()
	}
	emitStringsField(b, "typeArgs", names, indent)
}

func emitStringField(b *bytes.Buffer, key, value string, indent int) {
	emitField(b, key, jsonString(value), indent)
}

func emitBoolField(b *bytes.Buffer, key string, value bool, indent int) {
	if value {
		emitField(b, key, "true", indent)
	} else {
		emitField(b, key, "false", indent)
	}
}

func emitNullField(b *bytes.Buffer, key string, indent int) {
	emitField(b, key, "null", indent)
}

// emitTypeAndPos writes the node's type tag, file and position: line and col
// are Pos (the operator of a binary, index or call node), startLine to endCol
// the node's source span, its end just past the last token (M31.30).
func emitTypeAndPos(b *bytes.Buffer, kind string, n parser.Node, indent int) {
	line, col := n.Pos()
	emitStringField(b, "type", kind, indent)
	if file := n.Filename(); file != "" {
		emitStringField(b, "file", file, indent)
	}
	emitField(b, "line", strconv.Itoa(line), indent)
	emitField(b, "col", strconv.Itoa(col), indent)
	sl, sc := n.Start()
	el, ec := n.End()
	emitField(b, "startLine", strconv.Itoa(sl), indent)
	emitField(b, "startCol", strconv.Itoa(sc), indent)
	emitField(b, "endLine", strconv.Itoa(el), indent)
	emitField(b, "endCol", strconv.Itoa(ec), indent)
}

// emitNodeField writes a "key": <object> pair for a single node value.
func emitNodeField(b *bytes.Buffer, key string, n parser.Node, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: ", key)
	emitNode(b, n, indent)
	// emitNode wrote the value but not the trailing comma+newline that
	// the field-emitter contract expects. Add them so endObj's trim works.
	b.WriteString(",\n")
}

// emitOptionalNodeField writes either the node's object form or "null".
// Used for optional AST positions (return.Value, for.Init/Cond/Step, etc.)
// where the parser may have left nil.
func emitOptionalNodeField(b *bytes.Buffer, key string, n parser.Node, indent int) {
	if n == nil {
		emitNullField(b, key, indent)
		return
	}
	// A typed-nil (e.g. (*parser.IfStmt)(nil)) survives the `== nil` test
	// above only for interface receivers; in our AST, optional fields are
	// declared as concrete pointer types, so the simple check is enough.
	emitNodeField(b, key, n, indent)
}

// emitNodeListField writes a JSON array of node objects. Empty arrays
// emit as `[]` on one line; non-empty arrays are pretty-printed.
func emitNodeListField(b *bytes.Buffer, key string, items []parser.Node, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: ", key)
	if len(items) == 0 {
		b.WriteString("[],\n")
		return
	}
	b.WriteString("[\n")
	for i, it := range items {
		writeIndent(b, indent+1)
		emitNode(b, it, indent+1)
		if i < len(items)-1 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	writeIndent(b, indent)
	b.WriteString("],\n")
}

func emitStmtListField(b *bytes.Buffer, key string, items []parser.Stmt, indent int) {
	nodes := make([]parser.Node, len(items))
	for i, s := range items {
		nodes[i] = s
	}
	emitNodeListField(b, key, nodes, indent)
}

// emitFieldsField renders a declared field list (a struct's fields, or an enum
// variant's payload) as name/type pairs, with the declared default's
// expression as "default" when the field has one.
func emitFieldsField(b *bytes.Buffer, key string, fields []parser.StructField, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: ", key)
	if len(fields) == 0 {
		b.WriteString("[],\n")
		return
	}
	b.WriteString("[\n")
	for i, f := range fields {
		writeIndent(b, indent+1)
		b.WriteString("{\n")
		emitStringField(b, "name", f.Name, indent+2)
		emitStringField(b, "type", f.Type.String(), indent+2)
		if f.Default != nil {
			emitNodeField(b, "default", f.Default, indent+2)
		}
		trimTrailingComma(b)
		writeIndent(b, indent+1)
		b.WriteByte('}')
		if i < len(fields)-1 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	writeIndent(b, indent)
	b.WriteString("],\n")
}

// emitLitFieldsField renders a struct or enum literal's fields as name/value
// pairs with their positions.
func emitLitFieldsField(b *bytes.Buffer, key string, fields []parser.StructLitField, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: ", key)
	if len(fields) == 0 {
		b.WriteString("[],\n")
		return
	}
	b.WriteString("[\n")
	for i, f := range fields {
		writeIndent(b, indent+1)
		b.WriteString("{\n")
		emitStringField(b, "name", f.Name, indent+2)
		if f.File != "" {
			emitStringField(b, "file", f.File, indent+2)
		}
		emitField(b, "line", strconv.Itoa(f.Line), indent+2)
		emitField(b, "col", strconv.Itoa(f.Col), indent+2)
		emitNodeField(b, "value", f.Expr, indent+2)
		trimTrailingComma(b)
		writeIndent(b, indent+1)
		b.WriteByte('}')
		if i < len(fields)-1 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	writeIndent(b, indent)
	b.WriteString("],\n")
}

func emitParamsField(b *bytes.Buffer, key string, params []parser.Param, indent int) {
	writeIndent(b, indent)
	fmt.Fprintf(b, "%q: ", key)
	if len(params) == 0 {
		b.WriteString("[],\n")
		return
	}
	b.WriteString("[\n")
	for i, p := range params {
		writeIndent(b, indent+1)
		b.WriteString("{\n")
		emitStringField(b, "name", p.Name, indent+2)
		emitStringField(b, "type", p.Type.String(), indent+2)
		if p.Optional {
			emitField(b, "optional", "true", indent+2)
		}
		if p.Variadic {
			emitField(b, "variadic", "true", indent+2)
		}
		if p.File != "" {
			emitStringField(b, "file", p.File, indent+2)
		}
		emitField(b, "line", strconv.Itoa(p.Line), indent+2)
		emitField(b, "col", strconv.Itoa(p.Col), indent+2)
		trimTrailingComma(b)
		writeIndent(b, indent+1)
		b.WriteByte('}')
		if i < len(params)-1 {
			b.WriteString(",\n")
		} else {
			b.WriteByte('\n')
		}
	}
	writeIndent(b, indent)
	b.WriteString("],\n")
}

// asNodes adapts a typed slice of AST nodes (e.g. []*parser.ImportStmt) to
// []parser.Node for the generic emitNodeListField path.
func asNodes[T parser.Node](items []T) []parser.Node {
	out := make([]parser.Node, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out
}

// jsonString formats a Go string as a JSON-safe quoted literal. We don't
// reach for `encoding/json` here for TinyGo safety; the supported set
// matches what a Jennifer source can hold (control chars, quotes,
// backslashes; UTF-8 passes through verbatim).
func jsonString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString("\\\"")
		case '\\':
			b.WriteString("\\\\")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
