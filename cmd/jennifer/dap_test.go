// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// dapWait bounds every wait for a message: a failure bound, never the thing
// a test checks.
var dapWait = testslow.Scale(20 * time.Second)

// dapClient is a scripted DAP client driving a server over a pair of pipes
// (or a subprocess's stdin and stdout).
type dapClient struct {
	t       *testing.T
	w       io.Writer
	seq     int
	msgs    chan map[string]any
	backlog []map[string]any
	code    chan int
	diag    *syncBuf
}

func newDAPClient(t *testing.T, w io.Writer, r io.Reader) *dapClient {
	c := &dapClient{t: t, w: w, msgs: make(chan map[string]any, 256), code: make(chan int, 1), diag: &syncBuf{}}
	go func() {
		br := bufio.NewReader(r)
		for {
			body, err := readDAPMessage(br)
			if err != nil {
				close(c.msgs)
				return
			}
			var m map[string]any
			if err := json.Unmarshal(body, &m); err != nil {
				close(c.msgs)
				return
			}
			c.msgs <- m
		}
	}()
	return c
}

// startDAP writes the files (name -> source) to a fresh directory, makes it
// the working directory and starts a server in-process.
func startDAP(t *testing.T, files map[string]string) (*dapClient, string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return startDAPServer(t), dir
}

func startDAPServer(t *testing.T) *dapClient {
	sr, cw := io.Pipe()
	cr, sw := io.Pipe()
	c := newDAPClient(t, cw, cr)
	s := newDAPServer(sw, c.diag)
	go func() {
		code := s.serve(sr)
		c.code <- code
		sw.Close()
	}()
	t.Cleanup(func() { cw.Close() })
	return c
}

func (c *dapClient) send(command string, args any) int {
	c.seq++
	m := map[string]any{"seq": c.seq, "type": "request", "command": command}
	if args != nil {
		m["arguments"] = args
	}
	body, _ := json.Marshal(m)
	c.raw(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body))
	return c.seq
}

func (c *dapClient) raw(s string) {
	if _, err := io.WriteString(c.w, s); err != nil {
		c.t.Fatalf("writing to the adapter: %v", err)
	}
}

// next returns the first message (from the backlog first) that match
// accepts, keeping the others in order.
func (c *dapClient) next(what string, match func(map[string]any) bool) map[string]any {
	c.t.Helper()
	for k, m := range c.backlog {
		if match(m) {
			c.backlog = append(c.backlog[:k], c.backlog[k+1:]...)
			return m
		}
	}
	deadline := time.After(dapWait)
	for {
		select {
		case m, ok := <-c.msgs:
			if !ok {
				c.t.Fatalf("the adapter closed its output while waiting for %s; unread: %v\n%s", what, c.backlog, c.diag.String())
			}
			if match(m) {
				return m
			}
			c.backlog = append(c.backlog, m)
		case <-deadline:
			c.t.Fatalf("no %s within %v; unread: %v", what, dapWait, c.backlog)
		}
	}
}

func (c *dapClient) response(seq int) map[string]any {
	c.t.Helper()
	return c.next(fmt.Sprintf("response to %d", seq), func(m map[string]any) bool {
		return m["type"] == "response" && m["request_seq"] == float64(seq)
	})
}

func (c *dapClient) event(name string) map[string]any {
	c.t.Helper()
	m := c.next("event "+name, func(m map[string]any) bool { return m["type"] == "event" && m["event"] == name })
	b, _ := m["body"].(map[string]any)
	if b == nil {
		b = map[string]any{}
	}
	return b
}

// do sends a request that must succeed and returns its body.
func (c *dapClient) do(command string, args any) map[string]any {
	c.t.Helper()
	r := c.response(c.send(command, args))
	if r["success"] != true {
		c.t.Fatalf("%s failed: %v", command, r["message"])
	}
	b, _ := r["body"].(map[string]any)
	if b == nil {
		b = map[string]any{}
	}
	return b
}

// fails sends a request that must fail and returns its message.
func (c *dapClient) fails(command string, args any) string {
	c.t.Helper()
	r := c.response(c.send(command, args))
	if r["success"] != false {
		c.t.Fatalf("%s succeeded: %v", command, r["body"])
	}
	msg, _ := r["message"].(string)
	return msg
}

// stopped waits for a stopped event and checks its reason and thread.
func (c *dapClient) stopped(reason string, thread int) map[string]any {
	c.t.Helper()
	b := c.event("stopped")
	if b["reason"] != reason || b["threadId"] != float64(thread) {
		c.t.Fatalf("stopped %v, want reason %q thread %d", b, reason, thread)
	}
	return b
}

