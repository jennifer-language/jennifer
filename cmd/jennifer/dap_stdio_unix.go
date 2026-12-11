// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo && unix

package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// runDAPStdio runs `jennifer debug --dap` on the process's stdin and stdout.
// The protocol keeps private copies of descriptors 0, 1 and 2; the program
// gets /dev/null as stdin, and its stdout and stderr (descriptors 1 and 2,
// also what os.run's children inherit) become pipes whose text the adapter
// sends as output events, so nothing the program writes reaches the
// protocol stream.
func runDAPStdio() int {
	protoIn, err1 := dupFile(0, "dap-in")
	protoOut, err2 := dupFile(1, "dap-out")
	diag, err3 := dupFile(2, "dap-diag")
	if err := firstErr(err1, err2, err3); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer debug --dap: %v\n", err)
		return 1
	}
	s := newDAPServer(protoOut, diag)
	null, err := os.Open(os.DevNull)
	if err == nil {
		err = unix.Dup2(int(null.Fd()), 0)
		null.Close()
	}
	var pumps sync.WaitGroup
	for _, p := range []struct {
		fd       int
		category string
	}{{1, "stdout"}, {2, "stderr"}} {
		if err != nil {
			break
		}
		var r, w *os.File
		r, w, err = os.Pipe()
		if err != nil {
			break
		}
		err = unix.Dup2(int(w.Fd()), p.fd)
		w.Close()
		out := &dapOutput{s: s, category: p.category}
		pumps.Add(1)
		go func() {
			defer pumps.Done()
			_, _ = io.Copy(out, r)
			out.flush()
			r.Close()
		}()
	}
	if err != nil {
		fmt.Fprintf(diag, "jennifer debug --dap: redirecting the program's stdio: %v\n", err)
		return 1
	}
	s.progOut = os.Stdout
	s.afterRun = func() {
		// Close the pipes' write ends (descriptors 1 and 2 now point at
		// /dev/null) and wait for the pumps to send what is left. A child
		// process that still holds a pipe keeps its pump open: wait a bounded
		// time, then go on.
		if null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
			_ = unix.Dup2(int(null.Fd()), 1)
			_ = unix.Dup2(int(null.Fd()), 2)
			null.Close()
		}
		flushed := make(chan struct{})
		go func() {
			pumps.Wait()
			close(flushed)
		}()
		select {
		case <-flushed:
		case <-time.After(2 * time.Second):
		}
	}
	return s.serve(protoIn)
}

func dupFile(fd int, name string) (*os.File, error) {
	nfd, err := unix.Dup(fd)
	if err != nil {
		return nil, fmt.Errorf("duplicating descriptor %d: %v", fd, err)
	}
	unix.CloseOnExec(nfd)
	return os.NewFile(uintptr(nfd), name), nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}
