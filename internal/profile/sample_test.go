// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/profile"
	"jennifer-lang.dev/jennifer/internal/testslow"
)

const sampleProg = `func fib(n as int) as int {
    if ($n < 2) { return $n; }
    return fib($n - 1) + fib($n - 2);
}
fib(20);
time.sleep(time.fromMilliseconds(20));
`

// sampleCollector records a fixed set of samples against sampleProg: a
// recursive stack (line 3 twice), a shallow one, and a wait.
func sampleCollector(t *testing.T, v profile.View) (*profile.Collector, string) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "f.j")
	if err := os.WriteFile(file, []byte(sampleProg), 0o644); err != nil {
		t.Fatal(err)
	}
	c := profile.NewCollector(profile.ModeSample, 0)
	c.DeclareFunc("fib", file, 1, 1, [][2]int{{2, 5}, {3, 5}})
	c.DeclareFunc("", file, 5, 1, nil)
	c.DeclareFunc("", file, 6, 1, nil)
	f := func(line, col int) profile.SampleFrame { return profile.SampleFrame{File: file, Line: line, Col: col} }
	c.RecordSamples([]profile.SampleFrame{f(5, 1), f(3, 5), f(3, 5), f(2, 5)}, 6, false)
	c.RecordSamples([]profile.SampleFrame{f(5, 1), f(3, 5)}, 2, false)
	c.RecordSamples([]profile.SampleFrame{f(6, 1)}, 2, true)
	c.RecordSamples(nil, 5, false)                           // no stack: dropped
	c.RecordSamples([]profile.SampleFrame{f(6, 1)}, 0, true) // no samples: dropped
	v.WorkDir = dir
	c.SetView(v)
	_, stop := c.StartSampling(profile.DefaultSampleInterval)
	stop()
	return c, dir
}

func sampleTable(t *testing.T, v profile.View) string {
	t.Helper()
	c, _ := sampleCollector(t, v)
	var b bytes.Buffer
	c.Table(&b)
	return b.String()
}

// tableRows returns the rows of a rendered table: the lines under the header
// row, up to the first blank line.
func tableRows(out string) [][]string {
	var rows [][]string
	in := false
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) > 1 && f[0] == "SELF" && f[1] == "SELF%":
			in = true
		case in && len(f) == 0:
			return rows
		case in && f[0] != "(showing":
			rows = append(rows, f)
		}
	}
	return rows
}

// Per statement: SELF and WAIT go to the innermost statement, CUM to every
// statement on the stack once per sample (the recursive line 3 counts its
// six samples once), shares are of all samples, rows by CUM then SELF.
func TestSampleStatementTable(t *testing.T) {
	out := sampleTable(t, profile.View{})
	if !strings.Contains(out, "Jennifer sampling profile:") || !strings.Contains(out, "a sample every 10ms") {
		t.Fatalf("header missing:\n%s", out)
	}
	want := [][]string{
		{"2", "20.0%", "0", "8", "80.0%", "fib", "f.j:3:5"},
		{"0", "0.0%", "0", "8", "80.0%", "<top", "level>", "f.j:5:1"},
		{"6", "60.0%", "0", "6", "60.0%", "fib", "f.j:2:5"},
		{"0", "0.0%", "2", "2", "20.0%", "<top", "level>", "f.j:6:1"},
	}
	rows := tableRows(out)
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d:\n%s", len(rows), len(want), out)
	}
	for k, w := range want {
		if got := strings.Join(rows[k][:len(w)], " "); got != strings.Join(w, " ") {
			t.Errorf("row %d: got %q, want %q", k, got, strings.Join(w, " "))
		}
	}
	if !strings.Contains(rows[0][len(rows[0])-1], ";") || !strings.Contains(out, "return fib($n - 1) + fib($n - 2);") {
		t.Errorf("source column missing:\n%s", out)
	}
	if !strings.Contains(out, "4 positions, 10 samples: 8 running, 2 waiting (100ms of task time)") {
		t.Errorf("summary missing:\n%s", out)
	}
}

// Per function: a function's CUM counts each sample once however often it
// is on the stack; the file's top level holds every sample.
func TestSampleFunctionTable(t *testing.T) {
	out := sampleTable(t, profile.View{ByFunction: true})
	want := [][]string{
		{"0", "0.0%", "2", "10", "100.0%", "<top", "level>", "f.j"},
		{"8", "80.0%", "0", "8", "80.0%", "fib", "f.j:1:1"},
	}
	rows := tableRows(out)
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d:\n%s", len(rows), len(want), out)
	}
	for k, w := range want {
		if got := strings.Join(rows[k], " "); got != strings.Join(w, " ") {
			t.Errorf("row %d: got %q, want %q", k, got, strings.Join(w, " "))
		}
	}
	if !strings.Contains(out, "2 functions, 10 samples") {
		t.Errorf("summary missing:\n%s", out)
	}
}

