// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package interpreter

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"jennifer-lang.dev/jennifer/internal/runtime"

	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/types"
)

// The debugger engine of `jennifer debug` (M30.23). A front end (the terminal
// debugger in cmd/jennifer, later a Debug Adapter Protocol server) installs a
// Debugger with SetDebugger, sets breakpoints, and receives every stop through
// OnStop, which runs on the goroutine of the task that stopped: everything a
// Stop reads (frames, locals, an expression) is that task's own state, read
// while the task waits, so it needs no lock.
//
// The hook is execStmt's: with a debugger installed, each statement goes
// through debugStmt, which keeps the task's statement stack (the stack the
// sampling profiler keeps, plus each statement's frame) and checks for a
// breakpoint, a step or a pause request before the statement runs. Without
// one, execStmt pays one nil check.

// StepMode is how a stopped task resumes.
type StepMode int

const (
	// ResumeContinue runs until the next breakpoint, catch or pause.
	ResumeContinue StepMode = iota
	// ResumeStep stops at the next statement of the task, in a called
	// function too.
	ResumeStep
	// ResumeNext stops at the next statement of the task in the current
	// function or a caller, running calls through.
	ResumeNext
	// ResumeFinish stops at the next statement of the task in a caller of the
	// current function.
	ResumeFinish
	// ResumeKill ends the session: the task never resumes, nor does any task
	// that reaches another statement. Done is closed.
	ResumeKill
)

// StopReason says why a task stopped.
type StopReason int

const (
	StopBreakpoint StopReason = iota
	StopStep
	StopCatch
	StopPause
)

// dbgFunc names the function a statement belongs to.
type dbgFunc struct {
	name   string // "f", "<top level>", "<spawn in f>"
	module string // the module's file stem, "" in the entry program
}

// display is the function's name as the debugger shows it: `web.handle` for
// a module function.
func (f *dbgFunc) display() string {
	if f == nil {
		return "?"
	}
	if f.module != "" && !strings.HasPrefix(f.name, "<") {
		return f.module + "." + f.name
	}
	return f.name
}

// stmtInfo is what the debugger knows about one statement, computed once
// when its program is registered.
type stmtInfo struct {
	stmt parser.Stmt
	// copies are the same statement in the instances of a generic function.
	copies    []parser.Stmt
	fn        *dbgFunc
	file      string
	line, col int
	// start: a direct statement of a function body, of a program's top level
	// or of a spawn body, so the statement below it on a task's stack (if
	// any) is its caller's. first: the first of those, which only a new
	// activation runs.
	start, first bool
	// entry: the statement belongs to the entry program (or a file it
	// includes), not to a module.
	entry bool
	// moves are the variables the statement takes the value of without a
	// copy (a last use, `$v = f($v)`), defs the ones it binds or replaces as
	// a whole, clears the ones the block it opens rebinds (a loop variable,
	// a catch binding, a match binder); see dbgChain.acts.
	moves, defs, clears []string
}

// Breakpoint is one breakpoint: a statement location in a file, or a
// function's first statement. A spec naming a file or module that has not
// loaded yet stays pending until it does.
type Breakpoint struct {
	ID int
	// File and Line are the location asked for (File empty for a function),
	// Func the function ("f" or "stem.f").
	File string
	Line int
	Func string
	// Locs are the statements it stops at; empty while pending.
	Locs []BreakLoc
}

// BreakLoc is one resolved location of a breakpoint.
type BreakLoc struct {
	File      string
	Line, Col int
	stmt      parser.Stmt
}

// Pending reports whether the breakpoint has no location yet.
func (b *Breakpoint) Pending() bool { return len(b.Locs) == 0 }

// Frame is one function activation on a stopped task's stack, innermost
// first.
type Frame struct {
	Func      string
	File      string
	Line, Col int
	entry     int // index of the frame's innermost statement on the stack
}

// Var is a variable shown by Stop.Locals.
type Var struct {
	Name  string // with its `$` for a variable, bare for a constant
	Type  string // declared type, "" when not known
	Value string // Display form, strings quoted; "" when Moved
	Moved bool   // the value was taken by a move and is no longer this variable's
	// Raw is the value itself (zero when Moved), for a front end that shows
	// a compound value's parts. It shares the task's backing: read it only
	// while the task is stopped, never change it.
	Raw runtime.Value
}

// TaskInfo describes a task for Debugger.Tasks.
type TaskInfo struct {
	ID int
	// State is "running", "paused" (the stopped task), or "waiting" (stopped,
	// waiting for its turn).
	State string
	// File / Line / Col is the statement the task runs (or ran last); empty
	// before its first statement.
	File      string
	Line, Col int
	// SpawnFile / SpawnLine / SpawnCol is the `spawn` that started it; empty
	// for the main task.
	SpawnFile           string
	SpawnLine, SpawnCol int
}

const (
	taskRunning int32 = iota
	taskWaiting
	taskPaused
)

// dbgTask is a task as the debugger tracks it: the main task (state nil) or a
// spawned one.
type dbgTask struct {
	id     int
	state  *runtime.TaskState
	spawn  parser.Node
	status atomic.Int32
	at     atomic.Pointer[stmtInfo] // the statement it runs, for Tasks
}

// dbgEntry is one statement in progress on a task's stack.
type dbgEntry struct {
	info  *stmtInfo // nil for a statement of a program the debugger never saw
	stmt  parser.Stmt
	env   *Environment
	in    *Interpreter
	depth int // its frame's depth: 1 for the outermost frame
}

// dbgChain is one call chain's debugger state, reached through
// CallChain.dbg. Only the chain's own goroutine touches it, and a front end
// reads it only while that goroutine waits in OnStop.
type dbgChain struct {
	task  *dbgTask
	stack []dbgEntry
	n     int
	// acts holds, per frame depth, the names the frame's activation has
	// moved out (dbgEntry.depth - 1 indexes it). A move is the last use of a
	// variable (M30.2, M30.5) or a value handed to a call that changes it in
	// place (M30.29): the variable still holds a value, but it is no longer
	// its own, so the debugger shows it as moved instead.
	acts [][]string
	mode StepMode
	ref  int // the frame depth a next / finish counts from
}

