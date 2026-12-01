// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"fmt"
	"strings"
	"testing"
)

// An element declaring more prefixes than manyDecls keeps them in one indexed
// scope link: every prefix still resolves, an inner element's redeclaration
// still shadows, an undeclared prefix is still an error, and encode writes
// the same declarations back.
func TestManyNamespaceDeclarations(t *testing.T) {
	var b strings.Builder
	b.WriteString("<r")
	for i := 0; i < 3*manyDecls; i++ {
		fmt.Fprintf(&b, ` xmlns:p%d="u%d"`, i, i)
	}
	b.WriteString(`><p0:a p5:x="1"/><p7:b xmlns:p7="inner"/></r>`)
	n, err := decodeXML(b.String())
	if err != nil {
		t.Fatal(err)
	}
	root := n.el
	if root.scope.index == nil {
		t.Fatal("the root's declarations are not indexed")
	}
	a, inner := root.children[0].el, root.children[1].el
	if a.ns != "u0" || a.attrs[0].ns != "u5" {
		t.Errorf("<p0:a p5:x> resolved to %q / %q", a.ns, a.attrs[0].ns)
	}
	if inner.ns != "inner" {
		t.Errorf("redeclared p7 resolved to %q, want inner", inner.ns)
	}
	if uri, ok := inner.scope.lookup("p3"); !ok || uri != "u3" {
		t.Errorf("p3 below the redeclaration = %q, %v", uri, ok)
	}
	bad := strings.Replace(b.String(), "<p0:a", "<q:a", 1)
	if _, err := decodeXML(bad); err == nil || !strings.Contains(err.Error(), `prefix "q"`) {
		t.Errorf("undeclared prefix: err = %v", err)
	}
	var sb strings.Builder
	if err := encodeNode(&sb, n, false, 0, &outScope{}); err != nil {
		t.Fatal(err)
	}
	if got := sb.String(); got != b.String() {
		t.Errorf("encode changed the document:\n got %s\nwant %s", got, b.String())
	}
}

// A character reference longer than the read window is a reached cap (kind
// "limit"), not malformed input; a stray `&` is still unterminated.
func TestLongReferenceIsACap(t *testing.T) {
	long := "<a>&#x" + strings.Repeat("0", 300) + "41;</a>"
	if _, err := decodeXML(long); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("long reference: %v", err)
	}
	stray := "<a>&foo bar" + strings.Repeat(" ", 300) + "</a>"
	if _, err := decodeXML(stray); err == nil || !strings.Contains(err.Error(), "unterminated") {
		t.Errorf("stray &: %v", err)
	}
}
