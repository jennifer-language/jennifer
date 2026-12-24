// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package decimallib

import (
	"bytes"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestAllocBudgetCountsDigits: a decimal's coefficient (here about 7 KB) is
// charged to the task's allocation budget, not only the value cell around it.
func TestAllocBudgetCountsDigits(t *testing.T) {
	prog, err := parser.Parse(`
use io;
use task;
use decimal;
def x as decimal.Decimal init decimal.pow(decimal.from("7"), 20000);
task.setAllocBudget(100000);
try {
    for (def i in 0..200) {
        def y as decimal.Decimal init decimal.add($x, $x);
    }
    io.printf("no limit");
} catch (e) {
    io.printf("%s", $e.kind);
}
`)
	if err != nil {
		t.Fatal(err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	iolib.Install(in)
	tasklib.Install(in)
	Install(in)
	if err := in.Run(prog); err != nil {
		t.Fatalf("%v\noutput so far: %s", err, buf.String())
	}
	if got := buf.String(); got != "limit" {
		t.Errorf("got %q, want the budget to stop the loop", got)
	}
}