// Debugger is the engine of `jennifer debug`. Create it with NewDebugger,
// set OnStop, register the entry program with AddProgram, install it with
// Interpreter.SetDebugger and run the program.
type Debugger struct {
	// OnStop is called on the goroutine of a task that stopped, one at a time
	// (a second task that stops waits for its turn), and says how the task
	// resumes. The Stop is valid until it returns.
	OnStop func(*Stop) StepMode
	// OnResolve, if set, is told of a pending breakpoint that resolved as
	// its module loaded, on the goroutine loading it.
	OnResolve func(Breakpoint)
	// BreakFilter, if set, decides whether a task that reached a breakpoint
	// stops: false runs the statement on as if there were no breakpoint (a
	// step in progress still stops there). It runs on the task's goroutine
	// with the turn held, before OnStop, and may read the Stop (Eval for a
	// condition or a logpoint).
	BreakFilter func(*Stop) bool
	// CatchFilter, if set, decides whether a thrown error the catch setting
	// selected stops the task: kind is the error's kind, handled whether a
	// try on the task's stack encloses the statement that threw.
	CatchFilter func(kind string, handled bool) bool

	turn sync.Mutex // held by the task in OnStop

	// armed is set while anything can stop a task: a breakpoint, a catch, a
	// pause request, a step into the entry program, or the session's end.
	// debugStmt checks nothing else for a task that is not stepping.
	armed atomic.Bool
	// beforeDisarm, if set, runs in rearm just before armed is cleared, for a
	// test of a request that arrives there.
	beforeDisarm func()
	pauseReq     atomic.Bool
	stepEntry    atomic.Bool
	killed       atomic.Bool
	catchOn      atomic.Bool
	done         chan struct{}

	info atomic.Pointer[map[parser.Stmt]*stmtInfo] // replaced, never changed
	bps  atomic.Pointer[map[parser.Stmt]int]       // statement -> breakpoint ID

	mu        sync.Mutex // guards everything below
	progs     map[*parser.Program]bool
	files     map[string][]*stmtInfo // file -> its statements, by position
	funcs     []funcLoc
	breaks    []*Breakpoint
	nextBP    int
	catchKind map[string]bool // nil: every kind
	tasks     []*dbgTask
	byState   map[*runtime.TaskState]*dbgTask
	main      *dbgTask
	seen      map[error]bool // errors already reported by a catch stop
}

// funcLoc is a registered function, for breakpoints by name.
type funcLoc struct {
	fn    *dbgFunc
	first *stmtInfo // nil for an empty body
}

// NewDebugger returns a debugger with no breakpoints.
func NewDebugger() *Debugger {
	d := &Debugger{
		done:    make(chan struct{}),
		progs:   map[*parser.Program]bool{},
		files:   map[string][]*stmtInfo{},
		byState: map[*runtime.TaskState]*dbgTask{},
		seen:    map[error]bool{},
		nextBP:  1,
	}
	empty := map[parser.Stmt]*stmtInfo{}
	d.info.Store(&empty)
	nobp := map[parser.Stmt]int{}
	d.bps.Store(&nobp)
	d.main = &dbgTask{id: 1}
	d.tasks = []*dbgTask{d.main}
	return d
}

// SetDebugger installs d: every statement of this interpreter, and of the
// modules it loads, goes through the debugger. nil removes it.
func (i *Interpreter) SetDebugger(d *Debugger) { i.dbg = d }

// Done is closed when a front end ended the session (ResumeKill, Kill).
func (d *Debugger) Done() <-chan struct{} { return d.done }

// Kill ends the session: a task that reaches another statement never
// resumes. The front end calls it when the program has ended, so the tasks
// still running stop with it.
func (d *Debugger) Kill() {
	if d.killed.CompareAndSwap(false, true) {
		close(d.done)
	}
	d.armed.Store(true)
}

// End ends the session once the program has: a task still stopped finishes
// its turn first, then Kill.
func (d *Debugger) End() {
	d.turn.Lock()
	d.Kill()
	d.turn.Unlock()
}

// PausePending reports a RequestPause no task has stopped for yet.
func (d *Debugger) PausePending() bool { return d.pauseReq.Load() }

// RequestPause asks the next task that reaches a statement to stop. Safe from
// any goroutine (a signal handler's).
func (d *Debugger) RequestPause() {
	d.pauseReq.Store(true)
	d.armed.Store(true)
}

// StepIntoEntry makes the first statement of the entry program that runs
// stop: `step` before the program starts. Module initialisation runs first
// and does not stop.
func (d *Debugger) StepIntoEntry() {
	d.stepEntry.Store(true)
	d.armed.Store(true)
}

// rearm recomputes armed after a change. Call with mu held. RequestPause,
// StepIntoEntry and Kill do not take mu: each sets its flag, then armed. One
// that does so between the check and the store here would lose its armed, so
// the flags are read again after a store of false.
func (d *Debugger) rearm() {
	if d.wantsStop() {
		d.armed.Store(true)
		return
	}
	if d.beforeDisarm != nil {
		d.beforeDisarm()
	}
	d.armed.Store(false)
	if d.wantsStop() {
		d.armed.Store(true)
	}
}

// wantsStop reports whether anything can stop a task (see armed).
func (d *Debugger) wantsStop() bool {
	return len(*d.bps.Load()) > 0 || d.catchOn.Load() || d.pauseReq.Load() ||
		d.stepEntry.Load() || d.killed.Load()
}

// SetCatch makes a thrown error stop the task that throws it: any error when
// kinds is empty, else one of the given kinds. on false turns it off.
func (d *Debugger) SetCatch(on bool, kinds []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.catchKind = nil
	if on && len(kinds) > 0 {
		d.catchKind = map[string]bool{}
		for _, k := range kinds {
			d.catchKind[k] = true
		}
	}
	d.catchOn.Store(on)
	d.rearm()
}

