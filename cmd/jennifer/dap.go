// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/lexer"
	oslib "jennifer-lang.dev/jennifer/internal/lib/os"
	sqllib "jennifer-lang.dev/jennifer/internal/lib/sql"
	termlib "jennifer-lang.dev/jennifer/internal/lib/term"
	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/preproc"
	"jennifer-lang.dev/jennifer/internal/reqcheck"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// `jennifer debug --dap` (M31.13): the M30.23 engine behind a Debug Adapter
// Protocol server on stdin / stdout. Requests are read on one goroutine and
// handled on the main loop; the ones that read a stopped task (its stack,
// variables, an expression) or resume it are handed to that task's goroutine,
// which waits in OnStop, so the engine's rule holds: a stopped task's state
// is read only on its own goroutine.

// dapMaxMessage caps one message's body; a longer Content-Length is a
// framing error.
const dapMaxMessage = 16 << 20

// dapMaxHeader caps one header line.
const dapMaxHeader = 4096

// dapErrFraming marks an error that leaves the stream unreadable.
var dapErrFraming = errors.New("framing")

// readDAPMessage reads one Content-Length framed message body. io.EOF is a
// clean end between messages; anything else ends the session.
func readDAPMessage(r *bufio.Reader) ([]byte, error) {
	length := -1
	first := true
	for {
		line, err := r.ReadSlice('\n')
		if err != nil {
			if err == io.EOF && first && len(line) == 0 {
				return nil, io.EOF
			}
			if err == bufio.ErrBufferFull {
				return nil, fmt.Errorf("%w: a header line longer than %d bytes", dapErrFraming, dapMaxHeader)
			}
			return nil, fmt.Errorf("%w: the stream ended inside a header", dapErrFraming)
		}
		first = false
		if !bytes.HasSuffix(line, []byte("\r\n")) {
			return nil, fmt.Errorf("%w: a header line must end in CR LF", dapErrFraming)
		}
		text := string(line[:len(line)-2])
		if text == "" {
			break
		}
		name, val, ok := strings.Cut(text, ":")
		if !ok {
			return nil, fmt.Errorf("%w: header %q has no ':'", dapErrFraming, text)
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			if length >= 0 {
				return nil, fmt.Errorf("%w: two Content-Length headers", dapErrFraming)
			}
			n, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil || n < 0 {
				return nil, fmt.Errorf("%w: Content-Length %q is not a byte count", dapErrFraming, strings.TrimSpace(val))
			}
			if n > dapMaxMessage {
				return nil, fmt.Errorf("%w: Content-Length %d is over the %d-byte limit", dapErrFraming, n, dapMaxMessage)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, fmt.Errorf("%w: a message without Content-Length", dapErrFraming)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, fmt.Errorf("%w: the stream ended inside a message body", dapErrFraming)
	}
	return body, nil
}

// dapRequest is one request from the client.
type dapRequest struct {
	Seq       int             `json:"seq"`
	Type      string          `json:"type"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments"`
}

// decode reads the request's arguments into v; a missing object decodes as
// empty, a wrong type is an error.
func (r *dapRequest) decode(v any) error {
	if len(r.Arguments) == 0 || string(r.Arguments) == "null" {
		return nil
	}
	if err := json.Unmarshal(r.Arguments, v); err != nil {
		return fmt.Errorf("bad arguments for %s: %v", r.Command, err)
	}
	return nil
}

// dapInbound is what the reader goroutine hands the main loop.
type dapInbound struct {
	req *dapRequest
	err error // io.EOF, or a protocol error that ends the session
}

// The handle kinds of a variablesReference / frameId.
const (
	hFrame    = iota // a frame of the stopped task
	hPosFrame        // the position of a task that is not stopped
	hLocals
	hGlobals
	hValue
)

// dapHandle is what a frameId or variablesReference stands for. Handles are
// numbered from 1 for one stop and dropped when the task resumes.
type dapHandle struct {
	kind  int
	frame int
	val   runtime.Value
	eval  string         // the expression that reads val, "" if none
	kids  map[string]int // child name -> its handle, so a child keeps its reference for the stop
	scope map[string]int // hFrame: "L" / "G" -> scope handle
}

// dapBreak is a breakpoint as the adapter knows it: the engine's breakpoint
// plus its condition, hit condition and log message.
type dapBreak struct {
	id   int
	fn   bool // a function breakpoint
	cond string
	hit  *hitCond
	log  []logPart
	hits int
}

// hitCond is a parsed hit condition: `N` (the Nth hit), `== N`, `> N`,
// `>= N`, `< N`, `<= N`, `% N` (every Nth).
type hitCond struct {
	op string
	n  int
}

func parseHitCond(s string) (*hitCond, error) {
	t := strings.TrimSpace(s)
	op := "=="
	for _, o := range []string{">=", "<=", "==", ">", "<", "%"} {
		if rest, ok := strings.CutPrefix(t, o); ok {
			op, t = o, strings.TrimSpace(rest)
			break
		}
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 1 {
		return nil, fmt.Errorf("hit condition %q: give N, == N, > N, >= N, < N, <= N or %% N with N a whole number from 1", s)
	}
	return &hitCond{op: op, n: n}, nil
}

func (h *hitCond) match(hits int) bool {
	switch h.op {
	case ">=":
		return hits >= h.n
	case "<=":
		return hits <= h.n
	case ">":
		return hits > h.n
	case "<":
		return hits < h.n
	case "%":
		return hits%h.n == 0
	}
	return hits == h.n
}

// logPart is a piece of a logpoint message: literal text, or an expression
// in braces.
type logPart struct {
	text string
	expr bool
}

// parseLogMessage splits a logpoint message: `{EXPR}` is evaluated, `{{` and
// `}}` are literal braces. An unbalanced brace or a bad expression is an
// error.
func parseLogMessage(msg string) ([]logPart, error) {
	var parts []logPart
	var lit strings.Builder
	for i := 0; i < len(msg); {
		c := msg[i]
		switch {
		case c == '{' && i+1 < len(msg) && msg[i+1] == '{':
			lit.WriteByte('{')
			i += 2
		case c == '}' && i+1 < len(msg) && msg[i+1] == '}':
			lit.WriteByte('}')
			i += 2
		case c == '}':
			return nil, fmt.Errorf("log message: a lone '}' at byte %d (write }} for a brace)", i)
		case c == '{':
			end, err := exprEnd(msg, i+1)
			if err != nil {
				return nil, err
			}
			expr := msg[i+1 : end]
			if _, err := interpreter.ParseExpr(expr); err != nil {
				return nil, fmt.Errorf("log message: {%s}: %v", expr, err)
			}
			if lit.Len() > 0 {
				parts = append(parts, logPart{text: lit.String()})
				lit.Reset()
			}
			parts = append(parts, logPart{text: expr, expr: true})
			i = end + 1
		default:
			lit.WriteByte(c)
			i++
		}
	}
	if lit.Len() > 0 {
		parts = append(parts, logPart{text: lit.String()})
	}
	return parts, nil
}

// exprEnd finds the '}' that closes an expression starting at i, past nested
// braces and string literals.
func exprEnd(s string, i int) (int, error) {
	depth := 0
	for ; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'':
			for i++; i < len(s) && s[i] != c; i++ {
				if c == '"' && s[i] == '\\' {
					i++
				}
			}
			if i >= len(s) {
				return 0, fmt.Errorf("log message: an unterminated string in an expression")
			}
		case '{':
			depth++
		case '}':
			if depth == 0 {
				return i, nil
			}
			depth--
		}
	}
	return 0, fmt.Errorf("log message: a '{' without its '}' (write {{ for a brace)")
}

// dapStop is one task stopped in OnStop.
type dapStop struct {
	st   *interpreter.Stop
	reqs chan *dapRequest
	kill chan struct{}
}

// dapLaunchArgs are the launch request's arguments.
type dapLaunchArgs struct {
	Program     string            `json:"program"`
	Args        []string          `json:"args"`
	Cwd         string            `json:"cwd"`
	Env         map[string]string `json:"env"`
	Sysmoddir   string            `json:"sysmoddir"`
	Vendor      string            `json:"vendor"`
	Includes    []string          `json:"includes"`
	StopOnEntry bool              `json:"stopOnEntry"`
	NoDebug     bool              `json:"noDebug"`
}

// dapSourceArg is a Source in a request.
type dapSourceArg struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	SourceReference int    `json:"sourceReference"`
}