// top returns the stopped thread's frames as "func line".
func (c *dapClient) frames(thread int) ([]string, []map[string]any) {
	c.t.Helper()
	b := c.do("stackTrace", map[string]any{"threadId": thread})
	var out []string
	var raw []map[string]any
	for _, f := range b["stackFrames"].([]any) {
		fm := f.(map[string]any)
		out = append(out, fmt.Sprintf("%s %v", fm["name"], fm["line"]))
		raw = append(raw, fm)
	}
	return out, raw
}

// vars lists a variables reference as "name = value" (type in brackets).
func (c *dapClient) vars(ref any, extra ...any) map[string]map[string]any {
	c.t.Helper()
	args := map[string]any{"variablesReference": ref}
	for k := 0; k+1 < len(extra); k += 2 {
		args[extra[k].(string)] = extra[k+1]
	}
	b := c.do("variables", args)
	out := map[string]map[string]any{}
	for _, v := range b["variables"].([]any) {
		vm := v.(map[string]any)
		out[vm["name"].(string)] = vm
	}
	return out
}

// scopes returns the frame's scopes by name.
func (c *dapClient) scopes(frameID any) map[string]any {
	c.t.Helper()
	b := c.do("scopes", map[string]any{"frameId": frameID})
	out := map[string]any{}
	for _, s := range b["scopes"].([]any) {
		sm := s.(map[string]any)
		out[sm["name"].(string)] = sm["variablesReference"]
	}
	return out
}

// launch runs initialize and launch and waits for initialized.
func (c *dapClient) launch(args map[string]any) map[string]any {
	c.t.Helper()
	caps := c.do("initialize", map[string]any{"adapterID": "jennifer", "linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path"})
	c.do("launch", args)
	c.event("initialized")
	return caps
}

// output collects the output events' text of a category up to the exited
// event, and returns it with the exit code.
func (c *dapClient) finish() (map[string]string, int) {
	c.t.Helper()
	out := map[string]string{}
	for {
		m := c.next("output or exited", func(m map[string]any) bool {
			return m["type"] == "event" && (m["event"] == "output" || m["event"] == "exited")
		})
		b := m["body"].(map[string]any)
		if m["event"] == "exited" {
			c.event("terminated")
			return out, int(b["exitCode"].(float64))
		}
		out[b["category"].(string)] += b["output"].(string)
	}
}

func (c *dapClient) disconnect() {
	c.t.Helper()
	c.do("disconnect", map[string]any{})
	select {
	case code := <-c.code:
		if code != 0 {
			c.t.Errorf("adapter exit status %d after disconnect", code)
		}
	case <-time.After(dapWait):
		c.t.Fatal("the adapter did not end after disconnect")
	}
}

const dapMain = `use io;

def struct Point {
    x as int,
    y as int
};

func inner(n as int) as int {
    def doubled as int init $n * 2;
    return $doubled + 1;
}

func outer(q as Point) as int {
    def a as int init inner($q.x);
    def b as int init inner($q.y);
    return $a + $b;
}

def p as Point init Point{x: 3, y: 4};
def items as list of int init [10, 20, 30];
def ages as map of string to int init {"ann": 31, "bob": 42};
def total as int init outer($p);
io.printf("total=%d\n", $total);
`