// Catch reports the catch setting: on, and the kinds (nil for every kind).
func (d *Debugger) Catch() (bool, []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var ks []string
	for k := range d.catchKind {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return d.catchOn.Load(), ks
}

// AddProgram registers the entry program before it runs, so breakpoints in it
// resolve at once. It resolves the program (parser.Resolve, which Run would
// do anyway) for the annotations the debugger reads.
func (d *Debugger) AddProgram(prog *parser.Program) error {
	if err := parser.Resolve(prog); err != nil {
		return err
	}
	d.register(prog, true, "")
	return nil
}

// registerDebug is Run's registration of the program it is about to
// execute; a module's functions are named after its file stem.
func (i *Interpreter) registerDebug(prog *parser.Program) {
	stem := ""
	if i.isModule {
		stem = i.moduleNS
	}
	i.dbg.register(prog, !i.isModule, stem)
}

// register records prog's statements and functions, and resolves the pending
// breakpoints that name its files or functions. Idempotent.
func (d *Debugger) register(prog *parser.Program, entry bool, stem string) {
	d.mu.Lock()
	if d.progs[prog] {
		d.mu.Unlock()
		return
	}
	d.progs[prog] = true
	w := &dbgWalker{info: map[parser.Stmt]*stmtInfo{}, entry: entry}
	top := &dbgFunc{name: "<top level>", module: stem}
	w.stmts(prog.TopLevel, top, true)
	for _, m := range prog.Methods {
		if m == nil || m.Body == nil {
			continue
		}
		fn := &dbgFunc{name: m.Name, module: stem}
		w.stmts(m.Body.Stmts, fn, true)
		var first *stmtInfo
		if len(m.Body.Stmts) > 0 {
			first = w.info[m.Body.Stmts[0]]
		}
		d.funcs = append(d.funcs, funcLoc{fn: fn, first: first})
	}
	old := *d.info.Load()
	merged := make(map[parser.Stmt]*stmtInfo, len(old)+len(w.info))
	for k, v := range old {
		merged[k] = v
	}
	changed := map[string]bool{}
	for k, v := range w.info {
		merged[k] = v
		d.files[v.file] = append(d.files[v.file], v)
		changed[v.file] = true
	}
	for f := range changed {
		list := d.files[f]
		sort.Slice(list, func(a, b int) bool {
			if list[a].line != list[b].line {
				return list[a].line < list[b].line
			}
			return list[a].col < list[b].col
		})
	}
	d.info.Store(&merged)
	var resolved []Breakpoint
	for _, bp := range d.breaks {
		if !bp.Pending() {
			if bp.Func == "" {
				// A file spec may match a further file (two modules named
				// alike): add its locations too.
				for f := range changed {
					if fileMatches(f, bp.File) && !bp.hasFile(f) {
						if loc, ok := d.lineLoc(f, bp.Line); ok {
							bp.Locs = append(bp.Locs, loc)
						}
					}
				}
			}
			continue
		}
		if err := d.resolve(bp); err == nil && !bp.Pending() {
			resolved = append(resolved, *bp)
		}
	}
	d.rebuildBPs()
	d.mu.Unlock()
	if d.OnResolve != nil {
		for _, bp := range resolved {
			d.OnResolve(bp)
		}
	}
}

func (b *Breakpoint) hasFile(f string) bool {
	for _, l := range b.Locs {
		if l.File == f {
			return true
		}
	}
	return false
}

// fileMatches reports whether a registered file (a canonical path) is the one
// a breakpoint spec names: the same file, or a path ending in the spec
// (`web.j`, `lib/util.j`).
func fileMatches(registered, spec string) bool {
	if registered == spec {
		return true
	}
	if abs, err := filepath.Abs(spec); err == nil {
		if registered == abs || registered == module.RealPath(abs) {
			return true
		}
	}
	return strings.HasSuffix(registered, string(filepath.Separator)+filepath.Clean(spec))
}

// lineLoc finds the statement a breakpoint on line of file stops at: the
// first that starts on that line, or the first on a later line (a line with
// no statement of its own: a blank line, a comment, a `func` header, a
// closing brace). Call with mu held.
func (d *Debugger) lineLoc(file string, line int) (BreakLoc, bool) {
	list := d.files[file]
	k := sort.Search(len(list), func(k int) bool { return list[k].line >= line })
	if k == len(list) {
		return BreakLoc{}, false
	}
	si := list[k]
	return BreakLoc{File: si.file, Line: si.line, Col: si.col, stmt: si.stmt}, true
}

// resolve fills bp's locations from the registered programs. A spec that
// names nothing registered yet stays pending (nil error) when it can still
// load: a function in a module, a file that exists. Call with mu held.
func (d *Debugger) resolve(bp *Breakpoint) error {
	bp.Locs = nil
	if bp.Func != "" {
		stem, name := "", bp.Func
		if k := strings.LastIndexByte(bp.Func, '.'); k >= 0 {
			stem, name = bp.Func[:k], bp.Func[k+1:]
		}
		for _, f := range d.funcs {
			if f.fn.name != name || f.fn.module != stem {
				continue
			}
			if f.first == nil {
				return fmt.Errorf("function %s has no statements to stop at", bp.Func)
			}
			bp.Locs = append(bp.Locs, BreakLoc{File: f.first.file, Line: f.first.line, Col: f.first.col, stmt: f.first.stmt})
		}
		if len(bp.Locs) == 0 && stem == "" {
			return fmt.Errorf("no function %q in the program (a module function is named stem.func, like web.run)", name)
		}
		return nil
	}
	matched := false
	for f := range d.files {
		if !fileMatches(f, bp.File) {
			continue
		}
		matched = true
		if loc, ok := d.lineLoc(f, bp.Line); ok {
			bp.Locs = append(bp.Locs, loc)
		}
	}
	sort.Slice(bp.Locs, func(a, b int) bool { return bp.Locs[a].File < bp.Locs[b].File })
	if matched && len(bp.Locs) == 0 {
		return fmt.Errorf("%s has no statement on or after line %d", bp.File, bp.Line)
	}
	if !matched && !strings.HasSuffix(bp.File, ".j") {
		return fmt.Errorf("no file %s in the program (a Jennifer file ends in .j)", bp.File)
	}
	return nil
}

// Break adds a breakpoint on line of file (file "" means the entry program's
// own file), or on function fn ("f", or "stem.f" for a module function).
func (d *Debugger) Break(file string, line int, fn string, entryFile string) (*Breakpoint, error) {
	if fn == "" && line < 1 {
		return nil, fmt.Errorf("line numbers start at 1")
	}
	if fn == "" && file == "" {
		file = entryFile
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	bp := &Breakpoint{File: file, Line: line, Func: fn}
	if err := d.resolve(bp); err != nil {
		return nil, err
	}
	bp.ID = d.nextBP
	d.nextBP++
	d.breaks = append(d.breaks, bp)
	d.rebuildBPs()
	return bp, nil
}

// Delete removes breakpoint id; id 0 removes them all.
func (d *Debugger) Delete(id int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id == 0 {
		d.breaks = nil
		d.rebuildBPs()
		return nil
	}
	for k, bp := range d.breaks {
		if bp.ID == id {
			d.breaks = append(d.breaks[:k], d.breaks[k+1:]...)
			d.rebuildBPs()
			return nil
		}
	}
	return fmt.Errorf("no breakpoint %d", id)
}

// Breakpoints lists the breakpoints, by ID.
func (d *Debugger) Breakpoints() []Breakpoint {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Breakpoint, len(d.breaks))
	for k, bp := range d.breaks {
		out[k] = *bp
	}
	return out
}

// rebuildBPs publishes the statement -> breakpoint map. Call with mu held.
func (d *Debugger) rebuildBPs() {
	m := map[parser.Stmt]int{}
	for _, bp := range d.breaks {
		for _, l := range bp.Locs {
			if _, ok := m[l.stmt]; !ok {
				m[l.stmt] = bp.ID
				if si := (*d.info.Load())[l.stmt]; si != nil {
					for _, c := range si.copies {
						m[c] = bp.ID
					}
				}
			}
		}
	}
	d.bps.Store(&m)
	d.rearm()
}

// registerCopies records the statements of a new instance of a generic function
// (M33.1), each with the statement it was copied from, so a breakpoint and a
// position apply to both.
func (d *Debugger) registerCopies(copies map[parser.Stmt]parser.Stmt) {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := *d.info.Load()
	merged := make(map[parser.Stmt]*stmtInfo, len(old)+len(copies))
	for k, v := range old {
		merged[k] = v
	}
	for c, from := range copies {
		if si := old[from]; si != nil {
			merged[c] = si
			si.copies = append(si.copies, c)
		}
	}
	d.info.Store(&merged)
	d.rebuildBPs()
}

// spawned registers a task as evalSpawn starts it.
func (d *Debugger) spawned(state *runtime.TaskState, at parser.Node) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Forget finished tasks, so a server that spawns per request does not
	// grow the list without bound.
	if len(d.tasks) > 64 {
		kept := d.tasks[:0]
		for _, t := range d.tasks {
			if t.state != nil && t.state.IsDone() {
				delete(d.byState, t.state)
				continue
			}
			kept = append(kept, t)
		}
		d.tasks = kept
	}
	id := 2
	if n := len(d.tasks); n > 0 {
		id = d.tasks[n-1].id + 1
	}
	t := &dbgTask{id: id, state: state, spawn: at}
	d.tasks = append(d.tasks, t)
	d.byState[state] = t
}

