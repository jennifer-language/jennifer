// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package yamllib

import (
	"fmt"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
)

// A literal `<<` key is quoted on encode, so it decodes back as a string key
// rather than a merge key (which would replace it with the inner map's keys).
func TestEncodeQuotesMergeKeyLiteral(t *testing.T) {
	inner := doctree.Map([]string{"a"}, []node{doctree.Int(1)})
	m := doctree.Map([]string{"<<", "b"}, []node{inner, doctree.Int(2)})
	for _, flow := range []bool{false, true} {
		out, err := encodeNode(m, flow)
		if err != nil {
			t.Fatal(err)
		}
		back, err := decodeYaml(out)
		if err != nil {
			t.Fatalf("decode %q: %v", out, err)
		}
		if !back.Equal(m) {
			t.Errorf("flow %v: %q decodes to a different document", flow, out)
		}
	}
}

// A chain of mappings each merging the one before reuses every anchor's
// converted value: linear, and as deep as one mapping, where converting each
// source again was cubic and failed the depth cap after a thousand links.
func TestMergeChainReusesAnchors(t *testing.T) {
	var b strings.Builder
	b.WriteString("m0: &m0 {k0: 0}\n")
	const n = 1100
	for i := 1; i < n; i++ {
		fmt.Fprintf(&b, "m%d: &m%d {<<: *m%d, k%d: %d}\n", i, i, i-1, i, i)
	}
	v, err := decodeYaml(b.String())
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	k := v.Find(fmt.Sprintf("m%d", n-1))
	if k < 0 || v.Elem(k).Len() != n {
		t.Fatalf("last mapping missing or short (index %d)", k)
	}
}