// The main session: a function breakpoint and a line breakpoint, stepping in,
// over and out, the stack, scopes and lazily expanded variables (a reference
// per compound value, the same one for the whole stop), evaluate in a
// selected frame, and the program's output as output events.
func TestDAPSession(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": dapMain})
	main := filepath.Join(dir, "main.j")
	caps := c.launch(map[string]any{"program": main})
	for _, k := range []string{"supportsConfigurationDoneRequest", "supportsFunctionBreakpoints",
		"supportsConditionalBreakpoints", "supportsHitConditionalBreakpoints", "supportsLogPoints",
		"supportsExceptionInfoRequest", "supportsTerminateRequest"} {
		if caps[k] != true {
			t.Errorf("capability %s = %v", k, caps[k])
		}
	}
	if caps["supportsSetVariable"] == true {
		t.Error("setVariable is advertised")
	}
	b := c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main},
		"breakpoints": []any{map[string]any{"line": 22}, map[string]any{"line": 99}, map[string]any{"line": 7}}})
	bps := b["breakpoints"].([]any)
	if v := bps[0].(map[string]any); v["verified"] != true || v["line"] != float64(22) {
		t.Errorf("breakpoint on 22: %v", v)
	}
	if v := bps[1].(map[string]any); v["verified"] != false || !strings.Contains(v["message"].(string), "no statement on or after line 99") {
		t.Errorf("breakpoint on 99: %v", v)
	}
	if v := bps[2].(map[string]any); v["verified"] != true || v["line"] != float64(9) {
		t.Errorf("breakpoint on 7 moves to 9: %v", v)
	}
	b = c.do("setFunctionBreakpoints", map[string]any{"breakpoints": []any{map[string]any{"name": "outer"}, map[string]any{"name": "nosuch"}}})
	fbps := b["breakpoints"].([]any)
	if fbps[0].(map[string]any)["verified"] != true || fbps[1].(map[string]any)["verified"] != false {
		t.Errorf("function breakpoints %v", fbps)
	}
	c.do("setExceptionBreakpoints", map[string]any{"filters": []any{}})
	if th := c.do("threads", nil)["threads"].([]any); len(th) != 1 {
		t.Errorf("threads before the start: %v", th)
	}
	c.do("configurationDone", nil)

	c.stopped("breakpoint", 1)
	if fr, _ := c.frames(1); strings.Join(fr, ",") != "<top level> 22" {
		t.Errorf("frames %v", fr)
	}
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("function breakpoint", 1)
	fr, raw := c.frames(1)
	if strings.Join(fr, ",") != "outer 14,<top level> 22" {
		t.Errorf("frames %v", fr)
	}
	sc := c.scopes(raw[0]["id"])
	locals := c.vars(sc["Locals"])
	q := locals["$q"]
	if q["value"] != "Point{x: 3, y: 4}" || q["type"] != "Point" || q["variablesReference"] == float64(0) {
		t.Fatalf("$q %v", q)
	}
	if again := c.vars(sc["Locals"])["$q"]; again["variablesReference"] != q["variablesReference"] {
		t.Errorf("$q's reference changed within the stop: %v then %v", q["variablesReference"], again["variablesReference"])
	}
	fields := c.vars(q["variablesReference"])
	if fields["x"]["value"] != "3" || fields["y"]["evaluateName"] != "$q.y" {
		t.Errorf("$q's fields %v", fields)
	}
	globals := c.vars(sc["Globals"])
	items := globals["$items"]
	if items["indexedVariables"] != float64(3) {
		t.Errorf("$items %v", items)
	}
	if page := c.vars(items["variablesReference"], "start", 1, "count", 1); len(page) != 1 || page["[1]"]["value"] != "20" || page["[1]"]["evaluateName"] != "$items[1]" {
		t.Errorf("$items[1..2] %v", page)
	}
	if ages := c.vars(globals["$ages"]["variablesReference"]); ages[`"bob"`]["value"] != "42" || ages[`"bob"`]["evaluateName"] != `$ages["bob"]` {
		t.Errorf("$ages %v", ages)
	}
	if g := c.scopes(raw[1]["id"]); g["Locals"] != nil || g["Globals"] == nil {
		t.Errorf("top-level scopes %v", g)
	}
	ev := c.do("evaluate", map[string]any{"expression": "$q.x + $q.y", "frameId": raw[0]["id"], "context": "watch"})
	if ev["result"] != "7" || ev["type"] != "int" {
		t.Errorf("evaluate %v", ev)
	}
	ev = c.do("evaluate", map[string]any{"expression": "$items", "frameId": raw[1]["id"], "context": "repl"})
	if ev["result"] != "[10, 20, 30]" || ev["variablesReference"] == float64(0) {
		t.Errorf("evaluate $items %v", ev)
	}
	if msg := c.fails("evaluate", map[string]any{"expression": "io.printf(\"x\")", "frameId": raw[0]["id"]}); !strings.Contains(msg, "print does not call io.printf()") {
		t.Errorf("evaluate with a side effect: %q", msg)
	}
	if msg := c.fails("stepOut", map[string]any{"threadId": 2}); !strings.Contains(msg, "task 2 is not stopped") {
		t.Errorf("step of another thread: %q", msg)
	}

	c.do("stepIn", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1) // inner's first statement carries the line-7 breakpoint
	if fr, _ := c.frames(1); strings.Join(fr, ",") != "inner 9,outer 14,<top level> 22" {
		t.Errorf("after stepIn %v", fr)
	}
	if msg := c.fails("variables", map[string]any{"variablesReference": q["variablesReference"]}); !strings.Contains(msg, "no variables reference") {
		t.Errorf("a reference of an earlier stop: %q", msg)
	}
	c.do("next", map[string]any{"threadId": 1})
	c.stopped("step", 1)
	if fr, _ := c.frames(1); fr[0] != "inner 10" {
		t.Errorf("after next %v", fr)
	}
	c.do("stepOut", map[string]any{"threadId": 1})
	c.stopped("step", 1)
	if fr, _ := c.frames(1); strings.Join(fr, ",") != "outer 15,<top level> 22" {
		t.Errorf("after stepOut %v", fr)
	}
	c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []any{}})
	c.do("setFunctionBreakpoints", map[string]any{"breakpoints": []any{}})
	c.do("continue", map[string]any{"threadId": 1})
	out, code := c.finish()
	if code != 0 || out["stdout"] != "total=16\n" {
		t.Errorf("exit %d, output %v", code, out)
	}
	c.disconnect()
}

