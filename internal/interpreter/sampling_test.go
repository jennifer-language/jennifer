// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package interpreter_test

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	channellib "jennifer-lang.dev/jennifer/internal/lib/channel"
	iolib "jennifer-lang.dev/jennifer/internal/lib/io"
	listslib "jennifer-lang.dev/jennifer/internal/lib/lists"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// stackSample is one RecordSamples call: the stack's lines, outermost first.
type stackSample struct {
	lines []int
	n     int64
	wait  bool
}

// stackRecorder is a Sampler keeping every call.
type stackRecorder struct {
	mu      sync.Mutex
	samples []stackSample
}

func (r *stackRecorder) RecordSamples(stack []interpreter.SampleFrame, n int64, wait bool) {
	s := stackSample{n: n, wait: wait}
	for _, f := range stack {
		s.lines = append(s.lines, f.Line)
	}
	r.mu.Lock()
	r.samples = append(r.samples, s)
	r.mu.Unlock()
}

// sum adds the samples matching keep.
func (r *stackRecorder) sum(keep func(s stackSample) bool) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for _, s := range r.samples {
		if keep(s) {
			n += s.n
		}
	}
	return n
}

func leaf(s stackSample) int { return s.lines[len(s.lines)-1] }

func onStack(s stackSample, line int) bool {
	for _, l := range s.lines {
		if l == line {
			return true
		}
	}
	return false
}

// runSampled runs src with sampling every millisecond and returns the samples
// and the program's output.
func runSampled(t *testing.T, src string) (*stackRecorder, string) {
	t.Helper()
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := interpreter.New()
	var out bytes.Buffer
	in.Out = &out
	iolib.Install(in)
	listslib.Install(in)
	tasklib.Install(in)
	timelib.Install(in)
	channellib.Install(in)
	rec := &stackRecorder{}
	var tick atomic.Int64
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tk := time.NewTicker(time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-tk.C:
				tick.Add(1)
			case <-done:
				return
			}
		}
	}()
	in.SetProfiler(&waitRecorder{}, false, false, false)
	in.SetSampler(rec, &tick)
	runErr := in.Run(prog)
	close(done)
	wg.Wait()
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	return rec, out.String()
}

// Every running task is sampled: three spawned workers each get their own
// stacks, rooted at the spawn body's statement and ending in the worker's
// loop, while the main task's samples sit in task.waitAll as waits.
func TestSampleStacksAcrossTasks(t *testing.T) {
	rec, _ := runSampled(t, `use task; use time;
func spin(ms as int) as int {
    def deadline as int init time.unixMilliseconds(time.now()) + $ms;
    def n as int init 0;
    while (time.unixMilliseconds(time.now()) < $deadline) {
        $n = $n + 1;
    }
    return $n;
}
def ts as list of task of int init [];
for (def k in [1, 2, 3]) { $ts[] = spawn { return spin(150); }; }
task.waitAll($ts);
`)
	workers := rec.sum(func(s stackSample) bool {
		return !s.wait && s.lines[0] == 11 && len(s.lines) >= 2 && (leaf(s) == 5 || leaf(s) == 6)
	})
	mainWait := rec.sum(func(s stackSample) bool { return s.wait && len(s.lines) == 1 && s.lines[0] == 12 })
	stray := rec.sum(func(s stackSample) bool { return s.wait && leaf(s) != 12 })
	if mainWait < 50 {
		t.Fatalf("main task: %d wait samples in task.waitAll, want about 150", mainWait)
	}
	// Each tick samples every live task, so the three workers together get
	// about three samples for each of the main task's.
	if workers < 2*mainWait {
		t.Errorf("workers got %d samples, main %d: each task should be sampled", workers, mainWait)
	}
	if stray != 0 {
		t.Errorf("%d wait samples outside task.waitAll", stray)
	}
}

