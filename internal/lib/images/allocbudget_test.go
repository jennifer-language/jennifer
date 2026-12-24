// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package imageslib

import (
	"bytes"
	"testing"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// TestAllocBudgetCountsPixels: a decoded image (here 40 KB) is charged to the
// task's allocation budget, not only the value cell around it.
func TestAllocBudgetCountsPixels(t *testing.T) {
	prog, err := parser.Parse(`
use io;
use task;
use images;
def data as bytes init images.encode("png", images.create(100, 100, images.rgb(1, 2, 3)));
task.setAllocBudget(100000);
try {
    for (def i in 0..20) {
        def m as images.Image init images.decode($data);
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
