// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package doctree

import (
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/parser"
)

func kinds(n Node) string {
	out := ""
	for i := 0; i < n.Len(); i++ {
		if n.IntKey(i) {
			out += "i"
		} else {
			out += "s"
		}
	}
	return out
}

// The write verbs carry each member's key kind: a replaced member keeps it, an
// added string key is a string, a removed member takes its kind with it.
func TestIntKeysSurviveEdits(t *testing.T) {
	m := MapIntKeys([]string{"1", "a", "-7"}, []bool{true, false, true}, []Node{Int(1), Int(2), Int(3)})
	if kinds(m) != "isi" {
		t.Fatalf("kinds %s", kinds(m))
	}
	out, err := Set("t", m, []string{"1"}, Int(9))
	if err != nil || kinds(out) != "isi" || Diag(out, nil) != `{1: 9, "a": 2, -7: 3}` {
		t.Fatalf("set existing: %v %s", err, Diag(out, nil))
	}
	out, _ = Set("t", m, []string{"b"}, Int(4))
	if kinds(out) != "isis" {
		t.Fatalf("set new: %s", kinds(out))
	}
	out, _ = Remove("t", m, []string{"a"})
	if kinds(out) != "ii" || Diag(out, nil) != "{1: 1, -7: 3}" {
		t.Fatalf("remove: %s", Diag(out, nil))
	}
	out, err = SetIntKey("t", m, nil, 5, String("x"))
	if err != nil || kinds(out) != "isii" {
		t.Fatalf("SetIntKey add: %v %s", err, kinds(out))
	}
	if _, err := SetIntKey("t", m, []string{"a"}, 5, Null()); err == nil {
		t.Fatal("SetIntKey into an int: want an error")
	}
	nested := List([]Node{m})
	out, err = SetIntKey("t", nested, []string{"0"}, 2, Bool(true))
	if err != nil || Diag(out, nil) != `[{1: 1, "a": 2, -7: 3, 2: true}]` {
		t.Fatalf("SetIntKey nested: %v %s", err, Diag(out, nil))
	}
	// A plain map grows a kind slice only when an int key is added.
	plain := Map([]string{"a"}, []Node{Int(1)})
	if plain.c.ikeys != nil {
		t.Fatal("Map allocated key kinds")
	}
	if out, _ := Set("t", plain, []string{"b"}, Int(2)); out.c.ikeys != nil {
		t.Fatal("a string-key set allocated key kinds")
	}
	if MapIntKeys([]string{"a"}, []bool{false}, []Node{Int(1)}).c.ikeys != nil {
		t.Fatal("MapIntKeys kept an all-string kind slice")
	}
}

// With IntKeys, a Jennifer map's int keys become integer keys; without it
// they are refused.
func TestToNodeIntKeys(t *testing.T) {
	v := interpreter.MapVal(parser.PrimitiveType(parser.TypeInt), parser.PrimitiveType(parser.TypeInt), []interpreter.MapEntry{
		{Key: interpreter.IntVal(1), Value: interpreter.IntVal(2)},
		{Key: interpreter.IntVal(-1), Value: interpreter.IntVal(3)},
	})
	l := &Lib{Name: "t", IntKeys: true}
	n, err := l.ToNode(v, true)
	if err != nil || Diag(n, nil) != "{1: 2, -1: 3}" || kinds(n) != "ii" {
		t.Fatalf("%v %s", err, Diag(n, nil))
	}
	if _, err := (&Lib{Name: "t"}).ToNode(v, true); err == nil {
		t.Fatal("int keys without IntKeys: want an error")
	}
}