// Conditional breakpoints, hit conditions and logpoints: checked by the
// adapter at each hit; a condition that fails to evaluate, or is not a bool,
// stops and says why; malformed ones are refused when set.
func TestDAPConditionsAndLogpoints(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": `use io;
def sum as int init 0;
for (def i in 0..20) {
    $sum = $sum + $i;
    $sum = $sum + 0;
    $sum = $sum + 0;
}
io.printf("sum=%d\n", $sum);
`})
	main := filepath.Join(dir, "main.j")
	c.launch(map[string]any{"program": main})
	set := func(bps ...map[string]any) []any {
		list := make([]any, len(bps))
		for k := range bps {
			list[k] = bps[k]
		}
		return c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": list})["breakpoints"].([]any)
	}
	got := set(
		map[string]any{"line": 4, "condition": "$i == 3"},
		map[string]any{"line": 5, "logMessage": "i={$i} sum={$sum} {{literal}}", "hitCondition": "% 4"},
		map[string]any{"line": 6, "hitCondition": ">= 9"},
		map[string]any{"line": 4, "condition": "$i +"},
		map[string]any{"line": 4, "hitCondition": "often"},
		map[string]any{"line": 4, "logMessage": "{$i"},
		map[string]any{"line": 4, "condition": "$sum = 1"},
	)
	for k, want := range []string{"", "", "", "condition", "hit condition", "without its '}'", "not a statement"} {
		v := got[k].(map[string]any)
		if (want == "") != (v["verified"] == true) || (want != "" && !strings.Contains(fmt.Sprint(v["message"]), want)) {
			t.Errorf("breakpoint %d: %v, want message containing %q", k, v, want)
		}
	}
	c.do("configurationDone", nil)
	c.stopped("breakpoint", 1)
	ev := c.do("evaluate", map[string]any{"expression": "$i"})
	if ev["result"] != "3" {
		t.Errorf("stopped at $i = %v, want 3", ev["result"])
	}
	// A step onto a breakpoint that does not stop (the logpoint, on its 4th
	// hit here) still ends there.
	c.do("next", map[string]any{"threadId": 1})
	c.stopped("step", 1)
	if fr, _ := c.frames(1); fr[0] != "<top level> 5" {
		t.Errorf("next over a logpoint stopped at %v", fr)
	}
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	if ev := c.do("evaluate", map[string]any{"expression": "$i"}); ev["result"] != "8" {
		t.Errorf("hit condition >= 9 stopped at $i = %v, want 8", ev["result"])
	}
	// A condition that cannot be evaluated, and one that is not a bool:
	// each stops with the error.
	set(map[string]any{"line": 4, "condition": "$nosuch > 1"}, map[string]any{"line": 5, "condition": "$i"})
	c.do("continue", map[string]any{"threadId": 1})
	b := c.stopped("breakpoint", 1)
	if !strings.Contains(fmt.Sprint(b["text"]), `condition "$nosuch > 1" failed`) {
		t.Errorf("failed condition: %v", b)
	}
	c.do("continue", map[string]any{"threadId": 1})
	b = c.stopped("breakpoint", 1)
	if !strings.Contains(fmt.Sprint(b["text"]), "its value is of type int, not bool") {
		t.Errorf("non-bool condition: %v", b)
	}
	set()
	c.do("continue", map[string]any{"threadId": 1})
	out, code := c.finish()
	if code != 0 || out["stdout"] != "sum=190\n" {
		t.Errorf("exit %d, output %v", code, out)
	}
	if out["console"] != "i=3 sum=6 {literal}\ni=7 sum=28 {literal}\n" {
		t.Errorf("logpoint output %q", out["console"])
	}
	if !strings.Contains(out["stderr"], `breakpoint 4: condition "$nosuch > 1" failed`) {
		t.Errorf("condition error not reported as output: %v", out)
	}
	c.disconnect()
}

// Threads: a breakpoint in a spawn body stops the spawned task; threads lists
// it, its stack starts at the spawn body, and the main task, blocked in
// task.wait, shows where it is.
func TestDAPThreadsSpawn(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": `use io;
use task;

func work(id as int) as int {
    def acc as int init $id * 3;
    return $acc;
}

def t as task of int init spawn {
    return work(7);
};
io.printf("work=%d\n", task.wait($t));
`})
	main := filepath.Join(dir, "main.j")
	c.launch(map[string]any{"program": main, "stopOnEntry": true})
	c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []any{map[string]any{"line": 5}}})
	c.do("configurationDone", nil)
	c.stopped("entry", 1)
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 2)
	th := c.do("threads", nil)["threads"].([]any)
	var names []string
	for _, x := range th {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "main,task 2 (spawned at main.j:9)" {
		t.Errorf("threads %v", names)
	}
	if fr, _ := c.frames(2); strings.Join(fr, ",") != "work 5,<spawn> 10" {
		t.Errorf("task 2 frames %v", fr)
	}
	fr, raw := c.frames(1)
	if len(fr) != 1 || !strings.HasPrefix(fr[0], "task 1 (running) 12") {
		t.Errorf("task 1 frames %v", fr)
	}
	if sc := c.do("scopes", map[string]any{"frameId": raw[0]["id"]})["scopes"].([]any); len(sc) != 0 {
		t.Errorf("a running task's frame has scopes %v", sc)
	}
	if ev := c.do("evaluate", map[string]any{"expression": "$id * 2"}); ev["result"] != "14" {
		t.Errorf("evaluate in task 2: %v", ev)
	}
	c.do("continue", map[string]any{"threadId": 2})
	out, code := c.finish()
	if code != 0 || out["stdout"] != "work=21\n" {
		t.Errorf("exit %d, output %v", code, out)
	}
	c.disconnect()
}

const dapThrows = `use io;

func fail(kind as string) {
    throw Error{kind: $kind, message: "failed with " + $kind};
}

try {
    fail("value");
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
try {
    fail("http");
} catch (e) {
    io.printf("caught %s\n", $e.kind);
}
fail("limit");
`

// Exception breakpoints by filter: uncaught stops only where no try catches,
// a kind filter stops at that kind caught or not, the kinds filter takes the
// kinds as its condition; exceptionInfo says whether the error is caught.
func TestDAPExceptions(t *testing.T) {
	cases := []struct {
		name    string
		filters any
		options any
		stops   []string // kind:breakMode per stop
	}{
		{"uncaught", []any{"uncaught"}, nil, []string{"limit:unhandled"}},
		{"value", []any{"value"}, nil, []string{"value:always"}},
		{"all", []any{"all"}, nil, []string{"value:always", "http:always", "limit:unhandled"}},
		{"kinds", []any{}, []any{map[string]any{"filterId": "kinds", "condition": "http, limit"}}, []string{"http:always", "limit:unhandled"}},
		{"none", []any{}, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, dir := startDAP(t, map[string]string{"main.j": dapThrows})
			c.launch(map[string]any{"program": filepath.Join(dir, "main.j")})
			args := map[string]any{"filters": tc.filters}
			if tc.options != nil {
				args["filterOptions"] = tc.options
			}
			c.do("setExceptionBreakpoints", args)
			c.do("configurationDone", nil)
			for _, want := range tc.stops {
				b := c.stopped("exception", 1)
				info := c.do("exceptionInfo", map[string]any{"threadId": 1})
				if got := fmt.Sprintf("%v:%v", info["exceptionId"], info["breakMode"]); got != want {
					t.Errorf("stop %v / %v, want %s", b, info, want)
				}
				if fr, _ := c.frames(1); fr[0] != "fail 4" {
					t.Errorf("stopped at %v, want the throw", fr)
				}
				c.do("continue", map[string]any{"threadId": 1})
			}
			out, code := c.finish()
			if code != 1 || out["stdout"] != "caught value\ncaught http\n" || !strings.Contains(out["stderr"], "failed with limit") {
				t.Errorf("exit %d, output %v", code, out)
			}
			c.disconnect()
		})
	}
	c, dir := startDAP(t, map[string]string{"main.j": dapThrows})
	c.launch(map[string]any{"program": filepath.Join(dir, "main.j")})
	for _, bad := range []map[string]any{
		{"filters": []any{"bogus"}},
		{"filters": []any{"kinds"}},
		{"filters": []any{}, "filterOptions": []any{map[string]any{"filterId": "all", "condition": "x"}}},
		{"filters": "all"},
	} {
		c.fails("setExceptionBreakpoints", bad)
	}
	c.disconnect()
}

// A system module's frames carry a sourceReference, and the source request
// returns the text the interpreter loaded; a function breakpoint names a
// module function as stem.func and is pending until the module loads.
func TestDAPSystemModuleSource(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	sys := filepath.Join(wd, "..", "..", "modules")
	c, dir := startDAP(t, map[string]string{"main.j": `use io;
import "ansi.j";
io.printf("%s\n", ansi.color("hi", "red"));
`})
	// launch's env sets the adapter's environment: t.Setenv restores it.
	t.Setenv("NO_COLOR", "")
	c.launch(map[string]any{"program": filepath.Join(dir, "main.j"), "sysmoddir": sys, "env": map[string]any{"NO_COLOR": "1"}})
	b := c.do("setFunctionBreakpoints", map[string]any{"breakpoints": []any{map[string]any{"name": "ansi.color"}}})
	if v := b["breakpoints"].([]any)[0].(map[string]any); v["verified"] != false || !strings.Contains(fmt.Sprint(v["message"]), "pending") {
		t.Errorf("module breakpoint before the load: %v", v)
	}
	c.do("configurationDone", nil)
	changed := c.event("breakpoint")
	if bp := changed["breakpoint"].(map[string]any); bp["verified"] != true {
		t.Errorf("breakpoint event %v", changed)
	}
	c.stopped("function breakpoint", 1)
	_, raw := c.frames(1)
	src := raw[0]["source"].(map[string]any)
	if raw[0]["name"] != "ansi.color" || src["name"] != "<sys>/ansi.j" || src["sourceReference"] == nil {
		t.Fatalf("module frame %v", raw[0])
	}
	text := c.do("source", map[string]any{"sourceReference": src["sourceReference"], "source": src})["content"]
	want, err := os.ReadFile(filepath.Join(sys, "ansi.j"))
	if err != nil {
		t.Fatal(err)
	}
	if text != string(want) {
		t.Error("source content differs from the module file")
	}
	if msg := c.fails("source", map[string]any{"sourceReference": 99}); !strings.Contains(msg, "no source with reference 99") {
		t.Errorf("unknown source reference: %q", msg)
	}
	c.do("setFunctionBreakpoints", map[string]any{"breakpoints": []any{}})
	c.do("continue", map[string]any{"threadId": 1})
	out, code := c.finish()
	if code != 0 || out["stdout"] != "hi\n" {
		t.Errorf("exit %d, output %v", code, out)
	}
	c.disconnect()
}

// pause stops a running program at its next statement; terminate while a
// task is stopped ends the program (no exited event: it did not finish) and
// disconnect ends the adapter.
func TestDAPPauseTerminate(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": `def n as int init 0;
while (true) { # lint-disable: L105
    $n = $n + 1;
}
`})
	c.launch(map[string]any{"program": filepath.Join(dir, "main.j")})
	if msg := c.fails("pause", map[string]any{"threadId": 1}); !strings.Contains(msg, "not running") {
		t.Errorf("pause before the start: %q", msg)
	}
	c.do("configurationDone", nil)
	c.do("pause", map[string]any{"threadId": 1})
	c.stopped("pause", 1)
	c.do("terminate", map[string]any{})
	c.event("terminated")
	c.disconnect()
}

// Protocol errors: requests out of order, unknown or malformed ones get an
// error response and the session goes on.
func TestDAPRequestErrors(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": "def x as int init 1;\n", "bad.j": "def x as int init ;\n"})
	if msg := c.fails("launch", map[string]any{"program": "main.j"}); !strings.Contains(msg, "before initialize") {
		t.Errorf("launch before initialize: %q", msg)
	}
	c.do("initialize", map[string]any{})
	if msg := c.fails("initialize", map[string]any{}); !strings.Contains(msg, "already") {
		t.Errorf("second initialize: %q", msg)
	}
	for _, x := range []struct {
		cmd  string
		args any
		want string
	}{
		{"setBreakpoints", map[string]any{"source": map[string]any{"path": "main.j"}}, "before launch"},
		{"configurationDone", nil, "before launch"},
		{"attach", map[string]any{}, "attach is not supported"},
		{"setVariable", map[string]any{"variablesReference": 1, "name": "$x", "value": "2"}, "unsupported request"},
		{"evaluate", map[string]any{"expression": "1"}, "none is stopped"},
		{"launch", map[string]any{}, "needs \"program\""},
		{"launch", map[string]any{"program": 5}, "bad arguments for launch"},
		{"launch", map[string]any{"program": filepath.Join(dir, "missing.j")}, "missing.j"},
		{"launch", map[string]any{"program": filepath.Join(dir, "bad.j")}, "bad.j:1:"},
		{"launch", map[string]any{"program": filepath.Join(dir, "main.j"), "args": "x"}, "bad arguments"},
	} {
		if msg := c.fails(x.cmd, x.args); !strings.Contains(msg, x.want) {
			t.Errorf("%s %v: %q, want %q", x.cmd, x.args, msg, x.want)
		}
	}
	c.do("launch", map[string]any{"program": filepath.Join(dir, "main.j")})
	c.event("initialized")
	if msg := c.fails("launch", map[string]any{"program": filepath.Join(dir, "main.j")}); !strings.Contains(msg, "already launched") {
		t.Errorf("second launch: %q", msg)
	}
	c.do("configurationDone", nil)
	_, code := c.finish()
	if code != 0 {
		t.Errorf("exit %d", code)
	}
	c.disconnect()
}

// Malformed framing or JSON ends the session with status 1 and a message on
// the adapter's stderr; it never hangs.
func TestDAPMalformedInput(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		close             bool
	}{
		{"no length", "Content-Type: x\r\n\r\n{}", "without Content-Length", false},
		{"bad length", "Content-Length: ten\r\n\r\n", "not a byte count", false},
		{"huge length", "Content-Length: 999999999\r\n\r\n", "over the", false},
		{"bare LF", "Content-Length: 2\n\n{}", "CR LF", false},
		{"no colon", "Content-Length 2\r\n\r\n{}", "has no ':'", false},
		{"two lengths", "Content-Length: 2\r\nContent-Length: 2\r\n\r\n{}", "two Content-Length", false},
		{"not JSON", "Content-Length: 5\r\n\r\n{nope", "not JSON", false},
		{"not a request", dapFrame(`{"seq":1,"type":"event","event":"x"}`), "not a request", false},
		{"no seq", dapFrame(`{"type":"request","command":"threads"}`), "not a request", false},
		{"short body", "Content-Length: 50\r\n\r\n{}", "inside a message body", true},
		{"short header", "Content-Len", "inside a header", true},
		{"long header", "X: " + strings.Repeat("a", 5000) + "\r\n", "header line longer", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr, cw := io.Pipe()
			cr, sw := io.Pipe()
			go func() { _, _ = io.Copy(io.Discard, cr) }()
			diag := &syncBuf{}
			s := newDAPServer(sw, diag)
			code := make(chan int, 1)
			go func() { code <- s.serve(sr) }()
			go func() {
				_, _ = io.WriteString(cw, tc.input)
				if tc.close {
					cw.Close()
				}
			}()
			select {
			case got := <-code:
				if got != 1 || !strings.Contains(diag.String(), tc.want) {
					t.Errorf("status %d, stderr %q, want 1 and %q", got, diag.String(), tc.want)
				}
			case <-time.After(dapWait):
				t.Fatal("the adapter hung on malformed input")
			}
			cw.Close()
		})
	}
}

// dapFrame frames a message body.
func dapFrame(body string) string {
	return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
}

// The adapter on real stdio, as an editor runs it: the protocol keeps its own
// descriptors, and what the program writes to stdout (through io, and through
// a child process that inherits descriptor 1) and to stderr arrives as output
// events, never in the protocol stream.
func TestDAPStdio(t *testing.T) {
	if os.Getenv("JENNIFER_DAP_STDIO_CHILD") == "1" {
		os.Exit(runDAPStdio())
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	main := filepath.Join(dir, "main.j")
	if err := os.WriteFile(main, []byte(`use io;
use os;
io.printf("from io\n");
def p as os.Process init os.spawn(["sh", "-c", "echo from child"], os.SpawnOptions{stdout: "inherit"});
def r as os.Result init os.wait($p);
io.printf("child %d\n", $r.exitCode);
def x as int init [1][3];
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDAPStdio$")
	cmd.Env = append(os.Environ(), "JENNIFER_DAP_STDIO_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr syncBuf
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := newDAPClient(t, stdin, stdout)
	c.launch(map[string]any{"program": main})
	c.do("configurationDone", nil)
	out, code := c.finish()
	if code != 1 || !strings.Contains(out["stdout"], "from io\n") || !strings.Contains(out["stdout"], "child 0\n") ||
		!strings.Contains(out["stdout"], "from child\n") ||
		!strings.Contains(out["stderr"], "list index 3 out of bounds") {
		t.Errorf("exit %d, output %v", code, out)
	}
	c.do("disconnect", map[string]any{})
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("adapter: %v\n%s", err, stderr.String())
		}
	case <-time.After(dapWait):
		_ = cmd.Process.Kill()
		t.Fatal("the adapter did not exit after disconnect")
	}
}