// Samples taken inside a blocking builtin (blockingBuiltins) are waits, on
// the statement calling it; a builtin that computes (lists.sort) and an
// interpreted loop are running samples.
func TestSampleWaitsApart(t *testing.T) {
	rec, _ := runSampled(t, `use time; use channel; use task; use lists;
time.sleep(time.fromMilliseconds(100));
def c as channel of int init channel.make(1);
def w as task of int init spawn { time.sleep(time.fromMilliseconds(100)); channel.send($c, 1); return 0; };
def got as int init channel.recv($c);
def xs as list of int init [];
for (def j in 0..20000) { $xs[] = ($j * 7919) % 100003; }
def deadline as int init time.unixMilliseconds(time.now()) + 100;
while (time.unixMilliseconds(time.now()) < $deadline) { def ys as list of int init lists.sort($xs); }
task.wait($w);
`)
	for _, c := range []struct {
		line int
		what string
	}{{2, "time.sleep"}, {5, "channel.recv"}} {
		wait := rec.sum(func(s stackSample) bool { return s.wait && leaf(s) == c.line })
		busy := rec.sum(func(s stackSample) bool { return !s.wait && leaf(s) == c.line })
		if wait < 50 || busy > wait/4 {
			t.Errorf("line %d (%s): %d wait and %d running samples, want about 100 wait", c.line, c.what, wait, busy)
		}
	}
	sortBusy := rec.sum(func(s stackSample) bool { return !s.wait && onStack(s, 9) })
	sortWait := rec.sum(func(s stackSample) bool { return s.wait && onStack(s, 9) })
	if sortBusy < 50 || sortWait != 0 {
		t.Errorf("line 9 (lists.sort loop): %d running and %d wait samples, want about 100 running", sortBusy, sortWait)
	}
}

// The roadmap's check (M30.22): an interpreted loop and a builtin-bound loop
// each get their measured share of the samples, within a few percent. The
// statement profile, which times every statement, puts the interpreted loop
// at several times its share.
//
// The shares are statistical, and a loaded runner skews one run, so the check
// passes when one of three attempts is within bounds; a wrong attribution
// fails all three (M31.29).
func TestSampleAttributionMatchesMeasuredShare(t *testing.T) {
	var fails []string
	for attempt := 1; attempt <= 3; attempt++ {
		msg := sampleAttributionAttempt(t)
		if msg == "" {
			return
		}
		fails = append(fails, fmt.Sprintf("attempt %d: %s", attempt, msg))
	}
	t.Error(strings.Join(fails, "\n"))
}

// sampleAttributionAttempt runs the two loops once and returns what was out
// of bounds, or "".
func sampleAttributionAttempt(t *testing.T) string {
	t.Helper()
	rec, out := runSampled(t, `use lists; use time; use io;
func cpuLoop(n as int) as int {
    def total as int init 0;
    def i as int init 0;
    while ($i < $n) {
        $total = $total + $i % 7;
        $i = $i + 1;
    }
    return $total;
}
func sortLoop(xs as list of int, reps as int) as int {
    def k as int init 0;
    def s as int init 0;
    while ($k < $reps) {
        def ys as list of int init lists.sort($xs);
        $s = $s + $ys[0];
        $k = $k + 1;
    }
    return $s;
}
def xs as list of int init [];
for (def j in 0..20000) { $xs[] = ($j * 7919) % 100003; }
def t0 as int init time.unixNanos(time.now());
cpuLoop(1000000);
def t1 as int init time.unixNanos(time.now());
sortLoop($xs, 20);
def t2 as int init time.unixNanos(time.now());
io.printf("%d %d\n", $t1 - $t0, $t2 - $t1);
`)
	var cpuNs, sortNs int64
	if _, err := fmt.Sscan(out, &cpuNs, &sortNs); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	cpu := rec.sum(func(s stackSample) bool { return onStack(s, 24) })
	sort := rec.sum(func(s stackSample) bool { return onStack(s, 26) })
	if cpu+sort < 100 {
		return fmt.Sprintf("only %d samples in the two loops", cpu+sort)
	}
	var msgs []string
	measured := float64(cpuNs) / float64(cpuNs+sortNs)
	sampled := float64(cpu) / float64(cpu+sort)
	if math.Abs(measured-sampled) > 0.05 {
		msgs = append(msgs, fmt.Sprintf("interpreted loop: measured share %.1f%%, sampled %.1f%% (%d of %d samples)",
			100*measured, 100*sampled, cpu, cpu+sort))
	}
	// Line attribution: inside sortLoop nearly every sample is on the sort.
	onSort := rec.sum(func(s stackSample) bool { return leaf(s) == 15 })
	if float64(onSort) < 0.8*float64(sort) {
		msgs = append(msgs, fmt.Sprintf("lists.sort line: %d of sortLoop's %d samples", onSort, sort))
	}
	return strings.Join(msgs, "; ")
}
