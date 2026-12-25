// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix && !tinygo

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// lint, fix and the language server look for the file that includes the one
// they were given; a FIFO beside it is skipped, not opened.
func TestIncluderSearchSkipsSpecialFiles(t *testing.T) {
	dir := realPathT(t.TempDir())
	writeTemp2(t, dir, map[string]string{"part.j": "def x as int init 1;\n", "z.j": "include \"part.j\";\n"})
	for _, name := range []string{"a.j", "part_test.j", ".jennifer-lint"} {
		if err := syscall.Mkfifo(filepath.Join(dir, name), 0o600); err != nil {
			t.Skipf("no FIFO here: %v", err)
		}
	}
	part := filepath.Join(dir, "part.j")
	done := make(chan string, 1)
	go func() {
		cand, _ := findIncluder(part, 1)
		if _, ok := findDotfile(dir); ok {
			cand = "a FIFO as .jennifer-lint"
		}
		if base := overlayBaseFor(filepath.Join(dir, "a_test.j")); base != "" {
			cand = base
		}
		done <- cand
	}()
	select {
	case got := <-done:
		if got != filepath.Join(dir, "z.j") {
			t.Errorf("includer %q", got)
		}
	case <-time.After(testslow.Scale(20 * time.Second)):
		t.Fatal("the search for the including file hangs on a FIFO")
	}
}

// A program that leaves the terminal raw gets it restored by test and profile
// as by run, and a signal that ends the debugger at its raw prompt restores it.
func TestTerminalRestoredOnExit(t *testing.T) {
	script, err := exec.LookPath("script")
	if err != nil {
		t.Skip("no script(1) for a pty")
	}
	if out, err := exec.Command(script, "-qc", "stty -a", "/dev/null").CombinedOutput(); err != nil || !strings.Contains(string(out), " icanon") {
		t.Skipf("script gives no pty: %v %s", err, out)
	}
	bin := profileBinary(t)
	dir := t.TempDir()
	writeTemp2(t, dir, map[string]string{
		"raw.j":      "use term;\ndef st as term.State init term.makeRaw(\"stdin\");\n",
		"raw_only.j": "use term;\nfunc testRaw() {\n    term.makeRaw(\"stdin\");\n}\n",
		"idle.j":     "def x as int init 1;\n",
	})
	debug := func(sig string) string {
		return `sh -c '(n=0; until stty -a </dev/tty | grep -q -e -icanon || [ $n -gt 400 ]; do n=$((n+1)); sleep 0.05; done; echo raw seen >&2; kill -` +
			sig + ` $$) & exec ` + bin + ` debug idle.j'`
	}
	for name, c := range map[string]struct {
		cmdline string
		sig     os.Signal
	}{
		"profile":    {bin + " profile raw.j", nil},
		"test":       {bin + " test raw_only.j", nil},
		"debug TERM": {debug("TERM"), syscall.SIGTERM},
		"debug HUP":  {debug("HUP"), syscall.SIGHUP},
		"debug INT":  {debug("INT"), syscall.SIGINT},
	} {
		t.Run(name, func(t *testing.T) {
			if c.sig != nil && signal.Ignored(c.sig) {
				t.Skipf("the test run ignores %v (nohup, a background job), so the debugger does too", c.sig)
			}
			cmd := exec.Command(script, "-qc", c.cmdline+"; echo; echo after; stty -a", "/dev/null")
			cmd.Dir = dir
			timer := time.AfterFunc(testslow.Scale(60*time.Second), func() { _ = cmd.Process.Kill() })
			defer timer.Stop()
			out, _ := cmd.CombinedOutput()
			_, after, ok := strings.Cut(string(out), "after")
			if !ok || !strings.Contains(after, " icanon") || !strings.Contains(after, " echo ") {
				t.Errorf("the terminal is left raw:\n%s", out)
			}
		})
	}
}

// A signal that ends the runner of isolated tests ends the running test too.
func TestSignalEndsTheIsolatedTest(t *testing.T) {
	bin := profileBinary(t)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	// The shell's parent is the process of the isolated test.
	writeTemp2(t, dir, map[string]string{"slow.j": fmt.Sprintf(
		"use os;\nuse time;\nfunc testSlow() {\n    os.run([\"sh\", \"-c\", 'echo $PPID > \"$0\"', %q]);\n    time.sleep(time.fromMilliseconds(120000));\n}\n", pidFile)})
	cmd := exec.Command(bin, "test", "--isolated", filepath.Join(dir, "slow.j"))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	go func() {
		for sc := bufio.NewScanner(out); sc.Scan(); {
			t.Log(sc.Text())
		}
	}()
	deadline := time.Now().Add(testslow.Scale(20 * time.Second))
	pid := 0
	for pid == 0 {
		if b, _ := os.ReadFile(pidFile); strings.HasSuffix(string(b), "\n") {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if time.Now().After(deadline) {
			t.Fatal("the isolated test never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if ws := cmd.ProcessState.Sys().(syscall.WaitStatus); !ws.Signaled() || ws.Signal() != syscall.SIGTERM {
		t.Errorf("the runner ended with %v, want SIGTERM", cmd.ProcessState)
	}
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the isolated test still runs")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