// Tasks lists the main task and the spawned tasks that have not finished.
func (d *Debugger) Tasks() []TaskInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []TaskInfo
	for _, t := range d.tasks {
		ti := TaskInfo{ID: t.id, State: "running"}
		switch t.status.Load() {
		case taskWaiting:
			ti.State = "waiting"
		case taskPaused:
			ti.State = "paused"
		}
		if t.state != nil && t.state.IsDone() {
			continue
		}
		if si := t.at.Load(); si != nil {
			ti.File, ti.Line, ti.Col = si.file, si.line, si.col
		}
		if t.spawn != nil {
			ti.SpawnFile, ti.SpawnLine, ti.SpawnCol = posFor(t.spawn)
		}
		out = append(out, ti)
	}
	return out
}

// chainState returns the debugger state of env's call chain, creating it on
// the chain's first statement.
func (d *Debugger) chainState(chain *CallChain) *dbgChain {
	dc := &dbgChain{task: d.main}
	if chain.cancel != nil {
		d.mu.Lock()
		if t := d.byState[chain.cancel]; t != nil {
			dc.task = t
		}
		d.mu.Unlock()
	}
	chain.dbg = dc
	return dc
}

// debugStmt is execStmt under the debugger: push s on the task's stack, stop
// if something asks to, run it, and stop where it throws if a catch is set.
func (i *Interpreter) debugStmt(s parser.Stmt, env *Environment) (blockResult, error) {
	d := i.dbg
	chain := env.depth
	if chain == nil {
		return i.execStmtRaw(s, env)
	}
	dc := chain.dbg
	if dc == nil {
		dc = d.chainState(chain)
	}
	si := (*d.info.Load())[s]
	depth := 1
	if dc.n > 0 {
		depth = dc.stack[dc.n-1].depth
		if si != nil && si.start {
			depth++
		}
	}
	if dc.n == len(dc.stack) {
		dc.stack = append(dc.stack, dbgEntry{})
		dc.stack = dc.stack[:cap(dc.stack)]
	}
	dc.stack[dc.n] = dbgEntry{info: si, stmt: s, env: env, in: i, depth: depth}
	dc.n++
	for len(dc.acts) < depth {
		dc.acts = append(dc.acts, nil)
	}
	if si != nil {
		if si.first {
			dc.acts[depth-1] = dc.acts[depth-1][:0]
		}
		if si.clears != nil {
			dc.acts[depth-1] = removeNames(dc.acts[depth-1], si.clears)
		}
		dc.task.at.Store(si)
	}

	if d.armed.Load() || dc.mode != ResumeContinue {
		d.check(dc, s, si, depth)
	}
	if si != nil && si.moves != nil {
		dc.acts[depth-1] = addNames(dc.acts[depth-1], si.moves)
	}
	res, err := i.execStmtRaw(s, env)
	if err != nil && d.catchOn.Load() {
		d.checkCatch(dc, err)
	}
	if si != nil && si.defs != nil {
		dc.acts[depth-1] = removeNames(dc.acts[depth-1], si.defs)
	}
	dc.n--
	dc.stack[dc.n] = dbgEntry{}
	return res, err
}

func addNames(set, names []string) []string {
	for _, n := range names {
		found := false
		for _, m := range set {
			if m == n {
				found = true
				break
			}
		}
		if !found {
			set = append(set, n)
		}
	}
	return set
}

func removeNames(set, names []string) []string {
	out := set[:0]
	for _, m := range set {
		keep := true
		for _, n := range names {
			if m == n {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, m)
		}
	}
	return out
}

// check stops the task before statement s if a breakpoint, its step, a pause
// request or a step into the entry program asks for it.
func (d *Debugger) check(dc *dbgChain, s parser.Stmt, si *stmtInfo, depth int) {
	if d.killed.Load() {
		d.block()
	}
	if _, ok := (*d.bps.Load())[s]; ok && d.stopBreak(dc, s) {
		return
	}
	switch dc.mode {
	case ResumeStep:
		d.stop(dc, StopStep, 0, nil)
		return
	case ResumeNext:
		if depth <= dc.ref {
			d.stop(dc, StopStep, 0, nil)
			return
		}
	case ResumeFinish:
		if depth < dc.ref {
			d.stop(dc, StopStep, 0, nil)
			return
		}
	}
	if d.pauseReq.Load() && d.pauseReq.CompareAndSwap(true, false) {
		d.mu.Lock()
		d.rearm()
		d.mu.Unlock()
		d.stop(dc, StopPause, 0, nil)
		return
	}
	if si != nil && si.entry && d.stepEntry.Load() && d.stepEntry.CompareAndSwap(true, false) {
		d.mu.Lock()
		d.rearm()
		d.mu.Unlock()
		d.stop(dc, StopStep, 0, nil)
	}
}