// dapExceptionFilters are the exception breakpoint filters: every error,
// the uncaught ones, the generic kinds, and kinds the user lists.
var dapExceptionFilters = []map[string]any{
	{"filter": "all", "label": "All errors", "description": "Stop where any error is thrown"},
	{"filter": "uncaught", "label": "Uncaught errors", "description": "Stop where an error is thrown that no try on the task's stack catches", "default": true},
	{"filter": "limit", "label": "Kind \"limit\"", "description": "A size, count or depth cap was reached"},
	{"filter": "timeout", "label": "Kind \"timeout\""},
	{"filter": "closed", "label": "Kind \"closed\""},
	{"filter": "cancelled", "label": "Kind \"cancelled\""},
	{"filter": "value", "label": "Kind \"value\""},
	{"filter": "kinds", "label": "Kinds...", "description": "Stop where an error of one of the listed kinds is thrown",
		"supportsCondition": true, "conditionDescription": "error kinds, separated by commas or blanks (http, io)"},
}

// dapServer is one `jennifer debug --dap` session.
type dapServer struct {
	w    io.Writer
	wmu  sync.Mutex
	seq  int
	diag io.Writer // the adapter's own messages (stderr)

	// progOut, if set, is the program's stdout and os.Stderr its error
	// report (the real stdio, redirected into output events); nil sends both
	// as output events directly.
	progOut io.Writer
	// afterRun runs once the program has ended, before the exited event
	// (flushes the redirected stdout and stderr).
	afterRun func()

	// Main-loop state.
	initialized, launched, configured bool
	lines1, cols1                     bool
	terminatedSent                    bool
	launch                            dapLaunchArgs
	prog                              *parser.Program
	in                                *interpreter.Interpreter
	src, label, absPath               string
	done                              chan int

	d       *interpreter.Debugger
	entry   string
	sysDir  string
	noDebug bool

	mu         sync.Mutex // guards everything below
	started    bool
	killed     bool
	ended      bool
	current    *dapStop
	handles    []*dapHandle
	frameRefs  map[int]int
	bps        map[int]*dapBreak
	srcBPs     map[string][]int
	funcBPs    []int
	srcRefs    map[string]int
	srcPaths   []string
	excAll     bool
	excUncaugt bool
	excKinds   map[string]bool
	entryStop  bool     // the next step stop is the stopOnEntry one
	hitIDs     []int    // the breakpoints the filter decided to stop for
	hitNotes   []string // condition or log errors to report with that stop
}

func newDAPServer(w, diag io.Writer) *dapServer {
	return &dapServer{
		w: w, diag: diag, lines1: true, cols1: true,
		frameRefs: map[int]int{}, bps: map[int]*dapBreak{}, srcBPs: map[string][]int{},
		srcRefs: map[string]int{}, excKinds: map[string]bool{},
		done: make(chan int, 1),
	}
}

func (s *dapServer) send(msg map[string]any) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.seq++
	msg["seq"] = s.seq
	body, err := json.Marshal(msg)
	if err != nil {
		body, _ = json.Marshal(map[string]any{"seq": s.seq, "type": "event", "event": "output",
			"body": map[string]any{"category": "important", "output": "jennifer debug: " + err.Error() + "\n"}})
	}
	fmt.Fprintf(s.w, "Content-Length: %d\r\n\r\n", len(body))
	_, _ = s.w.Write(body)
}

func (s *dapServer) respond(req *dapRequest, body any) {
	m := map[string]any{"type": "response", "request_seq": req.Seq, "success": true, "command": req.Command}
	if body != nil {
		m["body"] = body
	}
	s.send(m)
}

func (s *dapServer) fail(req *dapRequest, format string, a ...any) {
	s.send(map[string]any{"type": "response", "request_seq": req.Seq, "success": false,
		"command": req.Command, "message": fmt.Sprintf(format, a...)})
}

func (s *dapServer) event(name string, body any) {
	m := map[string]any{"type": "event", "event": name}
	if body != nil {
		m["body"] = body
	}
	s.send(m)
}

func (s *dapServer) output(category, text string) {
	if text == "" {
		return
	}
	s.event("output", map[string]any{"category": category, "output": text})
}

// dapOutput is a writer that sends what it gets as output events, holding
// back an incomplete UTF-8 sequence until its rest arrives.
type dapOutput struct {
	s        *dapServer
	category string
	mu       sync.Mutex
	held     []byte
}

func (o *dapOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	buf := append(o.held, p...)
	cut := len(buf)
	for k := 1; k <= 3 && k <= len(buf); k++ {
		c := buf[len(buf)-k]
		if c < 0x80 {
			break
		}
		if c >= 0xC0 { // a start byte: is its sequence complete?
			if !utf8.FullRune(buf[len(buf)-k:]) {
				cut = len(buf) - k
			}
			break
		}
	}
	o.held = append([]byte(nil), buf[cut:]...)
	o.s.output(o.category, string(buf[:cut]))
	return len(p), nil
}

func (o *dapOutput) flush() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.held) > 0 {
		o.s.output(o.category, string(o.held))
		o.held = nil
	}
}

