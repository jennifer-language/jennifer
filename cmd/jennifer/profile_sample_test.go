// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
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

// sampleCounts returns SELF, WAIT and CUM of the sampling table's row at pos,
// or a message for a missing row or a bad count (for testslow.Attempts).
func sampleCounts(out, pos string) (self, wait, cum int, msg string) {
	f := rowAt(out, pos)
	if len(f) < 4 {
		return 0, 0, 0, fmt.Sprintf("no row at %s:\n%s", pos, out)
	}
	var v [3]int
	for i, k := range []int{0, 2, 3} {
		n, err := strconv.Atoi(f[k])
		if err != nil {
			return 0, 0, 0, fmt.Sprintf("row at %s: %q is not a count:\n%s", pos, f[k], out)
		}
		v[i] = n
	}
	return v[0], v[1], v[2], ""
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
busy.spin(600);
time.sleep(time.fromMilliseconds(150));
`), 0o644); err != nil {
		t.Fatal(err)
	}

	// The counts are sampled, so a loaded machine may drop ticks: a few runs,
	// any one in bounds passes. The spin is long because a busy goroutine on a
	// loaded GOMAXPROCS=1 runner lets the sampler in about every 20 ms only.
	testslow.Attempts(t, 3, func() string {
		out := profileOut(t, main, "--sample", "--rate", "2")
		if !strings.Contains(out, "Jennifer sampling profile:") || !strings.Contains(out, "a sample every 2ms") {
			t.Fatalf("header:\n%s", out)
		}
		var errs []string
		self, wait, cum, msg := sampleCounts(out, "main.j:3:1")
		if msg != "" {
			return msg
		}
		if self > cum/4 || wait != 0 || cum < 30 {
			errs = append(errs, fmt.Sprintf("busy.spin call: self %d wait %d cum %d, want the samples in the module", self, wait, cum))
		}
		// The loop's samples split between its two lines by chance; a line
		// with none has no row and counts 0.
		modSelf := 0
		for _, pos := range []string{"busy.j:5:5", "busy.j:6:9"} {
			if rowAt(out, pos) == nil {
				continue
			}
			s, w, _, msg := sampleCounts(out, pos)
			if msg != "" {
				return msg
			}
			modSelf += s
			if w != 0 {
				errs = append(errs, fmt.Sprintf("%s: %d wait samples in a busy loop", pos, w))
			}
		}
		if modSelf < cum/2 {
			errs = append(errs, fmt.Sprintf("module loop: %d of the call's %d samples", modSelf, cum))
		}
		self, wait, _, msg = sampleCounts(out, "main.j:4:1")
		if msg != "" {
			return msg
		}
		if wait < 30 || self > wait/4 {
			errs = append(errs, fmt.Sprintf("time.sleep: self %d wait %d, want the samples as WAIT", self, wait))
		}
		if errs != nil {
			return strings.Join(errs, "; ") + "\n" + out
		}
		return ""
	})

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