// checkCatch stops the task where err was thrown: the innermost statement to
// see it, before any frame unwinds. An error seen once is not reported again
// as it propagates.
func (d *Debugger) checkCatch(dc *dbgChain, err error) {
	if _, ok := err.(*runtime.ExitSignal); ok {
		return
	}
	if !reflect.TypeOf(err).Comparable() {
		return
	}
	kind, _, _, _, _ := runtime.ClassifyError(err)
	d.mu.Lock()
	if d.seen[err] || (d.catchKind != nil && !d.catchKind[kind]) {
		d.mu.Unlock()
		return
	}
	if len(d.seen) > 1024 {
		d.seen = map[error]bool{}
	}
	d.seen[err] = true
	d.mu.Unlock()
	handled := dc.handled()
	if d.CatchFilter != nil && !d.CatchFilter(kind, handled) {
		return
	}
	d.waitTurn(dc)
	st := d.newStop(dc, StopCatch, 0, err)
	st.Handled = handled
	d.paused(dc, st)
}

// handled reports whether a try on the chain's stack encloses its innermost
// statement: the statement below the try on the stack is in its body, not
// its catch block. A catch takes every error, so such an error is caught.
func (dc *dbgChain) handled() bool {
	for k := dc.n - 2; k >= 0; k-- {
		t, ok := dc.stack[k].stmt.(*parser.TryStmt)
		if !ok || t.Body == nil {
			continue
		}
		inner := dc.stack[k+1].stmt
		for _, s := range t.Body.Stmts {
			if s == inner {
				return true
			}
		}
	}
	return false
}

// block parks a task for good: the session has ended.
func (d *Debugger) block() {
	select {}
}

// stop pauses the task until OnStop says how it resumes. A task that stops
// while another is stopped waits for its turn.
func (d *Debugger) stop(dc *dbgChain, reason StopReason, bp int, err error) {
	d.waitTurn(dc)
	d.paused(dc, d.newStop(dc, reason, bp, err))
}

// newStop describes the task stopping now. Call with the turn held.
func (d *Debugger) newStop(dc *dbgChain, reason StopReason, bp int, err error) *Stop {
	st := &Stop{Reason: reason, Breakpoint: bp, Err: err, Task: dc.task.id, d: d, dc: dc}
	st.frames = dc.frames()
	return st
}

// stopBreak stops the task at breakpoint statement s. The breakpoint is looked
// up again once the task has its turn: one deleted while the task waited does
// not stop it, and stopBreak reports false.
func (d *Debugger) stopBreak(dc *dbgChain, s parser.Stmt) bool {
	d.waitTurn(dc)
	id, ok := (*d.bps.Load())[s]
	if !ok {
		dc.task.status.Store(taskRunning)
		d.turn.Unlock()
		return false
	}
	st := d.newStop(dc, StopBreakpoint, id, nil)
	if d.BreakFilter != nil {
		dc.task.status.Store(taskPaused)
		if !d.BreakFilter(st) {
			st.dc = nil
			dc.task.status.Store(taskRunning)
			d.turn.Unlock()
			return false
		}
	}
	d.paused(dc, st)
	return true
}

// waitTurn takes the turn to stop, waiting while another task is stopped.
func (d *Debugger) waitTurn(dc *dbgChain) {
	dc.task.status.Store(taskWaiting)
	d.turn.Lock()
	if d.killed.Load() {
		d.turn.Unlock()
		d.block()
	}
}

// paused reports the stop to OnStop and releases the turn when the task
// resumes. Call with the turn held.
func (d *Debugger) paused(dc *dbgChain, st *Stop) {
	t := dc.task
	t.status.Store(taskPaused)
	mode := ResumeContinue
	if d.OnStop != nil {
		mode = d.OnStop(st)
	}
	st.dc = nil
	if mode == ResumeKill {
		d.Kill()
		d.turn.Unlock()
		d.block()
	}
	dc.mode = mode
	dc.ref = dc.stack[dc.n-1].depth
	t.status.Store(taskRunning)
	d.turn.Unlock()
}

// frames groups the stack into function activations, innermost first.
func (dc *dbgChain) frames() []Frame {
	var out []Frame
	for k := dc.n - 1; k >= 0; k-- {
		e := dc.stack[k]
		if len(out) > 0 && dc.stack[out[len(out)-1].entry].depth == e.depth {
			continue
		}
		f := Frame{entry: k}
		f.File, f.Line, f.Col = posFor(e.stmt)
		if e.info != nil {
			f.Func = e.info.fn.display()
		} else {
			f.Func = "?"
		}
		out = append(out, f)
	}
	return out
}

// Stop is a stopped task. Its methods read the task's state; call them only
// from OnStop.
type Stop struct {
	Reason     StopReason
	Breakpoint int   // StopBreakpoint: the breakpoint's ID
	Err        error // StopCatch: the error thrown
	Task       int   // the task's ID (1 is the main task)
	// Handled (StopCatch): a try on the task's stack encloses the statement
	// that threw, so the error is caught there.
	Handled bool

	d      *Debugger
	dc     *dbgChain
	frames []Frame
}

// Frames is the stopped task's stack, innermost first. A spawned task's stack
// starts at its spawn body.
func (s *Stop) Frames() []Frame { return s.frames }

func (s *Stop) frame(n int) (dbgEntry, error) {
	if s.dc == nil {
		return dbgEntry{}, fmt.Errorf("the task is no longer stopped")
	}
	if n < 0 || n >= len(s.frames) {
		return dbgEntry{}, fmt.Errorf("no frame %d (the stack has %d)", n, len(s.frames))
	}
	return s.dc.stack[s.frames[n].entry], nil
}

// moved lists the variables frame n's activation has moved out.
func (s *Stop) moved(e dbgEntry) []string {
	if e.depth-1 < len(s.dc.acts) {
		return s.dc.acts[e.depth-1]
	}
	return nil
}

// debugValueLimit caps a value's shown form; longer ones are cut with a note.
const debugValueLimit = 4096

// ShowValue is a value's form in the debugger: Display, with a string quoted
// so it reads apart from a number, cut after 4096 bytes.
func ShowValue(v runtime.Value) string { return showValue(v) }

// showValue is a value's form in the debugger: Display, with a string quoted
// so it reads apart from a number.
func showValue(v runtime.Value) string {
	var b strings.Builder
	v.DisplayTo(&b, true)
	out := b.String()
	if len(out) > debugValueLimit {
		cut := debugValueLimit
		for cut > 0 && out[cut]&0xC0 == 0x80 {
			cut--
		}
		out = fmt.Sprintf("%s... (%d more bytes)", out[:cut], len(out)-cut)
	}
	return out
}

