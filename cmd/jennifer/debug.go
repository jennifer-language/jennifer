// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo || tinygo_devtools

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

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
	"jennifer-lang.dev/jennifer/internal/termtext"
)

// debugPrompt is the debugger's prompt; a scripted session echoes each
// command after it.
const debugPrompt = "(debug) "

// debugOptions are `jennifer debug`'s flags.
type debugOptions struct {
	path      string
	progArgs  []string
	commands  string
	sysmoddir string
	vendor    string
	includes  []string
	showHelp  bool
	dap       bool
}

// runDebug implements `jennifer debug [flags] <file.j> [args...]`, the
// terminal debugger (M30.23; the engine is internal/interpreter/debug.go).
func runDebug(args []string) int { return runDebugTo(args, nil, nil) }

// runDebugTo is runDebug with the debugger's output (with --commands; nil is
// stderr) and the program's stdout (nil: os.Stdout) given, for tests.
func runDebugTo(args []string, cmdOut, progOut io.Writer) int {
	opts, ok := parseDebugArgs(args)
	if !ok {
		return 2
	}
	if opts.showHelp {
		debugUsage(stdout)
		return 0
	}
	if opts.dap {
		return runDAPStdio()
	}
	if opts.path == "-" {
		fmt.Fprintln(os.Stderr, "jennifer debug: the program must be a file (the debugger shows its source)")
		return 2
	}
	src, label, absPath, baseDir, loaded := loadProgramSource(opts.path)
	if !loaded {
		return 2
	}
	if rerr := reqcheck.CheckRequirements(src, label); rerr != nil {
		fmt.Fprintf(os.Stderr, "jennifer: %s\n", rerr.Error())
		return 1
	}
	tokens, err := lexer.TokenizeWithFile(src, absPath)
	if err == nil {
		tokens, err = preproc.Process(tokens, baseDir, absPath)
	}
	var prog *parser.Program
	if err == nil {
		prog, err = parser.ParseTokens(tokens)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}

	sess := &debugSession{sources: map[string][]string{}}
	watchStarted := func() {} // hands SIGINT over to watchDebugSignals
	if opts.commands != "" {
		f, err := os.Open(opts.commands)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer debug: %v\n", err)
			return 2
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sess.read = func(prompt string) (string, error) {
			if !sc.Scan() {
				if err := sc.Err(); err != nil {
					return "", err
				}
				return "", io.EOF
			}
			line := sc.Text()
			sess.printf("%s%s\n", prompt, line)
			return line, nil
		}
		sess.out = cmdOut
		if sess.out == nil {
			sess.out = os.Stderr
		}
	} else {
		// The program keeps stdin, stdout and stderr: the commands come from
		// the terminal itself.
		tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer debug: no terminal to read commands from (%v); give them in a file with --commands FILE\n", err)
			return 2
		}
		defer tty.Close()
		sess.out = tty
		cook, raw, rawOK := termModes(tty)
		defer cook()
		if rawOK {
			cook()
			// A signal that ends the process at the prompt cooks the terminal
			// first and keeps termMu, so no prompt makes it raw again.
			var termMu sync.Mutex
			started, stop := installDebugSignalRestore(func() {
				termMu.Lock()
				cook()
				termlib.RestoreAll()
			})
			defer stop()
			watchStarted = sync.OnceFunc(started)
			defer watchStarted()
			// The session writes through the editor's writer too, so the
			// editor knows a prompt starts on a fresh line.
			cw := &crlfWriter{w: tty}
			sess.out = cw
			editor := newLineEditor(tty, cw, newReplHistory())
			sess.read = func(prompt string) (string, error) {
				termMu.Lock()
				raw()
				termMu.Unlock()
				defer func() {
					termMu.Lock()
					cook()
					termMu.Unlock()
				}()
				for {
					line, err := editor.readLine(prompt)
					if errors.Is(err, errLineCancelled) {
						continue
					}
					return line, err
				}
			}
		} else {
			br := bufio.NewReader(tty)
			sess.read = func(prompt string) (string, error) {
				sess.printf("%s", prompt)
				line, err := br.ReadString('\n')
				if err != nil && line == "" {
					return "", err
				}
				return strings.TrimRight(line, "\r\n"), nil
			}
		}
	}

	oslib.SetUserArgs(append([]string{opts.path}, opts.progArgs...))
	in := interpreter.New()
	if progOut != nil {
		in.Out = progOut
	}
	installLibraries(in)
	sm, smErr := setupSysmoddir(opts.sysmoddir)
	if smErr != nil {
		fmt.Fprintf(os.Stderr, "jennifer debug: %v\n", smErr)
		return 2
	}
	searchDirs := append([]string{sm.Dir}, opts.includes...)
	in.EnableModules(baseDir, searchDirs, loadModuleProgram, installLibraries)
	in.SetVendorRoot(module.FindVendorRoot(opts.vendor, baseDir))

	d := interpreter.NewDebugger()
	if err := d.AddProgram(prog); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", label, err.Error())
		printErrorContext(src, absPath, err)
		return 1
	}
	in.SetDebugger(d)
	sess.d = d
	sess.entry = absPath
	sess.sysDir = module.RealPath(sm.Dir)
	if wd, err := os.Getwd(); err == nil {
		sess.workDir = module.RealPath(wd)
	}
	d.OnStop = sess.onStop
	d.OnResolve = func(bp interpreter.Breakpoint) { sess.printf("breakpoint %d resolved %s\n", bp.ID, sess.where(&bp)) }
	defer sess.close()

	sess.printf("jennifer debug: %s (type help for the commands; continue runs it, step stops at its first statement)\n", sess.show(absPath))
	mode, quit := sess.beforeStart()
	if quit {
		return 0
	}
	if mode != interpreter.ResumeContinue {
		d.StepIntoEntry()
	}

	defer termlib.RestoreAll()
	defer sqllib.CloseAll()
	watchStarted()
	stopSignals := watchDebugSignals(d, &sess.running, func(s string) { sess.printf("%s\n", s) })
	defer stopSignals()

	done := make(chan int, 1)
	sess.running.Store(true)
	go func() {
		runErr := in.Run(prog)
		if runErr != nil {
			if _, ok := runErr.(*runtime.ExitSignal); !ok {
				fmt.Fprintf(os.Stderr, "%s: %s\n", label, runErr.Error())
				printErrorContext(src, absPath, runErr)
			}
		}
		unwaitedExit, unwaited := exitTaskScan(in, runErr, label, src, absPath)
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
		done <- code
	}()
	select {
	case code := <-done:
		// A task still stopped finishes its turn; tasks still running stop at
		// their next statement for good.
		d.End()
		sess.printf("program exited with status %d\n", code)
		return code
	case <-d.Done():
		sess.printf("session ended; the program did not finish\n")
		return 1
	}
}

