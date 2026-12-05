// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// --sample and --rate parse strictly: the interval is whole milliseconds
// from 1 to 1000, --rate needs --sample, and --sample is neither --allocs
// nor the trace format.
func TestProfileSampleFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--rate", "10", "x.j"},
		{"--sample", "--rate", "0", "x.j"},
		{"--sample", "--rate", "-5", "x.j"},
		{"--sample", "--rate", "1001", "x.j"},
		{"--sample", "--rate", "100000000000000000000", "x.j"},
		{"--sample", "--rate", "2.5", "x.j"},
		{"--sample", "--rate", "10ms", "x.j"},
		{"--sample", "--rate=", "x.j"},
		{"--sample", "--rate"},
		{"--sample", "--allocs", "x.j"},
		{"--sample", "--format=trace", "x.j"},
		{"--sample", "--format=pprof", "--top", "3", "x.j"},
	} {
		if _, ok := parseProfileArgs(args); ok {
			t.Errorf("%v should be rejected", args)
		}
	}
	opts, ok := parseProfileArgs([]string{"--sample", "x.j"})
	if !ok || !opts.sample || opts.rate != 10*time.Millisecond {
		t.Errorf("default rate: %+v", opts)
	}
	for _, c := range []struct {
		args []string
		rate time.Duration
	}{
		{[]string{"--sample", "--rate", "1", "x.j"}, time.Millisecond},
		{[]string{"--sample", "--rate=1000", "--by=function", "--top", "2", "x.j"}, time.Second},
		{[]string{"--rate=25", "--sample", "--format=pprof", "x.j"}, 25 * time.Millisecond},
	} {
		opts, ok := parseProfileArgs(c.args)
		if !ok || opts.rate != c.rate {
			t.Errorf("%v: ok %v rate %v", c.args, ok, opts.rate)
		}
	}
}

// sampleRowAt returns SELF, WAIT and CUM of the sampling table's row at pos.
func sampleRowAt(t *testing.T, out, pos string) (self, wait, cum int) {
	t.Helper()
	f := rowAt(out, pos)
	if f == nil {
		t.Fatalf("no row at %s:\n%s", pos, out)
	}
	n := func(s string) int {
		v, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("row at %s: %q is not a count:\n%s", pos, s, out)
		}
		return v
	}
	return n(f[0]), n(f[2]), n(f[3])
}

// A sampled run attributes a module's busy loop to the module's lines, its
// sleep to WAIT, and rolls up per function; the pprof form is a gzipped
// profile with the sampling sample types.
func TestProfileSampleRun(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "busy.j"), []byte(`use time;
export func spin(ms as int) as int {
    def deadline as int init time.unixMilliseconds(time.now()) + $ms;
    def n as int init 0;
    while (time.unixMilliseconds(time.now()) < $deadline) {
        $n = $n + 1;
    }
    return $n;
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, "main.j")
	if err := os.WriteFile(main, []byte(`use time;
import "./busy.j" as busy;
busy.spin(150);
time.sleep(time.fromMilliseconds(150));
`), 0o644); err != nil {
		t.Fatal(err)
	}

	out := profileOut(t, main, "--sample", "--rate", "2")
	if !strings.Contains(out, "Jennifer sampling profile:") || !strings.Contains(out, "a sample every 2ms") {
		t.Fatalf("header:\n%s", out)
	}
	self, wait, cum := sampleRowAt(t, out, "main.j:3:1")
	if self > cum/4 || wait != 0 || cum < 30 {
		t.Errorf("busy.spin call: self %d wait %d cum %d, want the samples in the module", self, wait, cum)
	}
	modSelf := 0
	for _, pos := range []string{"busy.j:5:5", "busy.j:6:9"} {
		s, w, _ := sampleRowAt(t, out, pos)
		modSelf += s
		if w != 0 {
			t.Errorf("%s: %d wait samples in a busy loop", pos, w)
		}
	}
	if modSelf < cum/2 {
		t.Errorf("module loop: %d of the call's %d samples", modSelf, cum)
	}
	self, wait, _ = sampleRowAt(t, out, "main.j:4:1")
	if wait < 30 || self > wait/4 {
		t.Errorf("time.sleep: self %d wait %d, want the samples as WAIT", self, wait)
	}

	byFn := profileOut(t, main, "--sample", "--rate", "2", "--by=function")
	if f := rowAt(byFn, "busy.j:2:8"); f == nil || f[5] != "spin" {
		t.Errorf("--by=function: no spin row:\n%s", byFn)
	}

	pb := profileOut(t, main, "--sample", "--format=pprof")
	gr, err := gzip.NewReader(strings.NewReader(pb))
	if err != nil {
		t.Fatalf("pprof output is not gzip: %v", err)
	}
	raw, err := io.ReadAll(gr)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"samples", "wait", "wall", "spin", "<top level>"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Errorf("pprof string table missing %q", want)
		}
	}
}