// Locals lists frame n's variables: its parameters and the locals in scope at
// the statement it runs, outermost scope first. In the outermost frame of the
// program's (or a module's) top level they are the globals.
func (s *Stop) Locals(n int) ([]Var, error) {
	e, err := s.frame(n)
	if err != nil {
		return nil, err
	}
	top := e.info != nil && e.info.fn.name == "<top level>"
	var envs []*Environment
	for cur := e.env; cur != nil; cur = cur.parent {
		if cur == cur.root || cur.parent == nil {
			if top {
				envs = append(envs, cur)
			}
			break
		}
		envs = append(envs, cur)
	}
	return listVars(envs, s.moved(e)), nil
}

// BlockLocals lists the variables frame n declared in the blocks it runs in
// (a loop's or an if's), innermost scope last. In a function frame it is
// Locals; in a top-level frame it leaves out the globals, which Globals lists.
func (s *Stop) BlockLocals(n int) ([]Var, error) {
	e, err := s.frame(n)
	if err != nil {
		return nil, err
	}
	if e.info == nil || e.info.fn.name != "<top level>" {
		return s.Locals(n)
	}
	var envs []*Environment
	for cur := e.env; cur != nil && cur != cur.root && cur.parent != nil; cur = cur.parent {
		envs = append(envs, cur)
	}
	return listVars(envs, s.moved(e)), nil
}

// IsTopLevel reports whether frame n runs a program's or a module's top
// level, whose Locals are its globals.
func (s *Stop) IsTopLevel(n int) bool {
	e, err := s.frame(n)
	return err == nil && e.info != nil && e.info.fn.name == "<top level>"
}

// Globals lists the globals frame n sees: its program's or module's (a
// spawned task's own copy of them). A global the program's top level has
// moved out shows as moved when the outermost frame is that top level.
func (s *Stop) Globals(n int) ([]Var, error) {
	e, err := s.frame(n)
	if err != nil {
		return nil, err
	}
	root := e.env
	for root != nil && root != root.root && root.parent != nil {
		root = root.parent
	}
	if root == nil {
		return nil, nil
	}
	var moved []string
	if s.dc.n > 0 {
		if out := s.dc.stack[0]; out.in == e.in && out.info != nil && out.info.fn.name == "<top level>" {
			moved = s.moved(out)
		}
	}
	return listVars([]*Environment{root}, moved), nil
}

// listVars lists the bindings of envs (innermost first), outermost scope
// first; an inner binding replaces an outer one of the same name.
func listVars(envs []*Environment, moved []string) []Var {
	var out []Var
	at := map[string]int{}
	add := func(b Binding, name string) {
		if name == "" {
			return
		}
		v := Var{Name: name}
		if !b.IsConst {
			v.Name = "$" + name
		}
		if b.DeclType.Kind != types.TypeInvalid {
			v.Type = b.DeclType.String()
		}
		for _, m := range moved {
			if m == name {
				v.Moved = true
			}
		}
		if !v.Moved {
			v.Value = showValue(b.Value)
			v.Raw = b.Value
		}
		if k, ok := at[name]; ok {
			out[k] = v // the inner frame's copy (a spawn body's captured local)
			return
		}
		at[name] = len(out)
		out = append(out, v)
	}
	for k := len(envs) - 1; k >= 0; k-- {
		cur := envs[k]
		for _, b := range cur.slots {
			add(b, b.Name)
		}
		names := make([]string, 0, len(cur.vars))
		for name := range cur.vars {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			add(cur.vars[name], name)
		}
	}
	return out
}

// pureBuiltins are the library functions `print` may call, by library: each
// computes its result from its arguments alone. Left out on purpose: the
// hash and crc stream functions (stream, update, finalize, discard; they
// create or change a handle), math.rand / randInt / randSeed,
// lists.shuffle and stats.normalSample (they advance or reseed the shared
// random source), and the builtins that call a func value (lists.map, ...).
// A user or module function, a func value, a spawn and every other library
// are refused, so printing never changes the program's state. A function
// added to one of these libraries is refused until it is listed here.
var pureBuiltins = func() map[string]map[string]bool {
	lists := map[string]string{
		"binary": "make concat join indexOf contains split startsWith endsWith bitXor bitAnd bitOr bitNot " +
			"readInt readUint readFloat readInts readFloats fromInt fromUint fromFloat fromInts fromFloats " +
			"setInt setUint setFloat",
		"convert":  "toInt toFloat toString toBool typeOf objectType toCodepoint fromCodepoint",
		"crc":      "compute",
		"decimal":  "from add sub mul div neg abs normalize round divRound pow sum compare sign scale isInteger toInt toFloat",
		"encoding": "isAscii lenBytes lenRunes toText fromText encode decode codecs parseForm parseCookies parseMultipart",
		"hash":     "compute hmac equal",
		"json": "typeOf get has keys length asInt asFloat asString asBool asDecimal isNull list map " +
			"set insert append remove move asFloats asInts asStrings encode encodePretty mergePatch decode",
		"lists": "push first last reverse sort contains indexOf mismatch concat replicate range unique runs",
		"maps":  "keys values has get delete without merge intersect",
		"math": "abs min max sqrt pow powInt floor ceil round sin cos tan asin acos atan atan2 sinh cosh tanh " +
			"asinh acosh atanh exp expm1 ln log10 log2 log1p log cbrt hypot sign trunc factorial comb perm " +
			"gcd lcm erf erfc gamma lgamma beta lbeta regGammaP regGammaQ regBetaI",
		"path":  "base dir ext stem join clean isAbs split",
		"regex": "matches find findAll replace split escape",
		"stats": "mean median mode variance stddev percentile min max sum correlation sampleVariance sampleStddev " +
			"range covariance iqr quartiles zscore geometricMean harmonicMean skewness kurtosis sampleCovariance " +
			"mad weightedMean modes describe normalPdf normalCdf normalQuantile tPdf tCdf tQuantile chiSquareCdf " +
			"chiSquareQuantile fCdf fQuantile binomialPmf binomialCdf poissonPmf poissonCdf linearRegression " +
			"confidenceInterval proportionCi tTest tTest2 chiSquareTest fTest anova histogram",
		"strings": "upper lower fold contains startsWith endsWith indexOf lastIndexOf count trim trimLeft trimRight " +
			"trimPrefix trimSuffix trimSet trimLeftSet trimRightSet replace replicate split chars graphemes join",
		"toml": "typeOf get has keys length asInt asFloat asString asFloats asInts asStrings asBool asDecimal " +
			"isDatetime asDatetime asLocal list map set insert append remove move decode encode encodePretty",
		"yaml": "typeOf get has keys length asInt asFloat asString asFloats asInts asStrings asBool asDecimal " +
			"isNull isDatetime asDatetime asBytes list map set insert append remove move decode " +
			"decodeAll encode encodePretty",
	}
	out := map[string]map[string]bool{}
	for lib, names := range lists {
		out[lib] = map[string]bool{}
		for _, n := range strings.Fields(names) {
			out[lib][n] = true
		}
	}
	return out
}()