// debugSession is the terminal front end of one `jennifer debug` run.
type debugSession struct {
	d       *interpreter.Debugger
	read    func(prompt string) (string, error)
	entry   string // the entry program's file
	sysDir  string
	workDir string
	running atomic.Bool

	mu     sync.Mutex // orders output from the stopped task, notes and signals
	out    io.Writer
	closed bool

	sources map[string][]string // file -> lines, for the source display
	stop    *interpreter.Stop
	frame   int // the selected frame of the stopped task
}

func (s *debugSession) printf(format string, a ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		fmt.Fprintf(s.out, format, a...)
	}
}

// close drops output that comes after the session (a note from a task the
// end left running).
func (s *debugSession) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// show is a path as the debugger prints it: relative to the working directory
// when under it, `<sys>/x.j` for a system module, else in full (as the
// profiler shows positions).
func (s *debugSession) show(file string) string {
	if s.sysDir != "" {
		if rel, err := filepath.Rel(s.sysDir, file); err == nil && !strings.HasPrefix(rel, "..") {
			return "<sys>/" + filepath.ToSlash(rel)
		}
	}
	if s.workDir != "" {
		if rel, err := filepath.Rel(s.workDir, file); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return file
}

func (s *debugSession) pos(file string, line, col int) string {
	return fmt.Sprintf("%s:%d:%d", s.show(file), line, col)
}

// sourceLine returns line n of file as it is shown, "" when it cannot be read.
func (s *debugSession) sourceLine(file string, n int) (string, bool) {
	lines, ok := s.sources[file]
	if !ok {
		data, err := readSourceBeside(file)
		if err == nil {
			lines = strings.Split(string(data), "\n")
		}
		s.sources[file] = lines
	}
	if n < 1 || n > len(lines) {
		return "", false
	}
	return termtext.Escape(strings.TrimRight(lines[n-1], "\r")), true
}

// beforeStart reads commands until one starts the program: continue (the
// returned mode is ResumeContinue) or step / next (ResumeStep). quit reports
// true.
func (s *debugSession) beforeStart() (interpreter.StepMode, bool) {
	for {
		line, err := s.read(debugPrompt)
		if err != nil {
			return 0, true
		}
		cmd, arg := splitCommand(line)
		switch cmd {
		case "":
		case "continue", "c", "run", "r":
			return interpreter.ResumeContinue, false
		case "step", "s", "next", "n":
			return interpreter.ResumeStep, false
		case "quit", "q":
			return 0, true
		case "print", "p", "locals", "stack", "bt", "frame", "list", "l", "finish", "tasks":
			s.printf("the program has not started: continue runs it, step stops at its first statement\n")
		default:
			s.common(cmd, arg)
		}
	}
}

// onStop is the engine's OnStop: show where the task stopped, then read
// commands until one resumes it.
func (s *debugSession) onStop(st *interpreter.Stop) interpreter.StepMode {
	s.running.Store(false)
	defer s.running.Store(true)
	s.stop, s.frame = st, 0
	defer func() { s.stop = nil }()
	s.printStop(st)
	for {
		line, err := s.read(debugPrompt)
		if err != nil {
			return interpreter.ResumeKill
		}
		cmd, arg := splitCommand(line)
		switch cmd {
		case "":
		case "continue", "c":
			return interpreter.ResumeContinue
		case "step", "s":
			return interpreter.ResumeStep
		case "next", "n":
			return interpreter.ResumeNext
		case "finish":
			if len(st.Frames()) < 2 {
				s.printf("finish: the task is in its outermost frame; continue runs it on\n")
				continue
			}
			return interpreter.ResumeFinish
		case "quit", "q":
			return interpreter.ResumeKill
		case "run", "r":
			s.printf("the program is running; continue resumes it\n")
		case "print", "p":
			out, err := st.Eval(s.frame, arg)
			if err != nil {
				s.printf("error: %s\n", err)
				continue
			}
			s.printf("%s\n", out)
		case "locals":
			s.locals(st)
		case "stack", "bt":
			s.stack(st)
		case "frame":
			n, err := strconv.Atoi(arg)
			if err != nil || n < 0 || n >= len(st.Frames()) {
				s.printf("frame: give a frame number from 0 to %d (see stack)\n", len(st.Frames())-1)
				continue
			}
			s.frame = n
			f := st.Frames()[n]
			s.printf("#%d  %s at %s\n", n, f.Func, s.pos(f.File, f.Line, f.Col))
		case "list", "l":
			f := st.Frames()[s.frame]
			s.list(f.File, f.Line)
		case "tasks":
			s.tasks(st)
		default:
			s.common(cmd, arg)
		}
	}
}

// common runs the commands that work whether or not a task is stopped.
func (s *debugSession) common(cmd, arg string) {
	switch cmd {
	case "break", "b":
		s.breakCmd(arg)
	case "delete", "d":
		s.deleteCmd(arg)
	case "breakpoints", "info":
		s.breakpoints()
	case "catch":
		s.catchCmd(arg)
	case "help", "h":
		s.help()
	default:
		s.printf("unknown command %q (type help)\n", cmd)
	}
}

func splitCommand(line string) (cmd, arg string) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", ""
	}
	k := strings.IndexAny(line, " \t")
	if k < 0 {
		return line, ""
	}
	return line[:k], strings.TrimSpace(line[k+1:])
}

