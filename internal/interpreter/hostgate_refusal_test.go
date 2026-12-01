// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter_test

import (
	"strings"
	"testing"
)

// A task started in a module that re-enters the entry program may not write
// its globals, and a refused write runs nothing: not even the value of a
// plain assignment.
func TestRefusedHostWriteHasNoSideEffects(t *testing.T) {
	out := runModuleMainAll(t, map[string]string{
		"main.j": `use io;
import "./m.j" as m;
def n as int init 0;
def g as list of int init [0];
func side(tag as string) { io.printf("side effect %s ran\n", $tag); return 1; }
func reader() {
    try { $n = side("assign"); } catch (e) { io.printf("assign refused\n"); }
    try { $g[0] = side("index"); } catch (e) { io.printf("index refused\n"); }
    return "done";
}
io.printf("%s\n", m.run(reader));
`,
		"m.j": `use task;
export func run(f as func) {
    def t as task of string init spawn { return $f(); };
    return task.wait($t);
}
`,
	})
	if strings.Contains(out, "side effect") || !strings.Contains(out, "assign refused\nindex refused\ndone") {
		t.Errorf("output:\n%s", out)
	}
}

// The main program's int writes to a global a read-only task reads go through
// the host gate, not the in-place fast path (run under -race to see a miss).
func TestHostIntWritesTakeTheGate(t *testing.T) {
	out := runModuleMainAll(t, map[string]string{
		"main.j": `use io;
use task;
import "./m.j" as m;
def n as int init 0;
func readN() { return $n; }
def t as task of int init m.run(readN);
for (def k in 0..20000) { $n = $n + 1; }
task.wait($t);
io.printf("%d\n", $n);
`,
		"m.j": `export func run(f as func) {
    def t as task of int init spawn {
        def s as int init 0;
        for (def k in 0..2000) { $s = $f(); }
        return $s;
    };
    return $t;
}
`,
	})
	if strings.TrimSpace(out) != "20000" {
		t.Errorf("output %q", out)
	}
}
