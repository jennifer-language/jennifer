// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package fslib

import (
	"bufio"
	"fmt"
	"os"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// The two hooks below let the net library pass an fs.File's descriptor over a
// Unix socket (net.fdOf) and adopt a received one as an fs.File
// (net.fdToFile) without reaching into this package's registry.

// WithFile runs fn on the *os.File behind the fs.File value v while the
// handle registry is locked, so an fs.close cannot close the file under it.
// fn must not block (net.fdOf duplicates the descriptor).
func WithFile(fnName string, v Value, fn func(*os.File) error) error {
	id, err := extractFileID(fnName, v)
	if err != nil {
		return err
	}
	handlesMu.Lock()
	defer handlesMu.Unlock()
	h, ok := handles[id]
	if !ok || h == nil || h.f == nil {
		return interpreter.KindedError("closed", fmt.Sprintf("%s: fs.File id %d is not open (already closed, or never opened)", fnName, id))
	}
	return fn(h.f)
}

// AdoptFile registers f as an fs.File opened in mode ("read", "write" or
// "append"); name stands for the path in error messages. On an error (the
// handle cap) f stays open and the caller closes it.
func AdoptFile(fnName string, f *os.File, mode, name string) (Value, error) {
	state := &handleState{f: f, mode: mode, path: name}
	switch mode {
	case "read":
		state.reader = bufio.NewReader(f)
	case "write", "append":
	default:
		return interpreter.Null(), fmt.Errorf(`%s: unknown mode %q; known: "read", "write", "append"`, fnName, mode)
	}
	handlesMu.Lock()
	defer handlesMu.Unlock()
	if len(handles) >= maxOpenHandles {
		return interpreter.Null(), limits.Capf("%s: too many open file handles (limit %d); each fs.File needs a matching fs.close", fnName, maxOpenHandles)
	}
	nextID++
	handles[nextID] = state
	return makeFile(nextID), nil
}