func (s *debugSession) printStop(st *interpreter.Stop) {
	frames := st.Frames()
	where := "?"
	file, line := "", 0
	if len(frames) > 0 {
		f := frames[0]
		where = fmt.Sprintf("%s at %s", f.Func, s.pos(f.File, f.Line, f.Col))
		file, line = f.File, f.Line
	}
	switch st.Reason {
	case interpreter.StopBreakpoint:
		s.printf("[task %d] breakpoint %d: %s\n", st.Task, st.Breakpoint, where)
	case interpreter.StopCatch:
		kind, msg, _, _, _ := runtime.ClassifyError(st.Err)
		s.printf("[task %d] error thrown, kind %q: %s\n  in %s\n", st.Task, kind, msg, where)
	case interpreter.StopPause:
		s.printf("[task %d] interrupted: %s\n", st.Task, where)
	default:
		s.printf("[task %d] %s\n", st.Task, where)
	}
	if text, ok := s.sourceLine(file, line); ok {
		s.printf("%5d | %s\n", line, text)
	}
}

func (s *debugSession) locals(st *interpreter.Stop) {
	vars, err := st.Locals(s.frame)
	if err != nil {
		s.printf("error: %s\n", err)
		return
	}
	if len(vars) == 0 {
		s.printf("(no variables)\n")
		return
	}
	for _, v := range vars {
		name := v.Name
		if v.Type != "" {
			name += " as " + v.Type
		}
		if v.Moved {
			s.printf("%s = <moved>\n", name)
			continue
		}
		s.printf("%s = %s\n", name, v.Value)
	}
}

