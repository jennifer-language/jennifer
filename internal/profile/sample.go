// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Sampling bounds for StartSampling (and `jennifer profile --rate`): a tick
// more often than every millisecond costs more than it tells, and one slower
// than a second leaves most runs with no samples at all.
const (
	MinSampleInterval     = time.Millisecond
	MaxSampleInterval     = time.Second
	DefaultSampleInterval = 10 * time.Millisecond
)

// SampleFrame is one statement on a sampled stack; the same unnamed struct
// type as interpreter.SampleFrame, so Collector implements
// interpreter.Sampler without this package importing the interpreter.
type SampleFrame = struct {
	File      string
	Line, Col int
}

// stackSample aggregates the samples of one distinct stack.
type stackSample struct {
	frames []posKey // outermost first
	busy   int64    // samples taken while running
	wait   int64    // samples taken while blocked in a builtin that waits
}

// StartSampling starts the sampling clock: every interval it advances the tick
// counter that the interpreter's tasks read (interpreter.SetSampler). It
// returns that counter and a stop function, which waits for the clock to end.
// The interval must lie within MinSampleInterval and MaxSampleInterval.
func (c *Collector) StartSampling(interval time.Duration) (*atomic.Int64, func()) {
	if interval < MinSampleInterval || interval > MaxSampleInterval {
		panic(fmt.Sprintf("profile: sampling interval %v out of range", interval))
	}
	c.mu.Lock()
	c.interval = interval
	c.mu.Unlock()
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				c.tick.Add(1)
			case <-done:
				return
			}
		}
	}()
	var once atomic.Bool
	return &c.tick, func() {
		if once.CompareAndSwap(false, true) {
			close(done)
			<-ended
		}
	}
}

// RecordSamples adds n samples of stack (outermost first), as waiting when
// wait is set. It implements interpreter.Sampler.
func (c *Collector) RecordSamples(stack []SampleFrame, n int64, wait bool) {
	if n <= 0 || len(stack) == 0 {
		return
	}
	var key strings.Builder
	frames := make([]posKey, len(stack))
	for k, f := range stack {
		frames[k] = posKey{f.File, f.Line, f.Col}
		key.WriteString(f.File)
		key.WriteByte(0)
		key.WriteString(strconv.Itoa(f.Line))
		key.WriteByte(':')
		key.WriteString(strconv.Itoa(f.Col))
		key.WriteByte(0)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.samples[key.String()]
	if s == nil {
		s = &stackSample{frames: frames}
		c.samples[key.String()] = s
	}
	if wait {
		s.wait += n
	} else {
		s.busy += n
	}
}

// samplesSnapshot copies the recorded stacks and the interval under the lock.
func (c *Collector) samplesSnapshot() ([]stackSample, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]stackSample, 0, len(c.samples))
	for _, s := range c.samples {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return stackLess(out[i].frames, out[j].frames) })
	return out, c.interval
}

// stackLess orders stacks by their frames, for a stable output.
func stackLess(a, b []posKey) bool {
	for k := 0; k < len(a) && k < len(b); k++ {
		if a[k] != b[k] {
			return a[k].less(b[k])
		}
	}
	return len(a) < len(b)
}

// sampleRow is one statement's or one function's share of the samples.
type sampleRow struct {
	posKey        // the statement, or the function's declaration
	name   string // function: its name, "" for a file's top level
	self   int64  // running samples with this as the innermost statement / function
	wait   int64  // waiting samples with this as the innermost statement / function
	cum    int64  // samples with this anywhere on the stack, counted once per sample
}

// sampleRows aggregates the stacks per statement, or per function when
// byFunc is set. It also returns the busy and waiting sample totals.
func sampleRows(stacks []stackSample, fi funcIndex, byFunc bool) (rows []*sampleRow, busy, wait int64) {
	type fnKey struct{ file, name string }
	byPos := map[posKey]*sampleRow{}
	byFn := map[fnKey]*sampleRow{}
	get := func(p posKey) *sampleRow {
		if !byFunc {
			r := byPos[p]
			if r == nil {
				r = &sampleRow{posKey: p}
				byPos[p] = r
			}
			return r
		}
		reg, ok := fi.region(p)
		name := ""
		if ok {
			name = reg.name
		}
		k := fnKey{p.file, name}
		r := byFn[k]
		if r == nil {
			r = &sampleRow{posKey: posKey{file: p.file}, name: name}
			if name != "" {
				r.posKey = posKey{p.file, reg.line, reg.col}
			}
			byFn[k] = r
		}
		return r
	}
	for _, s := range stacks {
		busy += s.busy
		wait += s.wait
		seen := map[*sampleRow]bool{}
		for _, f := range s.frames {
			r := get(f)
			if !seen[r] {
				seen[r] = true
				r.cum += s.busy + s.wait
			}
		}
		leaf := get(s.frames[len(s.frames)-1])
		leaf.self += s.busy
		leaf.wait += s.wait
	}
	for _, r := range byPos {
		rows = append(rows, r)
	}
	for _, r := range byFn {
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.cum != b.cum {
			return a.cum > b.cum
		}
		if a.self != b.self {
			return a.self > b.self
		}
		if a.wait != b.wait {
			return a.wait > b.wait
		}
		if a.posKey != b.posKey {
			return a.posKey.less(b.posKey)
		}
		return a.name < b.name
	})
	return rows, busy, wait
}

