// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

// readAll reads src event by event.
func readAll(src string) error {
	s, err := newStream(src)
	for err == nil {
		var ev rawEvent
		if ev, err = s.step(); ev.kind == evEOF {
			break
		}
	}
	return err
}

// A name costs the same however many bindings are in scope and however long
// its namespace URI is. Each of these takes many seconds when it does not,
// and a fraction of one when it does.
func TestNamespaceCost(t *testing.T) {
	var scopes strings.Builder
	for i := range 900 {
		scopes.WriteString("<a")
		for j := range 8 {
			fmt.Fprintf(&scopes, ` xmlns:p%d_%d="u"`, i, j)
		}
		scopes.WriteString(">")
	}
	scopes.WriteString(strings.Repeat("<b/>", 400_000) + strings.Repeat("</a>", 900))

	uri := strings.Repeat("u", 1<<20)
	long := `<r xmlns:p="` + uri + `" xmlns:q="` + uri + `v">` + strings.Repeat(`<b p:x="" q:x=""/>`, 40_000) + "</r>"

	var many strings.Builder
	many.WriteString("<r")
	for i := range 40_000 {
		fmt.Fprintf(&many, ` xmlns:p%d="u%d"`, i, i)
	}
	many.WriteString("><c")
	for i := range 40_000 {
		fmt.Fprintf(&many, ` p%d:x=""`, i)
	}
	many.WriteString("/></r>")

	timed := func(name string, fn func() error) {
		start := time.Now()
		if err := fn(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d := time.Since(start); d > testslow.Scale(2*time.Second*raceScale) {
			t.Errorf("%s took %v", name, d)
		}
	}
	for name, src := range map[string]string{"bindings in scope": scopes.String(), "long URI": long} {
		timed(name, func() error { _, err := decodeXML(src); return err })
		timed(name+", streamed", func() error { return readAll(src) })
	}
	timed("encoding a sub-tree", func() error {
		n, err := decodeXML(many.String())
		if err != nil {
			return err
		}
		var sb strings.Builder
		return encodeNode(&sb, n.el.children[0], false, 0, &outScope{})
	})
}

// With many bindings in force, names resolve by the innermost open one: a
// closed element's declarations are gone, a sibling at any depth sees its
// ancestors' only.
func TestManyBindingsInScope(t *testing.T) {
	var open strings.Builder
	open.WriteString(`<r xmlns="d0" xmlns:s="s0">`)
	for i := range 2 * manyDecls {
		fmt.Fprintf(&open, `<l xmlns:p%d="u%d">`, i, i)
	}
	closing := strings.Repeat("</l>", 2*manyDecls) + "</r>"
	src := open.String() + `<s:a xmlns:s="s1" xmlns="d1"><s:b/><c/></s:a><s:d p3:x="1"/><e/>` + closing
	want := []string{"s1", "s1", "d1", "s0", "d0"}

	n, err := decodeXML(src)
	if err != nil {
		t.Fatal(err)
	}
	for n.el.children[0].el.name == "l" {
		n = n.el.children[0]
	}
	kids := n.el.children
	inner := kids[0].el.children
	got := []string{kids[0].el.ns, inner[0].el.ns, inner[1].el.ns, kids[1].el.ns, kids[2].el.ns}
	if fmt.Sprint(got) != fmt.Sprint(want) || kids[1].el.attrs[0].ns != "u3" {
		t.Errorf("namespaces %v, attribute %q; want %v, u3", got, kids[1].el.attrs[0].ns, want)
	}

	s, err := newStream(src)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for {
		ev, err := s.step()
		if err != nil {
			t.Fatal(err)
		}
		if ev.kind == evEOF {
			break
		}
		if ev.kind == evStart && ev.el.name != "l" && ev.el.name != "r" {
			got = append(got, ev.el.ns)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("streamed namespaces %v, want %v", got, want)
	}

	// A prefix of a closed sibling, and two names of one expanded name.
	for _, bad := range []string{
		`<l xmlns:gone="g"/><gone:x/>`,
		`<x xmlns:a="same" xmlns:b="same" a:n="" b:n=""/>`,
		`<x xmlns:a="u3" a:n="" p3:n=""/>`,
	} {
		if _, err := decodeXML(open.String() + bad + closing); err == nil {
			t.Errorf("%s decoded", bad)
		}
	}
	// The caller's namespaces count too, however many.
	seed := map[string]string{"": "d"}
	for i := range 2 * manyDecls {
		seed[fmt.Sprintf("q%d", i)] = fmt.Sprintf("v%d", i)
	}
	scope, err := seedScope(seed)
	if err != nil {
		t.Fatal(err)
	}
	m, err := decodeXMLIn(`<q2:a><b/><q2:c xmlns:q2="in"/><q2:d/></q2:a>`, scope, defaultCaps())
	if err != nil {
		t.Fatal(err)
	}
	k := m.el.children
	if m.el.ns != "v2" || k[0].el.ns != "d" || k[1].el.ns != "in" || k[2].el.ns != "v2" {
		t.Errorf("seeded namespaces: %q %q %q %q", m.el.ns, k[0].el.ns, k[1].el.ns, k[2].el.ns)
	}
}

// The deepest document decode accepts encodes again: text is no level.
func TestDeepestDocumentEncodes(t *testing.T) {
	src := strings.Repeat("<a>", limits.MaxNestingDepth) + "text" + strings.Repeat("</a>", limits.MaxNestingDepth)
	n, err := decodeXML(src)
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	if err := encodeNode(&sb, n, false, 0, &outScope{}); err != nil || sb.String() != src {
		t.Errorf("encode: %v", err)
	}
}