func (s *debugSession) stack(st *interpreter.Stop) {
	for k, f := range st.Frames() {
		mark := " "
		if k == s.frame {
			mark = "*"
		}
		s.printf("%s#%d  %s at %s\n", mark, k, f.Func, s.pos(f.File, f.Line, f.Col))
	}
}

func (s *debugSession) list(file string, line int) {
	for n := line - 5; n <= line+5; n++ {
		text, ok := s.sourceLine(file, n)
		if !ok {
			continue
		}
		mark := " "
		if n == line {
			mark = ">"
		}
		s.printf("%s%4d | %s\n", mark, n, text)
	}
}

func (s *debugSession) tasks(st *interpreter.Stop) {
	for _, t := range s.d.Tasks() {
		mark := " "
		if t.ID == st.Task {
			mark = "*"
		}
		at := "-"
		if t.File != "" {
			at = s.pos(t.File, t.Line, t.Col)
		}
		line := fmt.Sprintf("%s task %d  %-8s %s", mark, t.ID, t.State, at)
		if t.SpawnFile != "" {
			line += "  (spawned at " + s.pos(t.SpawnFile, t.SpawnLine, t.SpawnCol) + ")"
		} else {
			line += "  (main)"
		}
		s.printf("%s\n", line)
	}
}

// breakCmd sets a breakpoint: LINE (in the entry program), FILE:LINE, FUNC or
// STEM.FUNC (a module's function).
func (s *debugSession) breakCmd(arg string) {
	if arg == "" || strings.ContainsAny(arg, " \t") {
		s.printf("break: give one location: LINE, FILE:LINE, FUNC or MODULE.FUNC\n")
		return
	}
	file, line, fn := "", 0, ""
	if n, err := strconv.Atoi(arg); err == nil {
		line = n
	} else if k := strings.LastIndexByte(arg, ':'); k > 0 {
		n, err := strconv.Atoi(arg[k+1:])
		if err != nil {
			s.printf("break: %q is not FILE:LINE\n", arg)
			return
		}
		file, line = arg[:k], n
		if rest, ok := strings.CutPrefix(file, "<sys>/"); ok {
			file = filepath.Join(s.sysDir, rest)
		}
	} else {
		fn = arg
	}
	bp, err := s.d.Break(file, line, fn, s.entry)
	if err != nil {
		s.printf("break: %s\n", err)
		return
	}
	s.printf("breakpoint %d %s\n", bp.ID, s.where(bp))
}

// where describes a breakpoint's locations for the user.
func (s *debugSession) where(bp *interpreter.Breakpoint) string {
	if bp.Pending() {
		if bp.Func != "" {
			return fmt.Sprintf("pending: %s (its module has not loaded)", bp.Func)
		}
		return fmt.Sprintf("pending: %s:%d (no loaded file matches it yet)", s.show(bp.File), bp.Line)
	}
	var parts []string
	for _, l := range bp.Locs {
		p := s.pos(l.File, l.Line, l.Col)
		if bp.Func == "" && l.Line != bp.Line {
			p += fmt.Sprintf(" (line %d has no statement)", bp.Line)
		}
		parts = append(parts, p)
	}
	w := "at " + strings.Join(parts, ", ")
	if bp.Func != "" {
		w = "at " + bp.Func + ", " + strings.Join(parts, ", ")
	}
	return w
}

func (s *debugSession) deleteCmd(arg string) {
	if arg == "all" {
		_ = s.d.Delete(0)
		s.printf("deleted all breakpoints\n")
		return
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		s.printf("delete: give a breakpoint number, or all\n")
		return
	}
	if err := s.d.Delete(n); err != nil {
		s.printf("delete: %s\n", err)
		return
	}
	s.printf("deleted breakpoint %d\n", n)
}

func (s *debugSession) breakpoints() {
	bps := s.d.Breakpoints()
	if len(bps) == 0 {
		s.printf("no breakpoints\n")
	}
	for k := range bps {
		s.printf("%d  %s\n", bps[k].ID, s.where(&bps[k]))
	}
	on, kinds := s.d.Catch()
	switch {
	case !on:
		s.printf("catch: off\n")
	case len(kinds) == 0:
		s.printf("catch: every error\n")
	default:
		s.printf("catch: %s\n", strings.Join(kinds, ", "))
	}
}

func (s *debugSession) catchCmd(arg string) {
	switch arg {
	case "":
		s.d.SetCatch(true, nil)
		s.printf("catch: stop where any error is thrown\n")
	case "off":
		s.d.SetCatch(false, nil)
		s.printf("catch: off\n")
	default:
		kinds := strings.Fields(arg)
		s.d.SetCatch(true, kinds)
		s.printf("catch: stop where an error of kind %s is thrown\n", strings.Join(kinds, ", "))
	}
}