// pct renders n as a share of total with one decimal.
func pct(n, total int64) string {
	if total == 0 {
		return "0.0%"
	}
	return strconv.FormatFloat(100*float64(n)/float64(total), 'f', 1, 64) + "%"
}

// tableSamples renders the sampling profile (`jennifer profile --sample`).
func (c *Collector) tableSamples(w io.Writer) {
	stacks, interval := c.samplesSnapshot()
	v := c.viewSnapshot()
	fi := c.funcIndex()
	rows, busy, wait := sampleRows(stacks, fi, v.ByFunction)
	total := busy + wait

	fmt.Fprintf(w, "Jennifer sampling profile: %s, a sample every %s\n", c.runLine(), interval)
	fmt.Fprintln(w, "SELF counts the samples taken in this statement itself, WAIT those taken while it was")
	fmt.Fprintln(w, "blocked in a builtin that waits (time.sleep, channel.recv, task.wait, httpd.accept, net")
	fmt.Fprintln(w, "reads), CUM those with it anywhere on the stack. Every task is sampled, so the shares")
	fmt.Fprintln(w, "are of all samples of all tasks.")
	fmt.Fprintln(w)

	what := "positions"
	header := []string{"SELF", "SELF%", "WAIT", "CUM", "CUM%", "FUNCTION", "POSITION", "SOURCE"}
	right := []bool{true, true, true, true, true, false, false, false}
	if v.ByFunction {
		what = "functions"
		header, right = header[:7], right[:7]
	}
	var grid [][]string
	for _, r := range rows {
		fn, where := r.name, ""
		if v.ByFunction {
			where = v.posString(r.posKey)
			if fn == "" {
				fn, where = topLevelName, v.displayPath(r.file)
			}
		} else {
			fn, where = fi.name(r.posKey), v.posString(r.posKey)
		}
		if !v.keep(r.posKey, fn) {
			continue
		}
		if v.Top > 0 && len(grid) >= v.Top {
			break
		}
		row := []string{
			strconv.FormatInt(r.self, 10), pct(r.self, total), strconv.FormatInt(r.wait, 10),
			strconv.FormatInt(r.cum, 10), pct(r.cum, total), fn, where,
		}
		if !v.ByFunction {
			row = append(row, c.source(r.file, r.line))
		}
		grid = append(grid, row)
	}
	writeGrid(w, header, grid, right)
	shownNote(w, len(grid), len(rows), what)
	fmt.Fprintln(w)
	fmt.Fprintf(w, "%d %s, %d samples: %d running, %d waiting (%s of task time)\n",
		len(rows), what, total, busy, wait, dur(time.Duration(total)*interval))
}

// pprofSamples writes the sampling profile's sample types, samples, locations
// and functions into prof. Each sample is one distinct stack, leaf first, with
// the values [samples, wait]; samples (running) is the default type.
func (c *Collector) pprofSamples(prof *pbuf, st *stringTable, fi funcIndex) {
	stacks, interval := c.samplesSnapshot()
	prof.msgField(1, valueType(st.intern("samples"), st.intern("count")))
	prof.msgField(1, valueType(st.intern("wait"), st.intern("count")))

	type fnKey struct{ file, name string }
	funcIDs := map[fnKey]uint64{}
	locIDs := map[posKey]uint64{}
	loc := func(p posKey) uint64 {
		if id, ok := locIDs[p]; ok {
			return id
		}
		name, startLine := topLevelName, 0
		if r, ok := fi.region(p); ok && r.name != "" {
			name, startLine = r.name, r.line
		}
		k := fnKey{p.file, name}
		fid, ok := funcIDs[k]
		if !ok {
			fid = uint64(len(funcIDs) + 1)
			funcIDs[k] = fid
			var fn pbuf
			fn.uint64Field(1, fid)
			fn.int64Field(2, st.intern(name))
			fn.int64Field(3, st.intern(name))
			fn.int64Field(4, st.intern(p.file))
			fn.int64Field(5, int64(startLine))
			prof.msgField(5, fn.buf)
		}
		id := uint64(len(locIDs) + 1)
		locIDs[p] = id
		var ln pbuf
		ln.uint64Field(1, fid)
		ln.int64Field(2, int64(p.line))
		var l pbuf
		l.uint64Field(1, id)
		l.msgField(4, ln.buf)
		prof.msgField(4, l.buf)
		return id
	}
	for _, s := range stacks {
		ids := make([]uint64, len(s.frames))
		for k, f := range s.frames {
			ids[len(s.frames)-1-k] = loc(f) // leaf first
		}
		var sp pbuf
		sp.packedUint64(1, ids)
		sp.packedInt64(2, []int64{s.busy, s.wait})
		prof.msgField(2, sp.buf)
	}
	c.mu.Lock()
	start, end := c.wallStart, c.wallEnd
	c.mu.Unlock()
	if !start.IsZero() {
		if end.IsZero() {
			end = time.Now()
		}
		prof.int64Field(10, int64(end.Sub(start))) // duration_nanos
	}
	prof.msgField(11, valueType(st.intern("wall"), st.intern("nanoseconds"))) // period_type
	prof.int64Field(12, int64(interval))                                      // period
	prof.int64Field(14, st.intern("samples"))                                 // default_sample_type
}