// PrintCallables lists the library functions the debugger's print may call,
// by library, for the test that checks each one is registered.
func PrintCallables() map[string][]string {
	out := map[string][]string{}
	for lib, names := range pureBuiltins {
		for n := range names {
			out[lib] = append(out[lib], n)
		}
		sort.Strings(out[lib])
	}
	return out
}

// printAllows reports whether print may call lib's function name.
func printAllows(lib, name string) bool {
	return pureBuiltins[lib][name] && !jCallbackBuiltins[[2]string{lib, name}]
}

// Eval evaluates the expression src in frame n of the stopped task, as the
// REPL would there, and returns the value's form. It refuses an expression
// that could change state (see pureBuiltins) or reads a variable whose value
// was moved out. A failing evaluation is an error; the task is unaffected.
func (s *Stop) Eval(n int, src string) (string, error) {
	v, err := s.EvalValue(n, src)
	if err != nil {
		return "", err
	}
	return showValue(v), nil
}

// ParseExpr parses the expression src as Eval does, without evaluating it:
// a front end checks a breakpoint condition with it when it is set.
func ParseExpr(src string) (parser.Expr, error) {
	src = strings.TrimSpace(src)
	if src == "" {
		return nil, fmt.Errorf("print needs an expression")
	}
	if !strings.HasSuffix(src, ";") {
		src += ";"
	}
	prog, perr := parser.Parse(src)
	if perr != nil {
		return nil, perr
	}
	if len(prog.TopLevel) != 1 || len(prog.Methods)+len(prog.Structs)+len(prog.Enums)+len(prog.Imports)+len(prog.ModuleImports) > 0 {
		return nil, fmt.Errorf("print takes one expression")
	}
	es, ok := prog.TopLevel[0].(*parser.ExprStmt)
	if !ok {
		return nil, fmt.Errorf("print takes an expression, not a statement (the debugger does not change the program's state)")
	}
	return es.Expr, nil
}

// EvalValue is Eval returning the value itself. Like Var.Raw, it may share
// the task's backing: read it only while the task is stopped.
func (s *Stop) EvalValue(n int, src string) (out runtime.Value, err error) {
	e, err := s.frame(n)
	if err != nil {
		return runtime.Value{}, err
	}
	expr, err := ParseExpr(src)
	if err != nil {
		return runtime.Value{}, err
	}
	if err := e.in.checkPrintable(expr, s.moved(e)); err != nil {
		return runtime.Value{}, err
	}
	defer func() {
		if r := recover(); r != nil {
			out, err = runtime.Value{}, fmt.Errorf("internal error evaluating the expression: %v", r)
		}
	}()
	// A frame of its own on a chain of its own: what the evaluation allocates
	// is charged to neither the task's allocation budget nor its recursion
	// memory, and the task's chain is left as it was.
	chain := e.env.depth
	evalChain := newDepthCounter()
	if chain != nil {
		evalChain.n = chain.n
		evalChain.cancel = chain.cancel
		evalChain.hostRoot = chain.hostRoot
		evalChain.roGlobal = chain.roGlobal
		evalChain.roReads = chain.roReads
	}
	evalEnv := borrowBlockEnv(e.env, 0)
	evalEnv.depth = evalChain
	evalEnv.chainBytes = new(int64)
	defer releaseBlockEnv(evalEnv)
	v, verr := e.in.evalExpr(expr, evalEnv)
	if verr != nil {
		// The position is in the typed expression, not the program: leave it
		// out, keep the kind when it says more than "runtime".
		kind, msg, _, _, _ := runtime.ClassifyError(verr)
		if kind != "runtime" {
			msg += fmt.Sprintf(" (kind %q)", kind)
		}
		return runtime.Value{}, fmt.Errorf("%s", msg)
	}
	return v, nil
}

// checkPrintable refuses an expression print must not evaluate: one that
// calls code which could change state, starts a task, or reads a moved
// variable.
func (i *Interpreter) checkPrintable(e parser.Expr, moved []string) error {
	var bad error
	walkExprTree(e, func(x parser.Expr) {
		if bad != nil {
			return
		}
		switch n := x.(type) {
		case *parser.VarExpr:
			for _, m := range moved {
				if m == n.Name {
					bad = fmt.Errorf("$%s has been moved: its value was handed on without a copy and is no longer this variable's", n.Name)
				}
			}
		case *parser.SpawnExpr:
			bad = fmt.Errorf("print does not start tasks")
		case *parser.CallValueExpr:
			bad = fmt.Errorf("print does not call func values (it calls only side-effect-free library functions)")
		case *parser.CallExpr:
			if be, ok := i.Builtins[n.Callee]; ok && printAllows(be.Lib, n.Callee) {
				return
			}
			bad = fmt.Errorf("print does not call %s(): it calls only side-effect-free library functions, so printing cannot change the program's state", n.Callee)
		case *parser.QualifiedCallExpr:
			if _, ok := i.moduleAliases[n.Prefix]; ok {
				bad = fmt.Errorf("print does not call %s.%s(): it calls only side-effect-free library functions, not module functions", n.Prefix, n.Callee)
				return
			}
			ns, err := i.resolveNamespacePrefix(n.Prefix)
			if err != nil {
				bad = fmt.Errorf("print does not call %s.%s(): %v (print calls only the libraries the program uses)", n.Prefix, n.Callee, err)
				return
			}
			if _, ok := i.NSBuiltins[nsKey{NS: ns, Name: n.Callee}]; !ok {
				bad = fmt.Errorf("%s has no function %s()", n.Prefix, n.Callee)
				return
			}
			if !printAllows(ns, n.Callee) {
				bad = fmt.Errorf("print does not call %s.%s(): it calls only side-effect-free library functions (of %s; not the stream, random or callback ones)", n.Prefix, n.Callee, pureLibraryList())
			}
		}
	})
	return bad
}

