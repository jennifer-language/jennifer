// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && !unix

package main

import "os"

// runDAPStdio runs `jennifer debug --dap` on stdin and stdout. Without unix
// descriptor redirection the program's io output goes out as output events,
// and what a library or a child process writes to the real stdout directly
// would corrupt the protocol stream; the adapter is supported on unix.
func runDAPStdio() int {
	s := newDAPServer(os.Stdout, os.Stderr)
	return s.serve(os.Stdin)
}
