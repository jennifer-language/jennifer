// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix

package main

import (
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
)

// watchReplSignals handles SIGINT / SIGTERM / SIGHUP for the interactive
// REPL. A SIGINT while a submission runs (the terminal is cooked then, so
// Ctrl-C raises it) asks the interpreter to stop at its next checkpoint and
// marks interrupted, so the REPL returns to its prompt instead of exiting.
// Any other of those signals, or a SIGINT at the prompt, restores the
// terminal and ends the process as the default disposition would. A signal
// the session caught with os.catchSignal is left to it. The returned
// function stops watching.
func watchReplSignals(in *interpreter.Interpreter, evaluating, interrupted *atomic.Bool, restore func()) func() {
	ch := make(chan os.Signal, 3)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-ch:
				sig, ok := s.(syscall.Signal)
				if !ok || oslib.SignalCaught(termRestoreSignals[sig]) {
					continue
				}
				if sig == syscall.SIGINT && evaluating.Load() {
					interrupted.Store(true)
					in.RequestExit(130)
					continue
				}
				restore()
				signal.Reset(sig)
				_ = syscall.Kill(syscall.Getpid(), sig)
				return
			case <-done:
				return
			}
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}
