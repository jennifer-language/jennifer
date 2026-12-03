// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package interpreter_test

import (
	"bytes"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	channellib "jennifer-lang.dev/jennifer/internal/lib/channel"
	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// waitRecorder is a Profiler that sums each line's self and wait time.
type waitRecorder struct {
	mu         sync.Mutex
	self, wait map[int]time.Duration
}

func (r *waitRecorder) Start(time.Time) {}
func (r *waitRecorder) RecordStmt(_ string, line, _ int, self, wait, _ time.Duration) {
	r.mu.Lock()
	r.self[line] += self
	r.wait[line] += wait
	r.mu.Unlock()
}
func (r *waitRecorder) DeclareFunc(string, string, int, int, [][2]int)            {}
func (r *waitRecorder) RecordTask()                                               {}
func (r *waitRecorder) RecordCall(string, string, int, int, time.Time, time.Time) {}
func (r *waitRecorder) RecordCallDepth(string, int, int, int)                     {}
func (r *waitRecorder) RecordEagerCopy(string, int, int, int64, string)           {}
func (r *waitRecorder) RecordSpawnCopy(string, int, int, time.Duration)           {}

// The bounded waits block like their unbounded forms, so the statement
// profiler reports their time as WAIT, not SELF: channel.selectTimeout,
// task.waitAllTimeout, os.wait / waitBytes / waitTimeout / waitBytesTimeout.
func TestProfileBoundedWaitsAreWait(t *testing.T) {
	src := `use channel; use task; use os; use time;
def c as channel of int init channel.make(1);
try { channel.selectTimeout([$c], 200); } catch (e) { }
def ts as list of task of int init [spawn { time.sleep(time.fromMilliseconds(400)); return 1; }];
try { task.waitAllTimeout($ts, 200); } catch (e) { }
def p1 as os.Process init os.spawn(["sleep", "0.2"]);
os.waitTimeout($p1, 5000);
def p2 as os.Process init os.spawn(["sleep", "0.2"]);
os.waitBytesTimeout($p2, 5000);
def p3 as os.Process init os.spawn(["sleep", "0.2"]);
os.wait($p3);
def p4 as os.Process init os.spawn(["sleep", "0.2"]);
os.waitBytes($p4);
task.waitAll($ts);
`
	prog, err := parser.Parse(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	in := interpreter.New()
	var buf bytes.Buffer
	in.Out = &buf
	channellib.Install(in)
	tasklib.Install(in)
	oslib.Install(in)
	timelib.Install(in)
	rec := &waitRecorder{self: map[int]time.Duration{}, wait: map[int]time.Duration{}}
	in.SetProfiler(rec, true, false, false)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	for line, name := range map[int]string{
		3:  "channel.selectTimeout",
		5:  "task.waitAllTimeout",
		7:  "os.waitTimeout",
		9:  "os.waitBytesTimeout",
		11: "os.wait",
		13: "os.waitBytes",
	} {
		rec.mu.Lock()
		self, wait := rec.self[line], rec.wait[line]
		rec.mu.Unlock()
		if wait < 150*time.Millisecond || self > 100*time.Millisecond {
			t.Errorf("line %d (%s): want ~200ms of wait and little self, got self %v wait %v", line, name, self, wait)
		}
	}
}
