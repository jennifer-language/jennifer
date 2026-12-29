// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package profile

import (
	"fmt"
	"io"
	"sort"
	"strconv"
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

// stackNode is one statement of the trie of sampled stacks: the path from
// the root to a node is a stack, outermost first, and the node holds the
// samples whose innermost statement it is. Stacks share their outer frames,
// so a sample adds a node only for a frame no stack had at that place before:
// a deep recursion sampled at every depth stores each frame once, not once
// per sampled stack. maxNodes bounds the trie for a program that takes a new
// path on nearly every sample (a recursion that branches on its data).
type stackNode struct {
	pos    posKey
	parent *stackNode
	kids   []*stackNode
	busy   int64 // samples taken while running
	wait   int64 // samples taken while blocked in a builtin that waits
	sub    int64 // busy + wait of the node and every node under it (set by sumSamples)
}

// nodeKey finds a node's child by position.
type nodeKey struct {
	parent *stackNode
	pos    posKey
}

// DefaultMaxSampleNodes is how many statements the trie holds before further
// stacks are cut: about 200 bytes each.
const DefaultMaxSampleNodes = 500_000

// maxPprofFrames caps the stack of a pprof sample: a deeper one keeps its
// innermost frames under a "..." frame (as Go's own profiles do), so the
// output stays linear in the number of stacks. The table walks the trie and
// keeps every frame.
const maxPprofFrames = 128

// truncatedName is the function of the frame that stands for the frames a
// pprof sample leaves out.
const truncatedName = "..."

// cutPos marks that frame. No statement has line 0.
var cutPos = posKey{}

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
// wait is set. It implements interpreter.Sampler and does not keep stack.
func (c *Collector) RecordSamples(stack []SampleFrame, n int64, wait bool) {
	if n <= 0 || len(stack) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	node := &c.sampleRoot
	for _, f := range stack {
		pos := posKey{f.File, f.Line, f.Col}
		next := c.sampleKids[nodeKey{node, pos}]
		if next == nil {
			if len(c.sampleKids) >= c.maxNodes {
				// Full: keep the innermost statement alone, so its SELF or WAIT
				// stays right. There are no more of these than statements.
				leaf := stack[len(stack)-1]
				node = c.kid(c.kid(&c.sampleRoot, cutPos), posKey{leaf.File, leaf.Line, leaf.Col})
				c.cutSamples += n
				break
			}
			next = c.kid(node, pos)
		}
		node = next
	}
	if wait {
		node.wait += n
	} else {
		node.busy += n
	}
}

// kid returns n's child at pos, adding it if needed. The caller holds c.mu.
func (c *Collector) kid(n *stackNode, pos posKey) *stackNode {
	k := nodeKey{n, pos}
	next := c.sampleKids[k]
	if next == nil {
		next = &stackNode{pos: pos, parent: n}
		n.kids = append(n.kids, next)
		c.sampleKids[k] = next
	}
	return next
}

// sumSamples sets sub on n and every node under it and sorts each node's
// children by position, for a stable output. The caller holds c.mu.
func sumSamples(n *stackNode) int64 {
	sort.Slice(n.kids, func(i, j int) bool { return n.kids[i].pos.less(n.kids[j].pos) })
	n.sub = n.busy + n.wait
	for _, k := range n.kids {
		n.sub += sumSamples(k)
	}
	return n.sub
}

// sampleRow is one statement's or one function's share of the samples.
type sampleRow struct {
	posKey        // the statement, or the function's declaration
	name   string // function: its name, "" for a file's top level
	self   int64  // running samples with this as the innermost statement / function
	wait   int64  // waiting samples with this as the innermost statement / function
	cum    int64  // samples with this anywhere on the stack, counted once per sample
}

// sampleRows aggregates the trie under root per statement, or per function
// when byFunc is set. It also returns the busy and waiting sample totals. The
// caller holds c.mu and has run sumSamples on root.
func sampleRows(root *stackNode, fi funcIndex, byFunc bool) (rows []*sampleRow, busy, wait int64) {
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
	// A row's CUM takes a node's whole subtree once, at the outermost node of
	// the row on the path: every sample under it has the row on its stack,
	// and an inner node of the same row (recursion) adds nothing again.
	onPath := map[*sampleRow]int{}
	var visit func(n *stackNode)
	visit = func(n *stackNode) {
		if n.pos == cutPos {
			for _, k := range n.kids {
				visit(k)
			}
			return
		}
		r := get(n.pos)
		if onPath[r] == 0 {
			r.cum += n.sub
		}
		onPath[r]++
		r.self += n.busy
		r.wait += n.wait
		busy += n.busy
		wait += n.wait
		for _, k := range n.kids {
			visit(k)
		}
		onPath[r]--
	}
	for _, k := range root.kids {
		visit(k)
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
	v := c.viewSnapshot()
	fi := c.funcIndex()
	c.mu.Lock()
	sumSamples(&c.sampleRoot)
	rows, busy, wait := sampleRows(&c.sampleRoot, fi, v.ByFunction)
	interval, cut := c.interval, c.cutSamples
	c.mu.Unlock()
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
	if cut > 0 {
		fmt.Fprintf(w, "%d samples came after the store of distinct stacks was full (%d statements): they count for\n", cut, c.maxNodes)
		fmt.Fprintln(w, "the statement that ran, and are missing from the CUM of the statements around it")
	}
}

// eachStack calls fn with every sampled stack of the trie, outer stacks first:
// its frames leaf first, at most maxPprofFrames of them and then cutPos if
// outer ones were left out, and its samples. fn runs under c.mu and does not
// keep frames.
func (c *Collector) eachStack(fn func(frames []posKey, busy, wait int64)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sumSamples(&c.sampleRoot)
	frames := make([]posKey, 0, maxPprofFrames+1)
	var visit func(n *stackNode)
	visit = func(n *stackNode) {
		if n.busy+n.wait > 0 {
			frames = frames[:0]
			for f := n; f != &c.sampleRoot; f = f.parent {
				if len(frames) == maxPprofFrames {
					frames = append(frames, cutPos)
					break
				}
				frames = append(frames, f.pos)
			}
			fn(frames, n.busy, n.wait)
		}
		for _, k := range n.kids {
			visit(k)
		}
	}
	visit(&c.sampleRoot)
}

// pprofSamples writes the sampling profile's sample types, samples, locations
// and functions into prof. Each sample is one distinct stack, leaf first, with
// the values [samples, wait]; samples (running) is the default type. A stack
// deeper than maxPprofFrames keeps its innermost frames, under a location of
// the function "...".
func (c *Collector) pprofSamples(prof *pbuf, st *stringTable, fi funcIndex) {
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
		if p == cutPos {
			name = truncatedName
		} else if r, ok := fi.region(p); ok && r.name != "" {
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
	var ids []uint64
	c.eachStack(func(frames []posKey, busy, wait int64) {
		ids = ids[:0]
		for _, f := range frames {
			ids = append(ids, loc(f)) // leaf first
		}
		var sp pbuf
		sp.packedUint64(1, ids)
		sp.packedInt64(2, []int64{busy, wait})
		prof.msgField(2, sp.buf)
	})
	c.mu.Lock()
	start, end, interval := c.wallStart, c.wallEnd, c.interval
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
