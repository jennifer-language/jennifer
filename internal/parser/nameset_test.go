// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package parser

import (
	"fmt"
	"testing"
)

// A NameSet holds the tracked names added to it or to a set merged into it; the
// table numbers a bounded count of names, and an untracked name is in no set.
func TestNameSet(t *testing.T) {
	tab := NewNameTable()
	for i := range maxTrackedNames {
		if !tab.Track(fmt.Sprint("g", i)) {
			t.Fatalf("name %d not tracked", i)
		}
	}
	if tab.Track("more") || !tab.Track("g0") {
		t.Fatal("a full table must refuse new names and keep its own")
	}
	var a, b NameSet
	a.Add(tab, "g1")
	b.Add(tab, "g200")
	b.Add(tab, "more")
	if !a.Union(&b) || a.Union(&b) {
		t.Error("Union must report growth, once")
	}
	if !a.Has(tab, "g1") || !a.Has(tab, "g200") || a.Has(tab, "g2") || a.Has(tab, "g4000") || a.Has(tab, "more") {
		t.Error("wrong members after Union")
	}
	if b.Has(tab, "g1") {
		t.Error("Union changed its argument")
	}
	if len(a.bits) > 4 {
		t.Errorf("a set of low numbers takes %d words", len(a.bits))
	}
}