func (s *dapServer) line(n int) int {
	if s.lines1 {
		return n
	}
	return n - 1
}

func (s *dapServer) col(n int) int {
	if s.cols1 {
		return n
	}
	return n - 1
}

func (s *dapServer) lineIn(n int) int {
	if s.lines1 {
		return n
	}
	return n + 1
}

// serve runs the session on r until a disconnect, the end of the input, or a
// protocol error, and returns the exit status: 0 after a disconnect or a
// clean end, 1 after a protocol error.
func (s *dapServer) serve(r io.Reader) int {
	in := make(chan dapInbound, 16)
	go func() {
		br := bufio.NewReaderSize(r, dapMaxHeader)
		for {
			body, err := readDAPMessage(br)
			if err != nil {
				in <- dapInbound{err: err}
				return
			}
			var req dapRequest
			if err := json.Unmarshal(body, &req); err != nil {
				in <- dapInbound{err: fmt.Errorf("a message that is not JSON: %v", err)}
				return
			}
			if req.Type != "request" || req.Command == "" || req.Seq < 1 {
				in <- dapInbound{err: fmt.Errorf("a message that is not a request (type %q, command %q, seq %d); the adapter sends no reverse requests", req.Type, req.Command, req.Seq)}
				return
			}
			in <- dapInbound{req: &req}
		}
	}()
	done := s.done
	for {
		select {
		case m := <-in:
			if m.err != nil {
				s.kill()
				if m.err == io.EOF {
					return 0
				}
				fmt.Fprintf(s.diag, "jennifer debug --dap: %v\n", m.err)
				s.output("important", "jennifer debug --dap: "+m.err.Error()+"\n")
				return 1
			}
			if s.handle(m.req) {
				return 0
			}
		case code := <-done:
			done = nil
			s.mu.Lock()
			s.ended = true
			s.mu.Unlock()
			s.event("exited", map[string]any{"exitCode": code})
			s.terminated()
		}
	}
}

func (s *dapServer) terminated() {
	if !s.terminatedSent {
		s.terminatedSent = true
		s.event("terminated", nil)
	}
}

// kill ends the program: every task stops at its next statement for good, a
// stopped one at once.
func (s *dapServer) kill() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.killed {
		return
	}
	s.killed = true
	if s.d != nil {
		s.d.Kill()
	}
	if s.current != nil {
		close(s.current.kill)
	}
}

// stopBound lists the requests the stopped task's goroutine handles.
var stopBound = map[string]bool{
	"continue": true, "next": true, "stepIn": true, "stepOut": true,
	"stackTrace": true, "scopes": true, "variables": true, "evaluate": true, "exceptionInfo": true,
}

// recovered fails a request whose handler panicked, so a bug in one request
// does not end the session and the program with it. Call it deferred.
func (s *dapServer) recovered(req *dapRequest) {
	if r := recover(); r != nil {
		fmt.Fprintf(s.diag, "jennifer debug --dap: internal error in %s: %v\n", req.Command, r)
		s.fail(req, "internal error: %v", r)
	}
}

// handle runs one request on the main loop; true ends the session.
func (s *dapServer) handle(req *dapRequest) bool {
	defer s.recovered(req)
	if req.Command != "initialize" && !s.initialized {
		s.fail(req, "%s before initialize", req.Command)
		return false
	}
	switch req.Command {
	case "initialize":
		s.initialize(req)
	case "launch":
		s.doLaunch(req)
	case "attach":
		s.fail(req, "attach is not supported: jennifer debug --dap launches the program itself (the debugger has to be in place before its first statement)")
	case "configurationDone":
		s.configurationDone(req)
	case "setBreakpoints":
		s.setBreakpoints(req)
	case "setFunctionBreakpoints":
		s.setFunctionBreakpoints(req)
	case "setExceptionBreakpoints":
		s.setExceptionBreakpoints(req)
	case "threads":
		s.threads(req)
	case "pause":
		s.pause(req)
	case "source":
		s.source(req)
	case "disconnect":
		s.kill()
		s.respond(req, nil)
		return true
	case "terminate":
		s.kill()
		s.respond(req, nil)
		s.terminated()
	default:
		if stopBound[req.Command] {
			s.forward(req)
			return false
		}
		s.fail(req, "unsupported request %q", req.Command)
	}
	return false
}

func (s *dapServer) initialize(req *dapRequest) {
	if s.initialized {
		s.fail(req, "initialize was already sent")
		return
	}
	var a struct {
		LinesStartAt1   *bool  `json:"linesStartAt1"`
		ColumnsStartAt1 *bool  `json:"columnsStartAt1"`
		PathFormat      string `json:"pathFormat"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	if a.PathFormat != "" && a.PathFormat != "path" {
		s.fail(req, "pathFormat %q is not supported (only \"path\")", a.PathFormat)
		return
	}
	if a.LinesStartAt1 != nil {
		s.lines1 = *a.LinesStartAt1
	}
	if a.ColumnsStartAt1 != nil {
		s.cols1 = *a.ColumnsStartAt1
	}
	s.initialized = true
	s.respond(req, map[string]any{
		"supportsConfigurationDoneRequest":  true,
		"supportsFunctionBreakpoints":       true,
		"supportsConditionalBreakpoints":    true,
		"supportsHitConditionalBreakpoints": true,
		"supportsLogPoints":                 true,
		"supportsEvaluateForHovers":         true,
		"supportsExceptionInfoRequest":      true,
		"supportsExceptionFilterOptions":    true,
		"supportsTerminateRequest":          true,
		"supportsSetVariable":               false,
		"supportsRestartRequest":            false,
		"exceptionBreakpointFilters":        dapExceptionFilters,
	})
}

// doLaunch loads and checks the program; configurationDone runs it.
func (s *dapServer) doLaunch(req *dapRequest) {
	if s.launched {
		s.fail(req, "the program was already launched")
		return
	}
	var a dapLaunchArgs
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	if a.Program == "" {
		s.fail(req, "launch needs \"program\": the .j file to debug")
		return
	}
	if a.Cwd != "" {
		if err := os.Chdir(a.Cwd); err != nil {
			s.fail(req, "cwd: %v", err)
			return
		}
	}
	for k, v := range a.Env {
		if err := os.Setenv(k, v); err != nil {
			s.fail(req, "env %s: %v", k, err)
			return
		}
	}
	data, err := readSource(a.Program)
	if err != nil {
		s.fail(req, "%v", err)
		return
	}
	src := string(data)
	if !sourceExtensionOK(a.Program, src) {
		s.fail(req, "source file must have a .j extension or a `#!` shebang line, got %q", a.Program)
		return
	}
	absPath := module.RealPath(a.Program)
	baseDir := filepath.Dir(absPath)
	label := a.Program
	if rerr := reqcheck.CheckRequirements(src, label); rerr != nil {
		s.fail(req, "%s", rerr.Error())
		return
	}
	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err == nil {
		tokens, err = preproc.Process(tokens, baseDir, absPath)
	}
	var prog *parser.Program
	if err == nil {
		prog, err = parser.ParseTokens(tokens)
	}
	d := interpreter.NewDebugger()
	if err == nil {
		err = d.AddProgram(prog)
	}
	if err != nil {
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s\n", label, err.Error())
		printErrorContextTo(&b, src, absPath, err)
		s.fail(req, "%s", strings.TrimRight(b.String(), "\n"))
		return
	}
	sm, smErr := setupSysmoddir(a.Sysmoddir)
	if smErr != nil {
		s.fail(req, "%v", smErr)
		return
	}

	oslib.SetUserArgs(append([]string{a.Program}, a.Args...))
	in := interpreter.New()
	if s.progOut != nil {
		in.Out = s.progOut
	} else {
		in.Out = &dapOutput{s: s, category: "stdout"}
	}
	installLibraries(in)
	in.EnableModules(baseDir, append([]string{sm.Dir}, a.Includes...), loadModuleProgram, installLibraries)
	in.SetVendorRoot(module.FindVendorRoot(a.Vendor, baseDir))

	s.launch, s.prog, s.in = a, prog, in
	s.src, s.label, s.absPath = src, label, absPath
	s.entry = absPath
	s.sysDir = module.RealPath(sm.Dir)
	s.noDebug = a.NoDebug
	s.mu.Lock()
	s.d = d
	s.mu.Unlock()
	d.OnStop = s.onStop
	d.BreakFilter = s.breakFilter
	d.CatchFilter = s.catchFilter
	d.OnResolve = s.onResolve
	if !a.NoDebug {
		in.SetDebugger(d)
	}
	s.launched = true
	s.respond(req, nil)
	s.event("initialized", nil)
}