func pureLibraryList() string {
	var ls []string
	for l := range pureBuiltins {
		ls = append(ls, l)
	}
	sort.Strings(ls)
	return strings.Join(ls, ", ")
}

// Position is where the task stopped.
func (s *Stop) Position() (file string, line, col int) {
	if len(s.frames) == 0 {
		return "", 0, 0
	}
	f := s.frames[0]
	return f.File, f.Line, f.Col
}

// ---- registration walk ----

// dbgWalker records every statement of a program, with the function it
// belongs to, by walking the AST with reflection: every Stmt, *Block and
// Expr field of a node is a child, so a new node type needs no case here.
// Only *MethodDef back-pointers (a call's resolved callee, a return's
// function) are skipped; functions are walked from Program.Methods.
type dbgWalker struct {
	info  map[parser.Stmt]*stmtInfo
	entry bool
}

func (w *dbgWalker) stmts(list []parser.Stmt, fn *dbgFunc, start bool) {
	first := start
	for _, s := range list {
		if _, ok := s.(*parser.MethodDef); ok {
			continue
		}
		w.stmt(s, fn, start, first)
		first = false
	}
}

func (w *dbgWalker) stmt(s parser.Stmt, fn *dbgFunc, start, first bool) {
	if s == nil {
		return
	}
	if _, ok := s.(*parser.MethodDef); ok {
		return
	}
	if _, ok := w.info[s]; ok {
		return
	}
	si := &stmtInfo{stmt: s, fn: fn, start: start, first: first, entry: w.entry}
	si.file, si.line, si.col = posFor(s)
	w.info[s] = si
	switch st := s.(type) {
	case *parser.DefineStmt:
		si.defs = []string{st.VarName}
		if st.Move {
			si.moves = rootName(st.InitExpr)
		}
	case *parser.AssignStmt:
		si.defs = []string{st.VarName}
	case *parser.IndexAssignStmt:
		si.defs = rootName(st.Target)
	case *parser.FieldAssignStmt:
		si.defs = rootName(st.Target)
	case *parser.AppendStmt:
		si.defs = rootName(st.Target)
	}
	w.fields(reflect.ValueOf(s).Elem(), fn, si)
	clear := func(b *parser.Block, name string) {
		if b != nil && len(b.Stmts) > 0 && name != "" {
			if c := w.info[b.Stmts[0]]; c != nil {
				c.clears = append(c.clears, name)
			}
		}
	}
	switch st := s.(type) {
	case *parser.ForEachStmt:
		clear(st.Body, st.VarName)
	case *parser.TryStmt:
		clear(st.CatchBody, st.CatchName)
	case *parser.MatchStmt:
		for _, a := range st.Arms {
			clear(a.Body, a.Bind)
		}
	}
}

func rootName(e parser.Expr) []string {
	if v := lvalueRootVar(e); v != nil {
		return []string{v.Name}
	}
	return nil
}

var (
	typeOfType = reflect.TypeOf(types.Type{})
)

func (w *dbgWalker) fields(v reflect.Value, fn *dbgFunc, owner *stmtInfo) {
	if v.Kind() != reflect.Struct || v.Type() == typeOfType {
		return
	}
	for k := 0; k < v.NumField(); k++ {
		w.field(v.Field(k), fn, owner)
	}
}

func (w *dbgWalker) field(f reflect.Value, fn *dbgFunc, owner *stmtInfo) {
	switch f.Kind() {
	case reflect.Interface, reflect.Ptr:
		if f.IsNil() || !f.CanInterface() {
			return
		}
		switch x := f.Interface().(type) {
		case *parser.MethodDef:
		case *parser.Block:
			w.stmts(x.Stmts, fn, false)
		case *parser.SpawnExpr:
			name := "<spawn>"
			if !strings.HasPrefix(fn.name, "<") {
				name = "<spawn in " + fn.display() + ">"
			}
			w.stmts(x.Body, &dbgFunc{name: name}, true)
		case *parser.FuncLit:
			name := "<func literal>"
			if !strings.HasPrefix(fn.name, "<") {
				name = "<func literal in " + fn.display() + ">"
			}
			w.stmts(x.Method.Body.Stmts, &dbgFunc{name: name, module: fn.module}, true)
		case parser.Stmt:
			w.stmt(x, fn, false, false)
		case parser.Expr:
			w.expr(x, owner)
			if el := reflect.ValueOf(x); el.Kind() == reflect.Ptr {
				w.fields(el.Elem(), fn, owner)
			}
		}
	case reflect.Slice, reflect.Array:
		for k := 0; k < f.Len(); k++ {
			w.field(f.Index(k), fn, owner)
		}
	case reflect.Struct:
		if f.CanInterface() {
			w.fields(f, fn, owner)
		}
	}
}

// expr records the variables x takes by move into its statement's moves.
func (w *dbgWalker) expr(x parser.Expr, owner *stmtInfo) {
	if owner == nil {
		return
	}
	arg := func(args []parser.Expr, k int) {
		if k > 0 && k <= len(args) {
			owner.moves = append(owner.moves, rootName(args[k-1])...)
		}
	}
	switch n := x.(type) {
	case *parser.VarExpr:
		if n.Move || n.MoveIfOwned {
			owner.moves = append(owner.moves, n.Name)
		}
	case *parser.FieldAccessExpr:
		if n.Move {
			owner.moves = append(owner.moves, rootName(n)...)
		}
	case *parser.CallExpr:
		arg(n.Args, n.MoveArg)
	case *parser.QualifiedCallExpr:
		arg(n.Args, n.MoveArg)
		arg(n.Args, n.InPlaceArg)
	}
}

// walkExprTree calls visit on e and every expression below it, not entering
// spawn bodies.
func walkExprTree(e parser.Expr, visit func(parser.Expr)) {
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface, reflect.Ptr:
			if v.IsNil() || !v.CanInterface() {
				return
			}
			x, ok := v.Interface().(parser.Expr)
			if !ok {
				return
			}
			visit(x)
			if _, sp := x.(*parser.SpawnExpr); sp {
				return
			}
			el := reflect.Indirect(reflect.ValueOf(x))
			if el.Kind() == reflect.Struct {
				for k := 0; k < el.NumField(); k++ {
					walk(el.Field(k))
				}
			}
		case reflect.Slice, reflect.Array:
			for k := 0; k < v.Len(); k++ {
				walk(v.Index(k))
			}
		case reflect.Struct:
			if v.Type() == typeOfType || !v.CanInterface() {
				return
			}
			for k := 0; k < v.NumField(); k++ {
				walk(v.Field(k))
			}
		}
	}
	walk(reflect.ValueOf(&e).Elem())
}