// --dap takes no other arguments.
func TestDAPArgs(t *testing.T) {
	if _, ok := parseDebugArgs([]string{"--dap", "x.j"}); ok {
		t.Error("--dap with a program was accepted")
	}
	if opts, ok := parseDebugArgs([]string{"--dap"}); !ok || !opts.dap {
		t.Error("--dap refused")
	}
}

const dapLoops = `use io;

func count() as int {
    def total as int init 0;
    for (def k as int init 3; $k > 0; $k = $k - 1) {
        $total = $total + $k;
    }
    return $total;
}

def sum as int init 0;
for (def n as int init 99; $n > 97; $n = $n - 1) {
    $sum = $sum + $n;
}
for (def w in ["a"]) {
    io.printf("%s\n", $w);
}
io.printf("%d %d\n", $sum, count());
`

// A variable a loop or a block declares shows under Locals: at the top level,
// where it is not a global, as well as in a function.
func TestDAPBlockLocals(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": dapLoops})
	main := filepath.Join(dir, "main.j")
	c.launch(map[string]any{"program": main})
	c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main},
		"breakpoints": []any{map[string]any{"line": 6}, map[string]any{"line": 13}, map[string]any{"line": 16}}})
	c.do("configurationDone", nil)

	check := func(want map[string]string, notGlobal []string) {
		t.Helper()
		_, raw := c.frames(1)
		sc := c.scopes(raw[0]["id"])
		if sc["Locals"] == nil {
			t.Fatalf("no Locals scope: %v", sc)
		}
		locals := c.vars(sc["Locals"])
		for name, value := range want {
			if v, ok := locals[name]; !ok || v["value"] != value {
				t.Errorf("Locals %s = %v (all: %v)", name, v, locals)
			}
		}
		globals := c.vars(sc["Globals"])
		for _, name := range notGlobal {
			if _, ok := globals[name]; ok {
				t.Errorf("%s listed under Globals", name)
			}
		}
	}
	c.stopped("breakpoint", 1)
	check(map[string]string{"$n": "99"}, []string{"$n"})
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	check(map[string]string{"$n": "98"}, nil)
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	check(map[string]string{"$w": `"a"`}, []string{"$w"})
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	check(map[string]string{"$k": "3", "$total": "0"}, nil)
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	check(map[string]string{"$k": "2", "$total": "3"}, nil)
	c.do("continue", map[string]any{"threadId": 1})
	c.stopped("breakpoint", 1)
	c.do("continue", map[string]any{"threadId": 1})
	out, code := c.finish()
	if code != 0 || out["stdout"] != "a\n197 6\n" {
		t.Errorf("exit %d, output %q", code, out)
	}
}

// A client that counts lines from 0 sets a breakpoint on the first line.
func TestDAPLinesStartAtZero(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": "def a as int init 1;\ndef b as int init $a + 1;\n"})
	c.do("initialize", map[string]any{"adapterID": "jennifer", "linesStartAt1": false})
	c.do("launch", map[string]any{"program": filepath.Join(dir, "main.j")})
	c.event("initialized")
	bps := c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": filepath.Join(dir, "main.j")},
		"breakpoints": []any{map[string]any{"line": 0}, map[string]any{"line": -1}}})["breakpoints"].([]any)
	if v := bps[0].(map[string]any); v["verified"] != true || v["line"] != float64(0) {
		t.Errorf("breakpoint on line 0: %v", v)
	}
	if v := bps[1].(map[string]any); v["verified"] != false || v["line"] != float64(-1) {
		t.Errorf("breakpoint on line -1: %v", v)
	}
	c.do("configurationDone", nil)
	c.stopped("breakpoint", 1)
	c.disconnect()
}
