// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !unix || tinygo

package main

import (
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/interpreter"
)

// watchReplSignals is a no-op where the Unix signals it handles do not
// apply the same way (Windows), and on TinyGo, whose cooperative scheduler
// would not run the watcher during a busy evaluation and whose signal
// handling would swallow SIGTERM: the default dispositions apply there.
// It reports ok false: the REPL then evaluates with the terminal raw, as
// before, so Ctrl-C does not end the session.
func watchReplSignals(*interpreter.Interpreter, *atomic.Bool, *atomic.Bool, func()) (stop func(), ok bool) {
	return func() {}, false
}