func (s *debugSession) help() {
	s.printf(`commands (the short form in brackets):
  break LOC [b]        stop at LOC: LINE (in the program), FILE:LINE, FUNC or MODULE.FUNC
  delete N|all [d]     remove a breakpoint
  breakpoints [info]   list the breakpoints and the catch setting
  catch [KIND...|off]  stop where an error is thrown (any kind, or the kinds given)
  continue [c]         run until a breakpoint, a catch or Ctrl-C
  step [s]             run to the next statement, into a called function
  next [n]             run to the next statement in this function or its caller
  finish               run until this function returns to its caller
  print EXPR [p]       evaluate an expression in the selected frame
  locals               the selected frame's variables
  stack [bt]           the stopped task's frames
  frame N              select frame N for print, locals and list
  list [l]             the source around the selected frame's statement
  tasks                the program's tasks
  help [h]             this list
  quit [q]             end the session (and the program)
`)
}

// parseDebugArgs parses the debug flags; they precede the file, and anything
// after the file is the program's own arguments.
func parseDebugArgs(args []string) (debugOptions, bool) {
	var opts debugOptions
	i := 0
	// pathValue reads a path flag; a missing or empty value is refused.
	pathValue := func(name, kind string) (string, bool) {
		v, err := pathFlag(args, &i, name, kind)
		if err != nil {
			fmt.Fprintf(os.Stderr, "jennifer debug: %v\n", err)
			return "", false
		}
		return v, true
	}
	isFlag := func(a, name string) bool { return a == name || strings.HasPrefix(a, name+"=") }
	for i < len(args) {
		a := args[i]
		if a == "-h" || a == "--help" {
			opts.showHelp = true
			return opts, true
		}
		if a == "--dap" {
			// The program and its settings come in the launch request.
			if len(args) != 1 {
				fmt.Fprintln(os.Stderr, "jennifer debug: --dap takes no other arguments (the editor's launch request names the program)")
				return opts, false
			}
			opts.dap = true
			return opts, true
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			break
		}
		var ok bool
		switch {
		case isFlag(a, "--commands"):
			opts.commands, ok = pathValue("--commands", "file")
		case isFlag(a, "--sysmoddir"):
			opts.sysmoddir, ok = pathValue("--sysmoddir", "directory")
		case isFlag(a, "--vendor"):
			opts.vendor, ok = pathValue("--vendor", "directory")
		case isFlag(a, "-I"):
			var d string
			d, ok = pathValue("-I", "directory")
			opts.includes = append(opts.includes, d)
		default:
			fmt.Fprintf(os.Stderr, "jennifer debug: unknown flag %q\n", a)
			debugUsage(os.Stderr)
			return opts, false
		}
		if !ok {
			return opts, false
		}
		i++
	}
	if i >= len(args) {
		fmt.Fprintln(os.Stderr, "jennifer debug: expected a source file")
		debugUsage(os.Stderr)
		return opts, false
	}
	opts.path = args[i]
	opts.progArgs = args[i+1:]
	return opts, true
}

func debugUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer debug [--commands FILE] [--sysmoddir D] [-I DIR] [--vendor DIR] <file.j> [args...]")
	fmt.Fprintln(w, "       jennifer debug --dap")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run the program under the debugger: breakpoints by line or function, step / next /")
	fmt.Fprintln(w, "finish, print an expression, the locals, the stack and the tasks. The session")
	fmt.Fprintln(w, "starts before the program runs; type help at the prompt for the commands.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "The program keeps its stdin, stdout and stderr: the debugger reads its commands")
	fmt.Fprintln(w, "from the terminal (/dev/tty) and writes to it. Without a terminal, give them in a file.")
	fmt.Fprintln(w, "  --commands FILE  read the commands from FILE, one per line (# starts a comment),")
	fmt.Fprintln(w, "                   echo them and write the session to stderr; its end quits")
	fmt.Fprintln(w, "  --sysmoddir D    system module directory for bare imports (default: built-in)")
	fmt.Fprintln(w, "  -I DIR           add DIR to the module search path (repeatable)")
	fmt.Fprintln(w, "  --vendor DIR     vendor root for @scope/package imports")
	fmt.Fprintln(w, "  --dap            serve the Debug Adapter Protocol on stdin / stdout for an editor")
	fmt.Fprintln(w, "                   (the launch request names the program; default binary only)")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Ctrl-C while the program runs stops it at the next statement any task reaches.")
	fmt.Fprintln(w, "The exit status is the program's; ending the session before it finished gives 1.")
}
