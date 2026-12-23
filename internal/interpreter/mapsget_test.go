// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// maps.get (M32.39): the value under the key, else the fallback.
func TestMapsGet(t *testing.T) {
	out, err := run(t, `
use io;
use maps;
use encoding;
def c as map of string to int init {};
for (def w in ["a", "b", "a"]) {
    $c[$w] = maps.get($c, $w, 0) + 1;
}
io.printf("%v\n", $c);
def z as map of string to int init {"zero": 0};
io.printf("%d %d\n", maps.get($z, "zero", 0), maps.get($z, "none", 0));
def f as map of string to float init {"pi": 3.5};
io.printf("%v %v\n", maps.get($f, "pi", 0.0), maps.get($f, "e", -1.0));
def s as map of int to string init {1: "one"};
io.printf("%s;%s\n", maps.get($s, 1, ""), maps.get($s, 2, ""));
def b as map of string to bool init {"t": true};
io.printf("%t %t\n", maps.get($b, "t", false), maps.get($b, "f", false));
def none as bytes init encoding.encode("utf-8", "");
def by as map of string to bytes init {"k": encoding.encode("utf-8", "v")};
io.printf("%d %d\n", len(maps.get($by, "k", $none)), len(maps.get($by, "x", $none)));
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := "{\"a\": 2, \"b\": 1}\n0 0\n3.5 -1.0\none;\ntrue false\n1 0\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// A list or map result is a copy: changing it reaches neither the map nor the
// fallback variable.
func TestMapsGetCopies(t *testing.T) {
	out, err := run(t, `
use io;
use maps;
def m as map of string to list of int init {"x": [1, 2]};
def got as list of int init maps.get($m, "x", []);
$got[] = 3;
def fb as list of int init [9];
def miss as list of int init maps.get($m, "y", $fb);
$miss[] = 10;
io.printf("%v %v %v %v\n", $m, $got, $fb, $miss);
def mm as map of string to map of string to int init {"in": {"n": 1}};
def g as map of string to int init maps.get($mm, "in", {});
$g["n"] = 2;
io.printf("%v %v\n", $mm, $g);
`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := "{\"x\": [1, 2]} [1, 2, 3] [9] [9, 10]\n{\"in\": {\"n\": 1}} {\"n\": 2}\n"
	if out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// A fallback of another type than the map's values is a runtime error, also
// when the key is present; a missing key read with [] still throws.
func TestMapsGetErrors(t *testing.T) {
	for _, src := range []string{
		`use maps; def m as map of string to int init {"a": 1}; def x as int init maps.get($m, "a", "zero");`,
		`use maps; def m as map of string to int init {"a": 1}; def x as int init maps.get($m, "b", "zero");`,
		`use maps; def m as map of string to list of int init {}; def x as list of int init maps.get($m, "b", ["s"]);`,
	} {
		if _, err := run(t, src); err == nil || !strings.Contains(err.Error(), "fallback must be") {
			t.Errorf("%s: err = %v", src, err)
		}
	}
	if _, err := run(t, `use maps; def m as map of string to int init {"a": 1}; def x as int init $m["b"];`); err == nil {
		t.Error(`$m["b"] on a missing key did not throw`)
	}
}