func (s *dapServer) configurationDone(req *dapRequest) {
	if !s.launched {
		s.fail(req, "configurationDone before launch")
		return
	}
	if s.configured {
		s.fail(req, "configurationDone was already sent")
		return
	}
	s.configured = true
	if s.launch.StopOnEntry && !s.noDebug {
		s.mu.Lock()
		s.entryStop = true
		s.mu.Unlock()
		s.d.StepIntoEntry()
	}
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	s.respond(req, nil)
	s.event("thread", map[string]any{"reason": "started", "threadId": 1})
	go s.run()
}

// run runs the program and reports its exit status on done.
func (s *dapServer) run() {
	errOut := io.Writer(&dapOutput{s: s, category: "stderr"})
	if s.progOut != nil {
		errOut = os.Stderr
	}
	runErr := s.in.Run(s.prog)
	if runErr != nil {
		if _, ok := runErr.(*runtime.ExitSignal); !ok {
			fmt.Fprintf(errOut, "%s: %s\n", s.label, runErr.Error())
			printErrorContextTo(errOut, s.src, s.absPath, runErr)
		}
	}
	unwaitedExit, unwaited := exitTaskScan(s.in, runErr, s.label, s.src, s.absPath)
	code := 0
	switch {
	case runErr != nil:
		code = 1
		if ex, ok := runErr.(*runtime.ExitSignal); ok {
			code = ex.Code
		}
	case unwaitedExit != nil:
		code = unwaitedExit.Code
	case unwaited > 0:
		code = 1
	}
	termlib.RestoreAll()
	sqllib.CloseAll()
	// A task still stopped finishes its turn; tasks still running stop at
	// their next statement for good.
	s.d.End()
	if f, ok := s.in.Out.(*dapOutput); ok {
		f.flush()
	}
	if s.afterRun != nil {
		s.afterRun()
	}
	s.done <- code
}

// ---- breakpoints ----

func (s *dapServer) needLaunch(req *dapRequest) bool {
	if !s.launched {
		s.fail(req, "%s before launch", req.Command)
		return false
	}
	return true
}

// breakSpec parses a breakpoint's condition, hit condition and log message.
func breakSpec(cond, hit, logMsg string) (*dapBreak, error) {
	b := &dapBreak{cond: strings.TrimSpace(cond)}
	if b.cond != "" {
		if _, err := interpreter.ParseExpr(b.cond); err != nil {
			return nil, fmt.Errorf("condition %q: %v", b.cond, err)
		}
	}
	if strings.TrimSpace(hit) != "" {
		h, err := parseHitCond(hit)
		if err != nil {
			return nil, err
		}
		b.hit = h
	}
	if logMsg != "" {
		parts, err := parseLogMessage(logMsg)
		if err != nil {
			return nil, err
		}
		if parts == nil {
			parts = []logPart{}
		}
		b.log = parts
	}
	return b, nil
}

// engineBreak returns the engine's copy of breakpoint id.
func (s *dapServer) engineBreak(id int) (interpreter.Breakpoint, bool) {
	for _, bp := range s.d.Breakpoints() {
		if bp.ID == id {
			return bp, true
		}
	}
	return interpreter.Breakpoint{}, false
}

// breakBody is a breakpoint as a setBreakpoints response shows it.
func (s *dapServer) breakBody(bp interpreter.Breakpoint) map[string]any {
	m := map[string]any{"id": bp.ID, "verified": !bp.Pending() && !s.noDebug}
	switch {
	case s.noDebug:
		m["message"] = "the session runs without debugging (noDebug)"
	case bp.Pending():
		if bp.Func != "" {
			m["message"] = "pending: " + bp.Func + "'s module has not loaded"
		} else {
			m["message"] = "pending: no loaded file matches it yet"
		}
	default:
		l := bp.Locs[0]
		m["line"] = s.line(l.Line)
		m["column"] = s.col(l.Col)
		m["source"] = s.sourceFor(l.File)
	}
	return m
}

