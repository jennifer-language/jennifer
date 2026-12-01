// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"io"
	"os"
)

// stdout is where the tool subcommands (fmt, tokens, ast, lint, profile)
// write their output. It keeps the first write error, which exitChecked turns
// into a failure: a full disk or a closed pipe must not pass for success.
var stdout = &checkedWriter{}

// checkedWriter writes to w, or to os.Stdout as it is at the time of the
// write when w is nil (tests swap os.Stdout for a pipe).
type checkedWriter struct {
	w   io.Writer
	err error
}

func (c *checkedWriter) Write(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	w := c.w
	if w == nil {
		w = os.Stdout
	}
	n, err := w.Write(p)
	if err != nil {
		c.err = err
	}
	return n, err
}

// exitChecked returns code, or 2 after reporting a failed write to stdout.
func exitChecked(cmd string, code int) int {
	if stdout.err != nil {
		fmt.Fprintf(os.Stderr, "jennifer %s: writing output: %v\n", cmd, stdout.err)
		return 2
	}
	return code
}
