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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/testslow"
)

// lspClient drives a server over a pair of pipes with the protocol's framing,
// as an editor drives `jennifer lsp` over stdio.
type lspClient struct {
	t      *testing.T
	w      *io.PipeWriter
	msgs   chan rpcMessage
	errs   chan error
	exit   chan int
	nextID int
	queue  []rpcMessage // notifications read while waiting for a response
	exited bool
	logw   *strings.Builder
}

// lspTimeout bounds every wait: a hung server fails the test instead of
// blocking it.
var lspTimeout = testslow.Scale(20 * time.Second)

func startLSP(t *testing.T, init map[string]any) *lspClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &lspClient{t: t, w: inW, msgs: make(chan rpcMessage, 64), errs: make(chan error, 1), exit: make(chan int, 1), logw: &strings.Builder{}}
	mods, err := filepath.Abs("../../modules")
	if err != nil {
		t.Fatal(err)
	}
	s := newLSPServer(inR, outW, io.Discard, lintOptions{sysmoddir: mods})
	go func() {
		code := s.serve()
		outW.Close()
		c.exit <- code
	}()
	go func() {
		r := bufio.NewReader(outR)
		for {
			msg, err := readFramed(r)
			if err != nil {
				c.errs <- err
				close(c.msgs)
				return
			}
			c.msgs <- msg
		}
	}()
	t.Cleanup(func() {
		inW.Close()
		if c.exited {
			return
		}
		select {
		case <-c.exit:
		case <-time.After(lspTimeout):
			t.Errorf("the server did not stop at the end of input")
		}
	})
	if init == nil {
		init = map[string]any{"capabilities": map[string]any{}}
	}
	c.request("initialize", init)
	c.notify("initialized", map[string]any{})
	return c
}

// readFramed reads one Content-Length framed message.
func readFramed(r *bufio.Reader) (rpcMessage, error) {
	var msg rpcMessage
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return msg, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		if v, ok := strings.CutPrefix(line, "Content-Length: "); ok {
			length, _ = strconv.Atoi(v)
		}
	}
	if length < 0 {
		return msg, fmt.Errorf("no Content-Length")
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return msg, err
	}
	err := json.Unmarshal(body, &msg)
	return msg, err
}

func (c *lspClient) writeRaw(s string) {
	c.t.Helper()
	if _, err := io.WriteString(c.w, s); err != nil {
		c.t.Fatalf("writing to the server: %v", err)
	}
}

func (c *lspClient) send(msg map[string]any) {
	c.t.Helper()
	msg["jsonrpc"] = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatal(err)
	}
	c.writeRaw(fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(b), b))
}

func (c *lspClient) notify(method string, params any) {
	c.t.Helper()
	c.send(map[string]any{"method": method, "params": params})
}

// next returns the next message from the server.
func (c *lspClient) next() rpcMessage {
	c.t.Helper()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			c.t.Fatalf("the server closed its output: %v", <-c.errs)
		}
		return m
	case <-time.After(lspTimeout):
		c.t.Fatalf("no message from the server within %s", lspTimeout)
	}
	return rpcMessage{}
}

// call sends a request and returns its result or error.
func (c *lspClient) call(method string, params any) (json.RawMessage, *rpcError) {
	c.t.Helper()
	c.nextID++
	id := c.nextID
	c.send(map[string]any{"id": id, "method": method, "params": params})
	for {
		m := c.next()
		if m.ID == nil || m.Method != "" {
			c.queue = append(c.queue, m)
			continue
		}
		if string(*m.ID) != strconv.Itoa(id) {
			c.t.Fatalf("a response for id %s while waiting for %d", *m.ID, id)
		}
		return m.Result, m.Error
	}
}

// request is call that fails the test on an error response.
func (c *lspClient) request(method string, params any) json.RawMessage {
	c.t.Helper()
	res, err := c.call(method, params)
	if err != nil {
		c.t.Fatalf("%s: error %d: %s", method, err.Code, err.Message)
	}
	return res
}