func (s *dapServer) setBreakpoints(req *dapRequest) {
	if !s.needLaunch(req) {
		return
	}
	var a struct {
		Source      dapSourceArg `json:"source"`
		Breakpoints []struct {
			Line         int    `json:"line"`
			Condition    string `json:"condition"`
			HitCondition string `json:"hitCondition"`
			LogMessage   string `json:"logMessage"`
		} `json:"breakpoints"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	path := a.Source.Path
	if path == "" && a.Source.SourceReference > 0 {
		s.mu.Lock()
		if k := a.Source.SourceReference - 1; k < len(s.srcPaths) {
			path = s.srcPaths[k]
		}
		s.mu.Unlock()
	}
	if path == "" {
		s.fail(req, "setBreakpoints needs a source with a path or a known sourceReference")
		return
	}
	s.mu.Lock()
	old := s.srcBPs[path]
	delete(s.srcBPs, path)
	for _, id := range old {
		delete(s.bps, id)
	}
	s.mu.Unlock()
	for _, id := range old {
		_ = s.d.Delete(id)
	}
	out := []map[string]any{}
	var ids []int
	for _, b := range a.Breakpoints {
		spec, err := breakSpec(b.Condition, b.HitCondition, b.LogMessage)
		line := s.lineIn(b.Line)
		if err == nil && line < 1 {
			err = fmt.Errorf("line %d is not a line of the file", b.Line)
		}
		var bp *interpreter.Breakpoint
		if err == nil {
			bp, err = s.d.Break(path, line, "", s.entry)
		}
		if err != nil {
			out = append(out, map[string]any{"verified": false, "message": err.Error(), "line": b.Line})
			continue
		}
		spec.id = bp.ID
		s.mu.Lock()
		s.bps[bp.ID] = spec
		s.mu.Unlock()
		ids = append(ids, bp.ID)
		cp, _ := s.engineBreak(bp.ID)
		out = append(out, s.breakBody(cp))
	}
	s.mu.Lock()
	s.srcBPs[path] = ids
	s.mu.Unlock()
	s.respond(req, map[string]any{"breakpoints": out})
}

func (s *dapServer) setFunctionBreakpoints(req *dapRequest) {
	if !s.needLaunch(req) {
		return
	}
	var a struct {
		Breakpoints []struct {
			Name         string `json:"name"`
			Condition    string `json:"condition"`
			HitCondition string `json:"hitCondition"`
		} `json:"breakpoints"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.mu.Lock()
	old := s.funcBPs
	s.funcBPs = nil
	for _, id := range old {
		delete(s.bps, id)
	}
	s.mu.Unlock()
	for _, id := range old {
		_ = s.d.Delete(id)
	}
	out := []map[string]any{}
	var ids []int
	for _, b := range a.Breakpoints {
		name := strings.TrimSpace(b.Name)
		spec, err := breakSpec(b.Condition, b.HitCondition, "")
		if err == nil && (name == "" || strings.ContainsAny(name, " \t:")) {
			err = fmt.Errorf("give a function name: FUNC, or MODULE.FUNC for a module's function")
		}
		var bp *interpreter.Breakpoint
		if err == nil {
			bp, err = s.d.Break("", 0, name, s.entry)
		}
		if err != nil {
			out = append(out, map[string]any{"verified": false, "message": err.Error()})
			continue
		}
		spec.id, spec.fn = bp.ID, true
		s.mu.Lock()
		s.bps[bp.ID] = spec
		s.mu.Unlock()
		ids = append(ids, bp.ID)
		cp, _ := s.engineBreak(bp.ID)
		out = append(out, s.breakBody(cp))
	}
	s.mu.Lock()
	s.funcBPs = ids
	s.mu.Unlock()
	s.respond(req, map[string]any{"breakpoints": out})
}

func (s *dapServer) setExceptionBreakpoints(req *dapRequest) {
	if !s.needLaunch(req) {
		return
	}
	var a struct {
		Filters       []string `json:"filters"`
		FilterOptions []struct {
			FilterID  string `json:"filterId"`
			Condition string `json:"condition"`
		} `json:"filterOptions"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	type opt struct{ id, cond string }
	var opts []opt
	for _, f := range a.Filters {
		opts = append(opts, opt{id: f})
	}
	for _, f := range a.FilterOptions {
		opts = append(opts, opt{id: f.FilterID, cond: f.Condition})
	}
	all, uncaught := false, false
	kinds := map[string]bool{}
	for _, o := range opts {
		switch o.id {
		case "all":
			all = true
		case "uncaught":
			uncaught = true
		case "limit", "timeout", "closed", "cancelled", "value":
			kinds[o.id] = true
		case "kinds":
			ks := strings.FieldsFunc(o.cond, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
			if len(ks) == 0 {
				s.fail(req, "exception filter \"kinds\" needs its condition: the error kinds to stop at")
				return
			}
			for _, k := range ks {
				kinds[k] = true
			}
		default:
			s.fail(req, "unknown exception filter %q", o.id)
			return
		}
		if o.cond != "" && o.id != "kinds" {
			s.fail(req, "exception filter %q takes no condition", o.id)
			return
		}
	}
	s.mu.Lock()
	s.excAll, s.excUncaugt, s.excKinds = all, uncaught, kinds
	s.mu.Unlock()
	s.d.SetCatch(all || uncaught || len(kinds) > 0, nil)
	out := make([]map[string]any, len(opts))
	for k := range opts {
		out[k] = map[string]any{"verified": true}
	}
	s.respond(req, map[string]any{"breakpoints": out})
}

// catchFilter is the engine's CatchFilter: the exception filters set.
func (s *dapServer) catchFilter(kind string, handled bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.excAll || (s.excUncaugt && !handled) || s.excKinds[kind]
}

// onResolve reports a pending breakpoint that resolved as its module loaded.
func (s *dapServer) onResolve(bp interpreter.Breakpoint) {
	s.mu.Lock()
	_, known := s.bps[bp.ID]
	s.mu.Unlock()
	if known {
		s.event("breakpoint", map[string]any{"reason": "changed", "breakpoint": s.breakBody(bp)})
	}
}

// breakFilter is the engine's BreakFilter: a task reached a breakpoint's
// statement. Every adapter breakpoint there is checked (two may share a
// statement): its condition, its hit count, its log message. A condition or
// a log expression that fails stops the task with the error.
func (s *dapServer) breakFilter(st *interpreter.Stop) bool {
	file, line, col := st.Position()
	var here []*dapBreak
	all := s.d.Breakpoints()
	s.mu.Lock()
	for _, bp := range all {
		b := s.bps[bp.ID]
		if b == nil {
			continue
		}
		for _, l := range bp.Locs {
			if l.File == file && l.Line == line && l.Col == col {
				here = append(here, b)
				break
			}
		}
	}
	s.mu.Unlock()
	stop := false
	var ids []int
	var notes []string
	for _, b := range here {
		if b.cond != "" {
			v, err := st.EvalValue(0, b.cond)
			if err == nil && v.Kind != runtime.KindBool {
				err = fmt.Errorf("its value is of type %s, not bool", dapTypeName(v))
			}
			if err != nil {
				stop = true
				ids = append(ids, b.id)
				notes = append(notes, fmt.Sprintf("breakpoint %d: condition %q failed: %v", b.id, b.cond, err))
				continue
			}
			if !v.Bool() {
				continue
			}
		}
		s.mu.Lock()
		b.hits++
		hits := b.hits
		s.mu.Unlock()
		if b.hit != nil && !b.hit.match(hits) {
			continue
		}
		if b.log != nil {
			var msg strings.Builder
			var lerr error
			for _, p := range b.log {
				if !p.expr {
					msg.WriteString(p.text)
					continue
				}
				v, err := st.EvalValue(0, p.text)
				if err != nil {
					lerr = fmt.Errorf("{%s}: %v", p.text, err)
					break
				}
				if v.Kind == runtime.KindString {
					msg.WriteString(v.Str())
				} else {
					msg.WriteString(interpreter.ShowValue(v))
				}
			}
			if lerr != nil {
				stop = true
				ids = append(ids, b.id)
				notes = append(notes, fmt.Sprintf("logpoint %d failed: %v", b.id, lerr))
				continue
			}
			s.event("output", map[string]any{"category": "console", "output": msg.String() + "\n",
				"source": s.sourceFor(file), "line": s.line(line), "column": s.col(col)})
			continue
		}
		stop = true
		ids = append(ids, b.id)
	}
	if stop {
		s.mu.Lock()
		s.hitIDs, s.hitNotes = ids, notes
		s.mu.Unlock()
	}
	return stop
}

// ---- stops ----

// onStop is the engine's OnStop: report the stop, then serve the requests
// that read or resume the task until one resumes it.
func (s *dapServer) onStop(st *interpreter.Stop) interpreter.StepMode {
	cs := &dapStop{st: st, reqs: make(chan *dapRequest, 64), kill: make(chan struct{})}
	s.mu.Lock()
	if s.killed {
		s.mu.Unlock()
		return interpreter.ResumeKill
	}
	s.current = cs
	s.handles, s.frameRefs = nil, map[int]int{}
	ids, notes := s.hitIDs, s.hitNotes
	s.hitIDs, s.hitNotes = nil, nil
	entry := false
	if st.Reason == interpreter.StopStep && s.entryStop {
		entry, s.entryStop = true, false
	}
	fnOnly := len(ids) > 0
	for _, id := range ids {
		if b := s.bps[id]; b == nil || !b.fn {
			fnOnly = false
		}
	}
	s.mu.Unlock()

	body := map[string]any{"threadId": st.Task, "allThreadsStopped": false}
	switch st.Reason {
	case interpreter.StopBreakpoint:
		body["reason"] = "breakpoint"
		if fnOnly {
			body["reason"] = "function breakpoint"
		}
		if len(ids) == 0 {
			ids = []int{st.Breakpoint}
		}
		body["hitBreakpointIds"] = ids
		if len(notes) > 0 {
			body["description"] = "Paused: a breakpoint expression failed"
			body["text"] = strings.Join(notes, "; ")
		}
	case interpreter.StopCatch:
		kind, msg, _, _, _ := runtime.ClassifyError(st.Err)
		body["reason"] = "exception"
		body["description"] = fmt.Sprintf("Paused on an error of kind %q", kind)
		body["text"] = msg
	case interpreter.StopPause:
		body["reason"] = "pause"
	default:
		body["reason"] = "step"
		if entry {
			body["reason"] = "entry"
		}
	}
	for _, n := range notes {
		s.output("stderr", n+"\n")
	}
	s.event("stopped", body)

	for {
		select {
		case <-cs.kill:
			s.release(cs)
			return interpreter.ResumeKill
		case req := <-cs.reqs:
			if mode, resume := s.stopped(cs, req); resume {
				s.release(cs)
				return mode
			}
		}
	}
}

// release ends a stop: its handles go, and requests that came too late are
// refused.
func (s *dapServer) release(cs *dapStop) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.current = nil
	s.handles, s.frameRefs = nil, map[int]int{}
	for {
		select {
		case req := <-cs.reqs:
			s.fail(req, "task %d is no longer stopped", cs.st.Task)
		default:
			return
		}
	}
}

// forward hands a request to the stopped task, or answers what it can
// without one.
func (s *dapServer) forward(req *dapRequest) {
	s.mu.Lock()
	cs := s.current
	if cs != nil {
		select {
		case cs.reqs <- req:
		default:
			s.mu.Unlock()
			s.fail(req, "too many requests queued for the stopped task")
			return
		}
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if req.Command == "stackTrace" {
		s.positionTrace(req)
		return
	}
	s.fail(req, "%s needs a stopped task, and none is stopped", req.Command)
}

// handleRef finds handle ref of the current stop. Call with mu held.
func (s *dapServer) handleRef(ref int) *dapHandle {
	if ref < 1 || ref > len(s.handles) {
		return nil
	}
	return s.handles[ref-1]
}

// newHandle adds a handle. Call with mu held.
func (s *dapServer) newHandle(h *dapHandle) int {
	s.handles = append(s.handles, h)
	return len(s.handles)
}

func (s *dapServer) threadArg(req *dapRequest) (int, error) {
	var a struct {
		ThreadID *int `json:"threadId"`
	}
	if err := req.decode(&a); err != nil {
		return 0, err
	}
	if a.ThreadID == nil {
		return 0, fmt.Errorf("%s needs threadId", req.Command)
	}
	return *a.ThreadID, nil
}

// stopped handles a request on the stopped task's goroutine; resume reports
// that the task goes on, with mode.
func (s *dapServer) stopped(cs *dapStop, req *dapRequest) (mode interpreter.StepMode, resume bool) {
	defer s.recovered(req)
	st := cs.st
	switch req.Command {
	case "continue", "next", "stepIn", "stepOut":
		tid, err := s.threadArg(req)
		if err != nil {
			s.fail(req, "%v", err)
			return 0, false
		}
		if tid != st.Task {
			s.fail(req, "task %d is not stopped (task %d is)", tid, st.Task)
			return 0, false
		}
		switch req.Command {
		case "continue":
			s.respond(req, map[string]any{"allThreadsContinued": false})
			return interpreter.ResumeContinue, true
		case "next":
			s.respond(req, nil)
			return interpreter.ResumeNext, true
		case "stepIn":
			s.respond(req, nil)
			return interpreter.ResumeStep, true
		default:
			if len(st.Frames()) < 2 {
				s.fail(req, "the task is in its outermost frame: there is no caller to return to (continue runs it on)")
				return 0, false
			}
			s.respond(req, nil)
			return interpreter.ResumeFinish, true
		}
	case "stackTrace":
		s.stackTrace(cs, req)
	case "scopes":
		s.scopes(cs, req)
	case "variables":
		s.variables(cs, req)
	case "evaluate":
		s.evaluate(cs, req)
	case "exceptionInfo":
		tid, err := s.threadArg(req)
		if err != nil {
			s.fail(req, "%v", err)
			return 0, false
		}
		if tid != st.Task || st.Reason != interpreter.StopCatch {
			s.fail(req, "task %d is not stopped at a thrown error", tid)
			return 0, false
		}
		kind, msg, _, _, _ := runtime.ClassifyError(st.Err)
		mode := "always"
		if !st.Handled {
			mode = "unhandled"
		}
		s.respond(req, map[string]any{"exceptionId": kind, "description": msg, "breakMode": mode,
			"details": map[string]any{"message": msg, "typeName": kind}})
	}
	return 0, false
}

// sourceFor is the Source of a file: a system module also gets a
// sourceReference, so the editor shows the text the interpreter loaded,
// read-only.
func (s *dapServer) sourceFor(file string) map[string]any {
	src := map[string]any{"name": filepath.Base(file), "path": file}
	if s.sysDir != "" {
		if rel, err := filepath.Rel(s.sysDir, file); err == nil && !strings.HasPrefix(rel, "..") {
			s.mu.Lock()
			ref, ok := s.srcRefs[file]
			if !ok {
				s.srcPaths = append(s.srcPaths, file)
				ref = len(s.srcPaths)
				s.srcRefs[file] = ref
			}
			s.mu.Unlock()
			src["name"] = "<sys>/" + filepath.ToSlash(rel)
			src["sourceReference"] = ref
			src["presentationHint"] = "deemphasize"
			src["origin"] = "system module"
		}
	}
	return src
}

func (s *dapServer) source(req *dapRequest) {
	var a struct {
		Source          *dapSourceArg `json:"source"`
		SourceReference int           `json:"sourceReference"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	ref := a.SourceReference
	if a.Source != nil && a.Source.SourceReference > 0 {
		ref = a.Source.SourceReference
	}
	s.mu.Lock()
	path := ""
	if ref >= 1 && ref <= len(s.srcPaths) {
		path = s.srcPaths[ref-1]
	}
	s.mu.Unlock()
	if path == "" {
		s.fail(req, "no source with reference %d", ref)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.respond(req, map[string]any{"content": string(data), "mimeType": "text/x-jennifer"})
}

func (s *dapServer) threads(req *dapRequest) {
	s.mu.Lock()
	started := s.started && s.d != nil
	s.mu.Unlock()
	out := []map[string]any{}
	if !started {
		out = append(out, map[string]any{"id": 1, "name": "main"})
		s.respond(req, map[string]any{"threads": out})
		return
	}
	for _, t := range s.d.Tasks() {
		name := "main"
		if t.SpawnFile != "" {
			name = fmt.Sprintf("task %d (spawned at %s:%d)", t.ID, filepath.Base(t.SpawnFile), t.SpawnLine)
		}
		out = append(out, map[string]any{"id": t.ID, "name": name})
	}
	s.respond(req, map[string]any{"threads": out})
}

func (s *dapServer) pause(req *dapRequest) {
	s.mu.Lock()
	started, ended := s.started, s.ended
	s.mu.Unlock()
	if !started || ended || s.noDebug {
		s.fail(req, "the program is not running")
		return
	}
	if _, err := s.threadArg(req); err != nil {
		s.fail(req, "%v", err)
		return
	}
	// The engine stops the next task that reaches a statement; the stopped
	// event names it.
	s.d.RequestPause()
	s.respond(req, nil)
}

type stackArgs struct {
	ThreadID   *int `json:"threadId"`
	StartFrame int  `json:"startFrame"`
	Levels     int  `json:"levels"`
}

func (s *dapServer) stackTrace(cs *dapStop, req *dapRequest) {
	var a stackArgs
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	if a.ThreadID == nil {
		s.fail(req, "stackTrace needs threadId")
		return
	}
	if *a.ThreadID != cs.st.Task {
		s.positionTrace(req)
		return
	}
	if a.StartFrame < 0 {
		s.fail(req, "stackTrace: startFrame %d is negative", a.StartFrame)
		return
	}
	frames := cs.st.Frames()
	out := []map[string]any{}
	start, end := dapPage(a.StartFrame, a.Levels, len(frames))
	for k := start; k < end; k++ {
		f := frames[k]
		s.mu.Lock()
		id, ok := s.frameRefs[k]
		if !ok {
			id = s.newHandle(&dapHandle{kind: hFrame, frame: k, scope: map[string]int{}})
			s.frameRefs[k] = id
		}
		s.mu.Unlock()
		out = append(out, map[string]any{"id": id, "name": f.Func, "source": s.sourceFor(f.File),
			"line": s.line(f.Line), "column": s.col(f.Col)})
	}
	s.respond(req, map[string]any{"stackFrames": out, "totalFrames": len(frames)})
}

// dapPage is the range [from, to) of n items that a request's start and count
// select; a count of 0 or less asks for every item from start on.
func dapPage(start, count, n int) (from, to int) {
	if start < 0 || start > n {
		start = n
	}
	if count > 0 && count < n-start {
		return start, start + count
	}
	return start, n
}

// positionTrace answers stackTrace for a task that is not stopped: one frame,
// the statement it runs (or ran last), with no variables.
func (s *dapServer) positionTrace(req *dapRequest) {
	var a stackArgs
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	if a.ThreadID == nil {
		s.fail(req, "stackTrace needs threadId")
		return
	}
	if a.StartFrame < 0 {
		s.fail(req, "stackTrace: startFrame %d is negative", a.StartFrame)
		return
	}
	if s.d == nil {
		s.fail(req, "no task %d", *a.ThreadID)
		return
	}
	for _, t := range s.d.Tasks() {
		if t.ID != *a.ThreadID {
			continue
		}
		out := []map[string]any{}
		if t.File != "" && a.StartFrame == 0 {
			s.mu.Lock()
			id := s.newHandle(&dapHandle{kind: hPosFrame})
			s.mu.Unlock()
			out = append(out, map[string]any{"id": id, "name": fmt.Sprintf("task %d (%s)", t.ID, t.State),
				"source": s.sourceFor(t.File), "line": s.line(t.Line), "column": s.col(t.Col),
				"presentationHint": "subtle"})
		}
		s.respond(req, map[string]any{"stackFrames": out, "totalFrames": len(out)})
		return
	}
	s.fail(req, "no task %d (it may have finished)", *a.ThreadID)
}

func (s *dapServer) scopes(cs *dapStop, req *dapRequest) {
	var a struct {
		FrameID int `json:"frameId"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.mu.Lock()
	h := s.handleRef(a.FrameID)
	if h == nil || (h.kind != hFrame && h.kind != hPosFrame) {
		s.mu.Unlock()
		s.fail(req, "no frame %d in this stop", a.FrameID)
		return
	}
	if h.kind == hPosFrame {
		s.mu.Unlock()
		s.respond(req, map[string]any{"scopes": []any{}})
		return
	}
	scope := func(key string, kind int) int {
		if ref, ok := h.scope[key]; ok {
			return ref
		}
		ref := s.newHandle(&dapHandle{kind: kind, frame: h.frame})
		h.scope[key] = ref
		return ref
	}
	out := []map[string]any{}
	if !cs.st.IsTopLevel(h.frame) || hasBlockLocals(cs.st, h.frame) {
		out = append(out, map[string]any{"name": "Locals", "presentationHint": "locals",
			"variablesReference": scope("L", hLocals), "expensive": false})
	}
	out = append(out, map[string]any{"name": "Globals", "variablesReference": scope("G", hGlobals), "expensive": false})
	s.mu.Unlock()
	s.respond(req, map[string]any{"scopes": out})
}

// hasBlockLocals reports whether a top-level frame runs inside a block that
// declared variables, which then show under Locals.
func hasBlockLocals(st *interpreter.Stop, frame int) bool {
	vars, err := st.BlockLocals(frame)
	return err == nil && len(vars) > 0
}

// dapTypeName is a value's type as the variables view shows it.
func dapTypeName(v runtime.Value) string {
	switch v.Kind {
	case runtime.KindStruct, runtime.KindEnum:
		if n := v.StructName(); n != "" {
			return n
		}
	case runtime.KindList:
		if t := v.ElemTyp(); t != nil {
			return "list of " + t.String()
		}
	case runtime.KindMap:
		if k, vt := v.KeyTyp(), v.ValTyp(); k != nil && vt != nil {
			return "map of " + k.String() + " to " + vt.String()
		}
	}
	return v.Kind.String()
}

// expandable reports whether a value has parts to show.
func expandable(v runtime.Value) bool {
	switch v.Kind {
	case runtime.KindList:
		return len(v.List()) > 0
	case runtime.KindMap:
		return len(v.Map()) > 0
	case runtime.KindStruct, runtime.KindEnum:
		return len(v.Fields()) > 0
	}
	return false
}

// variable is one row of a variables response; parent holds the child
// handles, so a value keeps its reference for the stop. Call with mu held.
func (s *dapServer) variable(parent *dapHandle, name, typ string, v runtime.Value, moved bool, eval string) map[string]any {
	row := map[string]any{"name": name, "variablesReference": 0}
	if typ == "" && !moved {
		typ = dapTypeName(v)
	}
	if typ != "" {
		row["type"] = typ
	}
	if eval != "" {
		row["evaluateName"] = eval
	}
	if moved {
		row["value"] = "<moved>"
		return row
	}
	row["value"] = interpreter.ShowValue(v)
	if expandable(v) {
		if parent.kids == nil {
			parent.kids = map[string]int{}
		}
		ref, ok := parent.kids[name]
		if !ok {
			ref = s.newHandle(&dapHandle{kind: hValue, val: v, eval: eval})
			parent.kids[name] = ref
		}
		row["variablesReference"] = ref
		switch v.Kind {
		case runtime.KindList:
			row["indexedVariables"] = len(v.List())
		case runtime.KindMap:
			row["namedVariables"] = len(v.Map())
		default:
			row["namedVariables"] = len(v.Fields())
		}
	}
	return row
}

func (s *dapServer) variables(cs *dapStop, req *dapRequest) {
	var a struct {
		Ref   int    `json:"variablesReference"`
		Start int    `json:"start"`
		Count int    `json:"count"`
		Filt  string `json:"filter"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.mu.Lock()
	h := s.handleRef(a.Ref)
	s.mu.Unlock()
	if h == nil || h.kind == hFrame || h.kind == hPosFrame {
		s.fail(req, "no variables reference %d in this stop", a.Ref)
		return
	}
	var vars []interpreter.Var
	var err error
	switch h.kind {
	case hLocals:
		vars, err = cs.st.BlockLocals(h.frame)
	case hGlobals:
		vars, err = cs.st.Globals(h.frame)
	}
	if err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	if h.kind != hValue {
		from, to := dapPage(a.Start, a.Count, len(vars))
		for _, v := range vars[from:to] {
			out = append(out, s.variable(h, v.Name, v.Type, v.Raw, v.Moved, v.Name))
		}
		s.respond(req, map[string]any{"variables": out})
		return
	}
	v := h.val
	sub := func(suffix string) string {
		if h.eval == "" {
			return ""
		}
		return h.eval + suffix
	}
	switch v.Kind {
	case runtime.KindList:
		items := v.List()
		if a.Filt != "named" {
			from, to := dapPage(a.Start, a.Count, len(items))
			for k := from; k < to; k++ {
				idx := fmt.Sprintf("[%d]", k)
				out = append(out, s.variable(h, idx, "", items[k], false, sub(idx)))
			}
		}
	case runtime.KindMap:
		if a.Filt != "indexed" {
			entries := v.Map()
			from, to := dapPage(a.Start, a.Count, len(entries))
			for _, e := range entries[from:to] {
				key := interpreter.ShowValue(e.Key)
				eval := ""
				switch e.Key.Kind {
				case runtime.KindString, runtime.KindInt, runtime.KindBool:
					eval = sub("[" + key + "]")
				}
				out = append(out, s.variable(h, key, "", e.Value, false, eval))
			}
		}
	case runtime.KindStruct, runtime.KindEnum:
		if a.Filt != "indexed" {
			fields := v.Fields()
			from, to := dapPage(a.Start, a.Count, len(fields))
			for _, f := range fields[from:to] {
				eval := ""
				if v.Kind == runtime.KindStruct {
					eval = sub("." + f.Name)
				}
				out = append(out, s.variable(h, f.Name, "", f.Value, false, eval))
			}
		}
	}
	s.respond(req, map[string]any{"variables": out})
}

func (s *dapServer) evaluate(cs *dapStop, req *dapRequest) {
	var a struct {
		Expression string `json:"expression"`
		FrameID    *int   `json:"frameId"`
		Context    string `json:"context"`
	}
	if err := req.decode(&a); err != nil {
		s.fail(req, "%v", err)
		return
	}
	frame := 0
	s.mu.Lock()
	if a.FrameID != nil {
		h := s.handleRef(*a.FrameID)
		if h == nil || h.kind != hFrame {
			s.mu.Unlock()
			s.fail(req, "no frame %d of the stopped task", *a.FrameID)
			return
		}
		frame = h.frame
	}
	s.mu.Unlock()
	v, err := cs.st.EvalValue(frame, a.Expression)
	if err != nil {
		s.fail(req, "%v", err)
		return
	}
	s.mu.Lock()
	holder := &dapHandle{}
	row := s.variable(holder, "result", "", v, false, strings.TrimSpace(a.Expression))
	s.mu.Unlock()
	body := map[string]any{"result": row["value"], "type": row["type"], "variablesReference": row["variablesReference"]}
	for _, k := range []string{"indexedVariables", "namedVariables"} {
		if n, ok := row[k]; ok {
			body[k] = n
		}
	}
	s.respond(req, body)
}
