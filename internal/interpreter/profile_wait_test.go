// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package interpreter_test

import (
	"bytes"
	"fmt"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	channellib "jennifer-lang.dev/jennifer/internal/lib/channel"
	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
	tasklib "jennifer-lang.dev/jennifer/internal/lib/task"
	timelib "jennifer-lang.dev/jennifer/internal/lib/time"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/testslow"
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
func (r *waitRecorder) DeclareFunc(string, string, int, int, [][2]int)                 {}
func (r *waitRecorder) RecordTask()                                                    {}
func (r *waitRecorder) RecordCall(string, string, int, int, time.Time, time.Time, int) {}
func (r *waitRecorder) NewTrack() int                                                  { return 1 }
func (r *waitRecorder) RecordCallDepth(string, int, int, int)                          {}
func (r *waitRecorder) RecordEagerCopy(string, int, int, int64, string)                {}
func (r *waitRecorder) RecordSpawnCopy(string, int, int, time.Duration)                {}

// The bounded waits block like their unbounded forms, so the statement
// profiler reports their time as WAIT, not SELF: channel.selectTimeout,
// task.waitAllTimeout, os.wait / waitBytes / waitTimeout / waitBytesTimeout.
// Every wait lasts at least 200 ms from its start: the task runs until the
// gate is sent, and each process until killed 200 ms after its wait blocks.
func TestProfileBoundedWaitsAreWait(t *testing.T) {
	src := `use channel; use task; use os; use time; use probe;
func killLater(p as os.Process, fn as string) as int {
    probe.parked($fn, 1);
    time.sleep(time.fromMilliseconds(200));
    os.kill($p);
    return 0;
}
def c as channel of int init channel.make(1);
try { channel.selectTimeout([$c], 200); } catch (e) { }
def gate as channel of int init channel.make(1);
def ts as list of task of int init [spawn { return channel.recv($gate); }];
try { task.waitAllTimeout($ts, 200); } catch (e) { }
def p1 as os.Process init os.spawn(["sleep", "30"]);
def k1 as task of int init spawn { return killLater($p1, "lib/os.waitTimeoutFn"); };
os.waitTimeout($p1, %[1]d);
def p2 as os.Process init os.spawn(["sleep", "30"]);
def k2 as task of int init spawn { return killLater($p2, "lib/os.waitBytesTimeoutFn"); };
os.waitBytesTimeout($p2, %[1]d);
def p3 as os.Process init os.spawn(["sleep", "30"]);
def k3 as task of int init spawn { return killLater($p3, "lib/os.waitFn"); };
os.wait($p3);
def p4 as os.Process init os.spawn(["sleep", "30"]);
def k4 as task of int init spawn { return killLater($p4, "lib/os.waitBytesFn"); };
os.waitBytes($p4);
channel.send($gate, 1);
task.waitAll($ts);
task.waitAll([$k1, $k2, $k3, $k4]);
`
	src = fmt.Sprintf(src, testslow.Scale(10*time.Second).Milliseconds())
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
	testslow.InstallProbe(in)
	rec := &waitRecorder{self: map[int]time.Duration{}, wait: map[int]time.Duration{}}
	in.SetProfiler(rec, true, false, false)
	if err := in.Run(prog); err != nil {
		t.Fatalf("run: %v", err)
	}
	for line, name := range map[int]string{
		9:  "channel.selectTimeout",
		12: "task.waitAllTimeout",
		15: "os.waitTimeout",
		18: "os.waitBytesTimeout",
		21: "os.wait",
		24: "os.waitBytes",
	} {
		rec.mu.Lock()
		self, wait := rec.self[line], rec.wait[line]
		rec.mu.Unlock()
		if wait < 200*time.Millisecond || self > testslow.Scale(100*time.Millisecond) {
			t.Errorf("line %d (%s): want ~200ms of wait and little self, got self %v wait %v", line, name, self, wait)
		}
	}
}