// diagnostics waits for the next diagnostics published for uri.
func (c *lspClient) diagnostics(uri string) []lspDiagnostic {
	c.t.Helper()
	for {
		var m rpcMessage
		if len(c.queue) > 0 {
			m, c.queue = c.queue[0], c.queue[1:]
		} else {
			m = c.next()
		}
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var p struct {
			URI         string          `json:"uri"`
			Diagnostics []lspDiagnostic `json:"diagnostics"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			c.t.Fatal(err)
		}
		if p.URI == uri {
			return p.Diagnostics
		}
	}
}

// open opens a document and returns its first diagnostics.
func (c *lspClient) open(path, text string) (string, []lspDiagnostic) {
	c.t.Helper()
	uri := pathURI(path)
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uri, "languageId": "jennifer", "version": 1, "text": text}})
	return uri, c.diagnostics(uri)
}

// change replaces a document's text and returns its new diagnostics.
func (c *lspClient) change(uri string, version int, text string) []lspDiagnostic {
	c.t.Helper()
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": version},
		"contentChanges": []any{map[string]any{"text": text}}})
	return c.diagnostics(uri)
}

func (c *lspClient) shutdown() int {
	c.t.Helper()
	c.request("shutdown", nil)
	c.notify("exit", nil)
	select {
	case code := <-c.exit:
		c.exited = true
		return code
	case <-time.After(lspTimeout):
		c.t.Fatalf("the server did not exit")
	}
	return -1
}

func pos(line, char int) map[string]any { return map[string]any{"line": line, "character": char} }

func at(uri string, line, char int) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": uri}, "position": pos(line, char)}
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decoding %s: %v", raw, err)
	}
	return v
}

// lspPos finds the protocol position of the n-th (0-based) occurrence of
// needle in text, plus off characters, counting UTF-16 units (or UTF-8 bytes).
func lspPos(t *testing.T, text, needle string, n, off int, utf8 bool) map[string]any {
	t.Helper()
	idx := -1
	from := 0
	for k := 0; k <= n; k++ {
		i := strings.Index(text[from:], needle)
		if i < 0 {
			t.Fatalf("%q not found %d times", needle, n+1)
		}
		idx = from + i
		from = idx + 1
	}
	idx += off
	line := strings.Count(text[:idx], "\n")
	start := strings.LastIndexByte(text[:idx], '\n') + 1
	ix := textIndex{utf8: utf8}
	return pos(line, ix.units(text[start:idx]))
}

// ---- Session and transport ----

// The server answers initialize with every capability it has a handler for,
// in UTF-16 unless the client offers UTF-8; shutdown then exit ends with 0.
func TestLSPInitializeAndShutdown(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := newLSPServer(inR, outW, io.Discard, lintOptions{})
	done := make(chan int, 1)
	go func(w *io.PipeWriter) { done <- s.serve(); w.Close() }(outW)
	r := bufio.NewReader(outR)
	send := func(m string) {
		io.WriteString(inW, fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(m), m))
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"general":{"positionEncodings":["utf-8","utf-16"]}}}}`)
	m, err := readFramed(r)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	json.Unmarshal(m.Result, &res)
	if res.Capabilities["positionEncoding"] != "utf-8" {
		t.Errorf("positionEncoding = %v, want utf-8 when offered", res.Capabilities["positionEncoding"])
	}
	// Every advertised provider has a handler, and every handler is advertised.
	provider := map[string]string{
		"documentFormattingProvider": "textDocument/formatting",
		"documentSymbolProvider":     "textDocument/documentSymbol",
		"semanticTokensProvider":     "textDocument/semanticTokens/full",
		"hoverProvider":              "textDocument/hover",
		"signatureHelpProvider":      "textDocument/signatureHelp",
		"completionProvider":         "textDocument/completion",
		"definitionProvider":         "textDocument/definition",
		"referencesProvider":         "textDocument/references",
		"renameProvider":             "textDocument/rename",
		"codeActionProvider":         "textDocument/codeAction",
	}
	for cap, method := range provider {
		if res.Capabilities[cap] == nil {
			t.Errorf("capability %s not advertised", cap)
		}
		if lspRequests[method] == nil {
			t.Errorf("%s advertised without a handler for %s", cap, method)
		}
	}
	for method := range lspRequests {
		found := method == "shutdown" || method == "textDocument/prepareRename"
		for _, m := range provider {
			found = found || m == method
		}
		if !found {
			t.Errorf("handler %s is not advertised", method)
		}
	}
	send(`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`)
	readFramed(r)
	send(`{"jsonrpc":"2.0","method":"exit"}`)
	if code := <-done; code != 0 {
		t.Errorf("exit after shutdown = %d, want 0", code)
	}
	inW.Close()

	// The default is UTF-16.
	c2 := startLSP(t, nil)
	if c2.shutdown() != 0 {
		t.Errorf("exit after shutdown is not 0")
	}
}

// Protocol errors: a request before initialize, an unknown method, a body
// that is not JSON (the session goes on after each); exit without shutdown
// is 1; a malformed header ends the session.
func TestLSPProtocolErrors(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	s := newLSPServer(inR, outW, io.Discard, lintOptions{})
	done := make(chan int, 1)
	go func(w *io.PipeWriter) { done <- s.serve(); w.Close() }(outW)
	r := bufio.NewReader(outR)
	send := func(m string) {
		io.WriteString(inW, fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(m), m))
	}
	expectErr := func(code int) {
		t.Helper()
		m, err := readFramed(r)
		if err != nil {
			t.Fatal(err)
		}
		if m.Error == nil || m.Error.Code != code {
			t.Fatalf("got %+v, want error %d", m, code)
		}
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"textDocument/hover","params":{}}`)
	expectErr(rpcNotInitialized)
	send(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"capabilities":{}}}`)
	readFramed(r)
	send(`{"jsonrpc":"2.0","id":3,"method":"textDocument/frobnicate","params":{}}`)
	expectErr(rpcMethodNotFound)
	send(`{not json`)
	expectErr(rpcParseError)
	// A batch is valid JSON but not a request: Invalid Request, not a parse
	// error.
	send(`[{"jsonrpc":"2.0","id":5,"method":"shutdown"}]`)
	expectErr(rpcInvalidRequest)
	send(`{"jsonrpc":"2.0","id":"x","method":7}`)
	expectErr(rpcInvalidRequest)
	// A Content-Type without a charset is utf-8; the session goes on.
	m := `{"jsonrpc":"2.0","id":6,"method":"textDocument/frobnicate","params":{}}`
	io.WriteString(inW, fmt.Sprintf("Content-Length: %d\r\nContent-Type: application/vscode-jsonrpc\r\n\r\n%s", len(m), m))
	expectErr(rpcMethodNotFound)
	send(`{"jsonrpc":"2.0","id":4,"method":"textDocument/hover","params":{"textDocument":{"uri":"file:///nowhere.j"},"position":{"line":0,"character":0}}}`)
	expectErr(rpcRequestFailed)
	send(`{"jsonrpc":"2.0","method":"exit"}`)
	if code := <-done; code != 1 {
		t.Errorf("exit without shutdown = %d, want 1", code)
	}
	inW.Close()

	// A header without Content-Length ends the session with 1.
	inR, inW = io.Pipe()
	_, outW = io.Pipe()
	s = newLSPServer(inR, outW, io.Discard, lintOptions{})
	go func() { done <- s.serve() }()
	io.WriteString(inW, "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n{}")
	if code := <-done; code != 1 {
		t.Errorf("a message without Content-Length: exit %d, want 1", code)
	}
	inW.Close()

	// Any charset other than utf-8 ends the session with 1.
	inR, inW = io.Pipe()
	_, outW = io.Pipe()
	s = newLSPServer(inR, outW, io.Discard, lintOptions{})
	go func() { done <- s.serve() }()
	io.WriteString(inW, "Content-Length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=latin1\r\n\r\n{}")
	if code := <-done; code != 1 {
		t.Errorf("charset=latin1: exit %d, want 1", code)
	}
	inW.Close()
}

