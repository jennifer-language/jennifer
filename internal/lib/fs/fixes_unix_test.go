// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build unix

package fslib_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fs.close on a handle a task is blocked reading (a FIFO with no data) wakes
// that read with kind "closed"; close waited for the read's lock before.
func TestCloseWakesBlockedRead(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "p")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	// Hold the write end open (no data) so the reader blocks, not sees EOF.
	go func() {
		w, err := os.OpenFile(pipe, os.O_WRONLY, 0)
		if err == nil {
			time.Sleep(5 * time.Second)
			w.Close()
		}
	}()
	done := make(chan struct{})
	var out string
	var err error
	go func() {
		defer close(done)
		out, err = runProg(t, fmt.Sprintf(`use io; use fs; use task;
def f as fs.File init fs.open(%q, "read");
def r as task of string init spawn {
    try { return fs.readLine($f); } catch (e) { return $e.kind; }
};
def n as int init 0;
while ($n < 2000000) { $n = $n + 1; }
fs.close($f);
io.printf("%%s\n", task.wait($r));`, pipe))
	}()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("fs.close did not wake the blocked read")
	}
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "closed" {
		t.Fatalf("got %q, want kind closed", out)
	}
}

// mtimeNanos holds years 1678 to 2262; a time outside is an error, not a
// wrapped number. (Set with UtimesNano: os.Chtimes itself goes through
// UnixNano and cannot set such a time.)
func TestMtimeOutsideNanosRange(t *testing.T) {
	file := filepath.Join(t.TempDir(), "future")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sec := time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	ts := []syscall.Timespec{{Sec: sec}, {Sec: sec}}
	if err := syscall.UtimesNano(file, ts); err != nil {
		t.Skip("utimes:", err)
	}
	_, err := runProg(t, fmt.Sprintf(`use fs; def n as int init fs.stat(%q).mtimeNanos;`, file))
	if err == nil || !strings.Contains(err.Error(), "outside the range mtimeNanos holds") {
		t.Fatalf("want the range error, got %v", err)
	}
}