// --top and --focus cut the rows; the summary still covers every sample.
func TestSampleTopAndFocus(t *testing.T) {
	out := sampleTable(t, profile.View{Top: 1})
	if rows := tableRows(out); len(rows) != 1 || !strings.Contains(out, "(showing 1 of 4 positions)") {
		t.Errorf("--top 1:\n%s", out)
	}
	c, _ := sampleCollector(t, profile.View{})
	v := profile.View{Focus: mustRegexp(t, "^fib$")}
	c.SetView(v)
	var b bytes.Buffer
	c.Table(&b)
	rows := tableRows(b.String())
	if len(rows) != 2 || !strings.Contains(b.String(), "10 samples") {
		t.Errorf("--focus fib:\n%s", b.String())
	}
	for _, r := range rows {
		if r[5] != "fib" {
			t.Errorf("--focus kept %v", r)
		}
	}
}

// The pprof form carries one sample per distinct stack, leaf first, with the
// values [samples, wait], samples the default type and the interval as the
// period.
func TestSamplePprof(t *testing.T) {
	c, dir := sampleCollector(t, profile.View{})
	var b bytes.Buffer
	if err := c.Pprof(&b); err != nil {
		t.Fatal(err)
	}
	p := decodePprof(t, gunzip(t, b.Bytes()))
	if got := strings.Join(p.sampleTypes, ","); got != "samples/count,wait/count" {
		t.Errorf("sample types %q", got)
	}
	if p.defaultType != "samples" || p.periodType != "wall/nanoseconds" || p.period != int64(10*time.Millisecond) {
		t.Errorf("default %q, period %s %d", p.defaultType, p.periodType, p.period)
	}
	file := filepath.Join(dir, "f.j")
	got := map[string]string{}
	for _, s := range p.samples {
		var frames []string
		for _, id := range s.locs {
			l := p.locs[id]
			if l.file != file {
				t.Errorf("location file %q", l.file)
			}
			frames = append(frames, l.fn+":"+itoa(l.line))
		}
		got[strings.Join(frames, " ")] = itoa(int(s.values[0])) + "/" + itoa(int(s.values[1]))
	}
	want := map[string]string{
		"fib:2 fib:3 fib:3 <top level>:5": "6/0",
		"fib:3 <top level>:5":             "2/0",
		"<top level>:6":                   "0/2",
	}
	if len(got) != len(want) {
		t.Fatalf("samples %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("sample %q: got %q, want %q", k, got[k], v)
		}
	}
}

// RecordSamples is called from every task's goroutine; under -race this
// checks the collector's lock, and the counts must all arrive.
func TestSampleConcurrentRecord(t *testing.T) {
	c := profile.NewCollector(profile.ModeSample, 0)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for k := 0; k < 200; k++ {
				c.RecordSamples([]profile.SampleFrame{{File: "a.j", Line: 1, Col: 1}, {File: "a.j", Line: 2 + k%3, Col: 5}}, 1, g%2 == 0)
			}
		}(g)
	}
	var b bytes.Buffer
	c.Table(&b) // a render while recording
	wg.Wait()
	b.Reset()
	c.Table(&b)
	if !strings.Contains(b.String(), "1600 samples: 800 running, 800 waiting") {
		t.Errorf("counts lost:\n%s", b.String())
	}
}

// The clock advances its counter at the interval and stops on request; an
// interval outside the bounds is a programming error.
func TestStartSamplingTicks(t *testing.T) {
	c := profile.NewCollector(profile.ModeSample, 0)
	tick, stop := c.StartSampling(time.Millisecond)
	deadline := time.Now().Add(testslow.Scale(5 * time.Second))
	for tick.Load() < 5 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	stop()
	stop() // a second stop is a no-op
	n := tick.Load()
	if n < 5 {
		t.Fatalf("clock advanced %d times", n)
	}
	// stop waits for the clock goroutine to end; the sleep gives a wrong
	// one time to tick.
	time.Sleep(5 * time.Millisecond)
	if tick.Load() != n {
		t.Error("clock still running after stop")
	}
	for _, d := range []time.Duration{0, -time.Millisecond, time.Microsecond, 2 * time.Second} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("interval %v accepted", d)
				}
			}()
			c.StartSampling(d)
		}()
	}
}

