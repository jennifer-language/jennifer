// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package main

import (
	"bufio"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// A program started with SIGINT ignored (a `&` job in a script, nohup) keeps
// it ignored, and SIGTERM still ends it afterwards. The terminal-restore
// handler keeps listening after the first SIGINT: its re-raise is ignored
// again, and a handler that stopped would send every later SIGTERM to a
// channel nobody reads.

const sleepForever = "use io;\nuse time;\nio.printf(\"ready\\n\");\n" +
	"while (true) {\n    time.sleep(time.fromMilliseconds(50));\n}\n"

// startIgnoringInterrupt starts bin with args and SIGINT ignored, as a shell
// starts a background job, and waits for the program to print "ready" when
// wantReady is set.
func startIgnoringInterrupt(t *testing.T, bin string, wantReady bool, args ...string) (*exec.Cmd, <-chan error) {
	t.Helper()
	signal.Ignore(syscall.SIGINT)
	defer signal.Reset(syscall.SIGINT)
	cmd := exec.Command(bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) == "ready" {
				ready <- true
			}
		}
	}()
	if wantReady {
		select {
		case <-ready:
		case <-time.After(testslow.Scale(20 * time.Second)):
			t.Fatal("program never printed ready")
		}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd, done
}

func writeProgram(t *testing.T, src string) string {
	t.Helper()
	prog := filepath.Join(t.TempDir(), "prog.j")
	if err := os.WriteFile(prog, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return prog
}

// interruptThenTerm sends SIGINT (which must be ignored) and then SIGTERM
// (which must end the process).
func interruptThenTerm(t *testing.T, cmd *exec.Cmd, done <-chan error) {
	t.Helper()
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	// A window for a SIGINT that ends the process: a slow machine can only
	// hide a fault here, never fail a correct run. The exit status below also
	// catches a process that a SIGINT ended late.
	select {
	case err := <-done:
		t.Fatalf("an ignored SIGINT ended the process: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		ws, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
		if (ws.Signaled() && ws.Signal() == syscall.SIGINT) || ws.ExitStatus() == 130 {
			t.Fatalf("an ignored SIGINT ended the process: %v", cmd.ProcessState)
		}
	case <-time.After(testslow.Scale(10 * time.Second)):
		t.Fatal("SIGTERM after an ignored SIGINT did not end the process")
	}
}

func TestATermEndsARunAfterAnIgnoredInterrupt(t *testing.T) {
	bin := profileBinary(t)
	cmd, done := startIgnoringInterrupt(t, bin, true, "run", writeProgram(t, sleepForever))
	interruptThenTerm(t, cmd, done)
}

func TestTheWatcherKeepsAnIgnoredInterruptIgnored(t *testing.T) {
	bin := profileBinary(t)
	cmd, done := startIgnoringInterrupt(t, bin, true, "serve", "--watch", writeProgram(t, sleepForever))
	interruptThenTerm(t, cmd, done)
}