// ---- Diagnostics ----

// Every parse error of a broken file is published, each where the parser
// puts it; once fixed, lint's findings follow.
func TestLSPDiagnostics(t *testing.T) {
	dir := writeTemp(t, nil)
	c := startLSP(t, nil)
	broken := "use io;\nfunc f() {\n    def x as int init ;\n}\nfunc g() {\n    io.printf(\"%v\", 1 +);\n}\n"
	uri, diags := c.open(filepath.Join(dir, "a.j"), broken)
	if len(diags) != 2 {
		t.Fatalf("got %d diagnostics, want 2: %+v", len(diags), diags)
	}
	if diags[0].Range.Start.Line != 2 || diags[1].Range.Start.Line != 5 || diags[0].Code != "L002" {
		t.Errorf("diagnostics at the wrong places: %+v", diags)
	}
	fixed := "use io;\nfunc f() {\n    def x as int init 1;\n}\nf();\n"
	diags = c.change(uri, 2, fixed)
	if len(diags) != 2 {
		t.Fatalf("got %+v, want L101 (unused x) and L106 (unused io)", diags)
	}
	codes := []string{diags[0].Code, diags[1].Code}
	sort.Strings(codes)
	if codes[0] != "L101" || codes[1] != "L106" {
		t.Errorf("codes = %v", codes)
	}
	for _, d := range diags {
		if d.Code == "L101" && (d.Range.Start != lspPosition{2, 4} || len(d.Tags) != 1) {
			t.Errorf("L101 = %+v", d)
		}
	}
	// A `.jennifer-lint` beside the file is honoured.
	writeTemp2(t, dir, map[string]string{".jennifer-lint": "!L106\n"})
	c.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uri}})
	diags = c.diagnostics(uri)
	if len(diags) != 1 || diags[0].Code != "L101" {
		t.Errorf("with .jennifer-lint: %+v", diags)
	}
	// Closing clears them.
	c.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}})
	if diags := c.diagnostics(uri); len(diags) != 0 {
		t.Errorf("after close: %+v", diags)
	}
}

func writeTemp2(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