// deepSamples records, rounds times, one sample at every depth of a
// recursion depth statements deep: the shape of a loop over a deep recursive
// call profiled at a high rate.
func deepSamples(c *profile.Collector, depth, rounds int) {
	stack := make([]profile.SampleFrame, 0, depth+1)
	for r := 0; r < rounds; r++ {
		stack = append(stack[:0], profile.SampleFrame{File: "d.j", Line: 9, Col: 1})
		for d := 0; d < depth; d++ {
			stack = append(stack, profile.SampleFrame{File: "d.j", Line: 3, Col: 5})
			c.RecordSamples(stack, 1, false)
		}
	}
}

// A sample adds a node only for a frame no stack had at that place before, so
// the samples of a deep recursion at every depth take memory linear in the
// depth, not quadratic; the table keeps every frame (the top-level
// statement's CUM is every sample) and pprof keeps the innermost
// maxPprofFrames under a "..." frame.
func TestSampleDeepRecursionBounded(t *testing.T) {
	const depth, rounds = 1500, 3
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	c := profile.NewCollector(profile.ModeSample, 0)
	deepSamples(c, depth, rounds)
	runtime.GC()
	runtime.ReadMemStats(&after)
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 8<<20 {
		t.Errorf("%d stacks up to %d deep hold %d MB", depth, depth, grew>>20)
	}
	runtime.KeepAlive(c)

	_, stop := c.StartSampling(profile.DefaultSampleInterval)
	stop()
	var b bytes.Buffer
	c.Table(&b)
	total := itoa(depth * rounds)
	if !strings.Contains(b.String(), "2 positions, "+total+" samples") {
		t.Errorf("summary:\n%s", b.String())
	}
	for _, r := range tableRows(b.String()) {
		if r[3] != total {
			t.Errorf("CUM of %v: want %s, every sample", r, total)
		}
	}

	b.Reset()
	if err := c.Pprof(&b); err != nil {
		t.Fatal(err)
	}
	p := decodePprof(t, gunzip(t, b.Bytes()))
	if len(p.samples) != depth {
		t.Fatalf("%d pprof samples, want %d", len(p.samples), depth)
	}
	cut := 0
	for _, s := range p.samples {
		if len(s.locs) > 129 {
			t.Fatalf("pprof sample of %d frames", len(s.locs))
		}
		if len(s.locs) == 129 {
			cut++
			if root := p.locs[s.locs[128]]; root.fn != "..." {
				t.Errorf("truncated stack's root %+v, want the ... frame", root)
			}
			if leaf := p.locs[s.locs[0]]; leaf.line != 3 {
				t.Errorf("truncated stack's leaf %+v, want line 3", leaf)
			}
		}
	}
	if cut != depth-127 {
		t.Errorf("%d truncated stacks, want %d", cut, depth-127)
	}
}

// Past the node cap a sample keeps its innermost statement alone: the store
// stops growing, SELF and WAIT stay exact, and the report says so.
func TestSampleNodeCap(t *testing.T) {
	c := profile.NewCollector(profile.ModeSample, 0)
	c.SetMaxSampleNodes(20)
	frame := func(line int) profile.SampleFrame { return profile.SampleFrame{File: "d.j", Line: line, Col: 1} }
	for i := 0; i < 1000; i++ {
		stack := []profile.SampleFrame{frame(1)}
		for d := 0; d < 10; d++ { // a new path for each i
			stack = append(stack, frame(2+i>>d&1))
		}
		c.RecordSamples(append(stack, frame(9)), 1, i%4 == 0)
	}
	_, stop := c.StartSampling(profile.DefaultSampleInterval)
	stop()
	var b bytes.Buffer
	c.Table(&b)
	if !strings.Contains(b.String(), "999 samples came after the store of distinct stacks was full (20 statements)") {
		t.Errorf("no note:\n%s", b.String())
	}
	for _, r := range tableRows(b.String()) {
		if strings.HasSuffix(r[6], ":9:1") && (r[0] != "750" || r[2] != "250" || r[3] != "1000") {
			t.Errorf("innermost statement: %v, want SELF 750, WAIT 250, CUM 1000", r)
		}
		if strings.Contains(strings.Join(r, " "), ":0:0") {
			t.Errorf("a row for the cut frames: %v", r)
		}
	}
	b.Reset()
	if err := c.Pprof(&b); err != nil {
		t.Fatal(err)
	}
	p := decodePprof(t, gunzip(t, b.Bytes()))
	if len(p.samples) != 2 {
		t.Fatalf("%d pprof samples, want the first stack and the cut one", len(p.samples))
	}
	for _, s := range p.samples {
		if len(s.locs) == 2 && (p.locs[s.locs[0]].line != 9 || p.locs[s.locs[1]].fn != "...") {
			t.Errorf("cut stack: %+v", s)
		}
	}
}
