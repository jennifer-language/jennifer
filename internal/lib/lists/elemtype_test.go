// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package listslib

import (
	"bytes"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// TestAddedElementsAreChecked: push and concat hold what they add to the
// element type the first list records, also when push appends in place, and a
// refused push leaves the list as it was.
func TestAddedElementsAreChecked(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"push", `def r as list of int init lists.push($li, "s");`},
		{"push in place", `$li = lists.push($li, "s");`},
		{"push unbound", `io.printf("%d", len(lists.push($li, null)));`},
		{"push nested", `def n as list of list of int init [[1]]; $n = lists.push($n, ["s"]);`},
		{"concat typed", `def r as list of int init lists.concat($li, $ls);`},
		{"concat generic", `def r as list of int init lists.concat($li, [3, "s"]);`},
	} {
		src := "use io;\nuse lists;\ndef li as list of int init [1, 2];\ndef ls as list of string init [\"a\"];\n" +
			"try { " + c.body + " io.printf(\"no error\"); } catch (e) { io.printf(\"%s %d\", $e.kind, len($li)); }\n"
		if got := runLists(t, src); got != "runtime 2" {
			t.Errorf("%s: got %q, want %q", c.name, got, "runtime 2")
		}
	}
	if got := runLists(t, `
use io;
use lists;
func f() {
    def l as list of int init [1];
    try { $l = lists.push($l, 1.5); } catch (e) { io.printf("%s ", $e.kind); }
    return len($l);
}
io.printf("%d", f());
`); got != "runtime 1" {
		t.Errorf("push in place on a local: got %q", got)
	}
	// What a list may hold still goes in, and a nested literal takes the type.
	got := runLists(t, `
use io;
use lists;
def n as list of list of int init [[1]];
$n = lists.push($n, [2, 3]);
$n = lists.push($n, []);
$n = lists.concat($n, [[4]]);
try { $n[1][] = "s"; } catch (e) { io.printf("%s ", $e.kind); }
def e as list of int init [];
$e = lists.concat($e, []);
$e = lists.push($e, 7);
io.printf("%d %d", len($n), $e[0]);
`)
	if got != "runtime 4 7" {
		t.Errorf("valid additions: got %q", got)
	}
}

// TestUniqueCompoundScales: equal compounds are found by hash, so the time
// grows with the length, not its square.
func TestUniqueCompoundScales(t *testing.T) {
	const n = 100000
	xs := make([]runtime.Value, 0, 2*n)
	for i := range int64(2 * n) {
		xs = append(xs, genericList([]runtime.Value{runtime.IntVal(i % n), runtime.StringVal("x")}))
	}
	u := okCall(t, uniqueFn, genericList(xs)) // minutes when each pair is compared
	if len(u.List()) != n {
		t.Fatalf("kept %d, want %d", len(u.List()), n)
	}
}

// TestSortByErrorNamesOneSource: the message carries one function name.
func TestSortByErrorNamesOneSource(t *testing.T) {
	prog, err := parser.Parse("use io;\nuse lists;\nfunc k(x as int) { return [$x]; }\nlists.sortBy([2, 1], k);\n")
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	in.Out = &bytes.Buffer{}
	iolib.Install(in)
	Install(in)
	err = in.Run(prog)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("lists.sortBy: cannot sort")) {
		t.Fatalf("got %v", err)
	}
}
