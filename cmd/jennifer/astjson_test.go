// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestWriteIndentCapped pins indentation is capped at maxIndentDepth so a
// pathologically deep AST (a 50k-operator chain) does not make `jennifer ast`
// quadratic in depth. JSON ignores whitespace, so a deeper node is still valid.
func TestWriteIndentCapped(t *testing.T) {
	var shallow, deep bytes.Buffer
	writeIndent(&shallow, maxIndentDepth)
	writeIndent(&deep, maxIndentDepth*1000)
	if deep.Len() != shallow.Len() {
		t.Fatalf("indent not capped: depth %d wrote %d bytes, cap-depth wrote %d",
			maxIndentDepth*1000, deep.Len(), shallow.Len())
	}
	if shallow.Len() != maxIndentDepth*len(indentUnit) {
		t.Fatalf("cap-depth indent = %d bytes, want %d", shallow.Len(), maxIndentDepth*len(indentUnit))
	}
}

// TestASTDumpSpans pins the source span on every node: line and col stay Pos,
// for an index expression its `[` and for a binary expression its left
// operand's Pos, while startLine to endCol cover the whole expression, ending
// just past its last token on the next line (M31.30).
func TestASTDumpSpans(t *testing.T) {
	prog, err := parser.Parse("def xs as list of int init [1];\ndef y as int init $xs[0] +\n    2;\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var b bytes.Buffer
	emitNode(&b, prog, 0)
	var tree struct {
		TopLevel []struct {
			Init map[string]any `json:"init"`
		} `json:"topLevel"`
	}
	if err := json.Unmarshal(b.Bytes(), &tree); err != nil {
		t.Fatalf("dump is not JSON: %v\n%s", err, b.String())
	}
	if len(tree.TopLevel) != 2 {
		t.Fatalf("got %d top-level statements, want 2", len(tree.TopLevel))
	}
	bin := tree.TopLevel[1].Init
	want := map[string]float64{
		"line": 2, "col": 22,
		"startLine": 2, "startCol": 19,
		"endLine": 3, "endCol": 6,
	}
	if bin["type"] != "BinaryExpr" {
		t.Fatalf("init is %v, want BinaryExpr", bin["type"])
	}
	for k, v := range want {
		if bin[k] != v {
			t.Errorf("BinaryExpr %s = %v, want %v", k, bin[k], v)
		}
	}
}

func TestASTDumpGenerics(t *testing.T) {
	prog, err := parser.Parse("func f[T ordered, U](x as T, y as U) as T { return $x; }\nf[int, list of int](1, 2);\nm.g[int]();\n")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	emitNode(&b, prog, 0)
	if !json.Valid(b.Bytes()) {
		t.Fatalf("dump is not JSON:\n%s", b.String())
	}
	for _, want := range []string{`"typeParams": ["T ordered", "U"]`, `"typeArgs": ["int", "list of int"]`, `"typeArgs": ["int"]`} {
		if !bytes.Contains(b.Bytes(), []byte(want)) {
			t.Errorf("no %s in the dump", want)
		}
	}
}

func TestASTDumpVariadic(t *testing.T) {
	prog, err := parser.Parse("func f(...xs as list of int) { }\nf(...$a);\nm.g(...$a);\n$h(...$a);\nf(1);\n")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	emitNode(&b, prog, 0)
	if !json.Valid(b.Bytes()) {
		t.Fatalf("dump is not JSON:\n%s", b.String())
	}
	if v, s := bytes.Count(b.Bytes(), []byte(`"variadic": true`)), bytes.Count(b.Bytes(), []byte(`"spread": true`)); v != 1 || s != 3 {
		t.Errorf("%d variadic parameters and %d spreads in the dump, want 1 and 3", v, s)
	}
}
