// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"jennifer-lang.dev/jennifer/internal/module"
	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/version"
)

// lsp.go is `jennifer lsp` (M31.22): a Language Server Protocol server over
// stdio. This file holds the transport (JSON-RPC 2.0 with Content-Length
// framing), the request loop, the open documents and position conversion;
// lsp_analysis.go analyses a document with lint's machinery and
// lsp_features.go answers the requests. The server is single-threaded: it
// reads one message, answers it, and publishes the diagnostics of changed
// documents once no further message is waiting.

// lspMaxMessage caps one message's body; a larger Content-Length is refused
// and ends the session (the stream cannot be resynchronised).
const lspMaxMessage = 64 << 20

// JSON-RPC error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
	rpcNotInitialized = -32002
	rpcRequestFailed  = -32803
)

type rpcMessage struct {
	JSONRPC string           `json:"jsonrpc"`
	ID      *json.RawMessage `json:"id,omitempty"`
	Method  string           `json:"method,omitempty"`
	Params  json.RawMessage  `json:"params,omitempty"`
	Result  json.RawMessage  `json:"result,omitempty"`
	Error   *rpcError        `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

// reqFailed is a request the server understood but cannot answer.
func reqFailed(format string, a ...any) *rpcError {
	return &rpcError{Code: rpcRequestFailed, Message: fmt.Sprintf(format, a...)}
}

// lspServer is one session.
type lspServer struct {
	in   *bufio.Reader
	out  io.Writer
	logw io.Writer

	opts        lintOptions // module resolution, as `lint` takes it
	utf8        bool        // positions count UTF-8 bytes instead of UTF-16 units
	initialized bool
	shutdown    bool
	docs        map[string]*lspDoc // by URI
	dirty       map[string]bool    // URIs whose diagnostics are due
}

// printLSPUsage is the lsp line of the development usage text.
func printLSPUsage(w io.Writer) {
	fmt.Fprintln(w, "  jennifer lsp             language server on stdin / stdout, for editors")
}

// runLSP implements `jennifer lsp [--stdio] [--sysmoddir DIR] [-I DIR]...
// [--vendor DIR]`.
func runLSP(args []string) int {
	var rest []string
	for _, a := range args {
		switch a {
		case "--stdio":
		case "-h", "--help":
			lspUsage(stdout)
			return 0
		default:
			rest = append(rest, a)
		}
	}
	opts := lintOptions{}
	if len(rest) > 0 {
		// The module-resolution flags as lint takes them; a positional is
		// refused below.
		parsed, ok := parseLintArgs(append(rest, "-"))
		if !ok || len(parsed.paths) != 1 || parsed.paths[0] != "-" || parsed.hasChecks || parsed.format != "human" {
			lspUsage(os.Stderr)
			return 2
		}
		opts = parsed
		opts.paths = nil
	}
	if err := module.ResolveSysmoddir(opts.sysmoddir, os.Getenv).Validate(os.Stat); err != nil {
		fmt.Fprintf(os.Stderr, "jennifer lsp: %v\n", err)
		return 2
	}
	s := newLSPServer(os.Stdin, os.Stdout, os.Stderr, opts)
	return s.serve()
}

func lspUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: jennifer lsp [--stdio] [--sysmoddir DIR] [-I DIR]... [--vendor DIR]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Speak the Language Server Protocol on stdin / stdout (an editor starts it).")
	fmt.Fprintln(w, "--sysmoddir / -I / --vendor resolve `import`s as `run` does.")
}

func newLSPServer(in io.Reader, out, logw io.Writer, opts lintOptions) *lspServer {
	return &lspServer{
		in:    bufio.NewReaderSize(in, 64<<10),
		out:   out,
		logw:  logw,
		opts:  opts,
		docs:  map[string]*lspDoc{},
		dirty: map[string]bool{},
	}
}

// serve runs the session to `exit` or the end of input. The exit status is 0
// after a `shutdown` request, 1 otherwise (as the protocol asks).
func (s *lspServer) serve() int {
	s.resetCaches()
	defer func() { lintModuleCache, lintIncluderCache, lintFileCache = nil, nil, nil }()
	for {
		body, err := s.readMessage()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				fmt.Fprintf(s.logw, "jennifer lsp: %v\n", err)
			}
			if s.shutdown {
				return 0
			}
			return 1
		}
		if done, code := s.handle(body); done {
			return code
		}
		if s.in.Buffered() == 0 {
			s.publishDirty()
		}
	}
}

// readMessage reads one framed message: header lines up to an empty line, a
// required Content-Length, then the body.
func (s *lspServer) readMessage() ([]byte, error) {
	length := -1
	sawHeader := false
	for {
		raw, err := s.in.ReadSlice('\n')
		line := string(raw)
		if err != nil {
			if err == io.EOF && line == "" && !sawHeader {
				return nil, io.EOF
			}
			if err == bufio.ErrBufferFull {
				return nil, fmt.Errorf("a header line longer than %d bytes", s.in.Size())
			}
			return nil, fmt.Errorf("reading a header: %w", errOr(err, io.ErrUnexpectedEOF))
		}
		if !strings.HasSuffix(line, "\r\n") {
			return nil, fmt.Errorf("a header line not ended by CRLF: %q", line)
		}
		line = strings.TrimSuffix(line, "\r\n")
		if line == "" {
			if !sawHeader {
				return nil, errors.New("an empty header block")
			}
			break
		}
		sawHeader = true
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("a malformed header line: %q", line)
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "content-length":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("a bad Content-Length: %q", value)
			}
			if length >= 0 {
				return nil, errors.New("Content-Length given twice")
			}
			length = n
		case "content-type":
			// The charset defaults to utf-8 (the base protocol); any other
			// is refused.
			if cs := contentCharset(value); cs != "" && cs != "utf-8" && cs != "utf8" {
				return nil, fmt.Errorf("an unsupported Content-Type: %q", value)
			}
		}
	}
	if length < 0 {
		return nil, errors.New("a message without Content-Length")
	}
	if length > lspMaxMessage {
		return nil, fmt.Errorf("a message of %d bytes (the limit is %d)", length, lspMaxMessage)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(s.in, body); err != nil {
		return nil, fmt.Errorf("reading a message body: %w", err)
	}
	return body, nil
}

// contentCharset is the lower-cased charset parameter of a Content-Type
// value, "" when it has none.
func contentCharset(value string) string {
	params := strings.Split(value, ";")
	for _, p := range params[1:] {
		k, v, _ := strings.Cut(p, "=")
		if strings.EqualFold(strings.TrimSpace(k), "charset") {
			return strings.ToLower(strings.Trim(strings.TrimSpace(v), `"`))
		}
	}
	return ""
}

func errOr(err, alt error) error {
	if err == io.EOF {
		return alt
	}
	return err
}

// send writes one framed message.
func (s *lspServer) send(msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		fmt.Fprintf(s.logw, "jennifer lsp: encoding a message: %v\n", err)
		return
	}
	fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n", len(b))
	s.out.Write(b)
}

func (s *lspServer) reply(id *json.RawMessage, result any, rerr *rpcError) {
	msg := map[string]any{"jsonrpc": "2.0", "id": id}
	if rerr != nil {
		msg["error"] = rerr
	} else {
		msg["result"] = result
	}
	s.send(msg)
}

func (s *lspServer) notify(method string, params any) {
	s.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// handle dispatches one message; done reports `exit` with its status.
func (s *lspServer) handle(body []byte) (done bool, code int) {
	var msg rpcMessage
	if err := json.Unmarshal(body, &msg); err != nil {
		if !json.Valid(body) {
			s.reply(nil, nil, &rpcError{Code: rpcParseError, Message: "invalid JSON: " + err.Error()})
			return false, 0
		}
		// JSON, but not a request object: a batch array (LSP has none), a
		// scalar, or a member of the wrong type.
		s.reply(nil, nil, &rpcError{Code: rpcInvalidRequest, Message: "not a request object: " + err.Error()})
		return false, 0
	}
	if msg.JSONRPC != "2.0" {
		if msg.ID != nil {
			s.reply(msg.ID, nil, &rpcError{Code: rpcInvalidRequest, Message: `jsonrpc must be "2.0"`})
		}
		return false, 0
	}
	if msg.Method == "" {
		// A response to a request of ours: the server sends none.
		return false, 0
	}
	if msg.ID == nil {
		return s.notification(msg.Method, msg.Params)
	}
	result, rerr := s.request(msg.Method, msg.Params)
	s.reply(msg.ID, result, rerr)
	return false, 0
}

// request answers one request.
func (s *lspServer) request(method string, params json.RawMessage) (result any, rerr *rpcError) {
	defer func() {
		// A bug in a feature fails that request, not the session.
		if r := recover(); r != nil {
			fmt.Fprintf(s.logw, "jennifer lsp: internal error in %s: %v\n", method, r)
			result, rerr = nil, &rpcError{Code: rpcInternalError, Message: fmt.Sprintf("internal error: %v", r)}
		}
	}()
	if method == "initialize" {
		if s.initialized {
			return nil, &rpcError{Code: rpcInvalidRequest, Message: "initialize sent twice"}
		}
		return s.initialize(params)
	}
	if !s.initialized {
		return nil, &rpcError{Code: rpcNotInitialized, Message: "the server is not initialized"}
	}
	if s.shutdown {
		return nil, &rpcError{Code: rpcInvalidRequest, Message: "the server is shutting down"}
	}
	h, ok := lspRequests[method]
	if !ok {
		return nil, &rpcError{Code: rpcMethodNotFound, Message: "unsupported method " + method}
	}
	return h(s, params)
}

// notification handles one notification; unknown ones are ignored, as the
// protocol asks.
func (s *lspServer) notification(method string, params json.RawMessage) (bool, int) {
	switch method {
	case "exit":
		if s.shutdown {
			return true, 0
		}
		return true, 1
	case "initialized", "$/cancelRequest", "$/setTrace":
		return false, 0
	}
	if !s.initialized {
		return false, 0
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(s.logw, "jennifer lsp: internal error in %s: %v\n", method, r)
		}
	}()
	switch method {
	case "textDocument/didOpen":
		var p struct {
			TextDocument struct {
				URI        string `json:"uri"`
				LanguageID string `json:"languageId"`
				Version    int    `json:"version"`
				Text       string `json:"text"`
			} `json:"textDocument"`
		}
		if s.decode(method, params, &p) {
			s.open(p.TextDocument.URI, p.TextDocument.Version, p.TextDocument.Text)
		}
	case "textDocument/didChange":
		var p struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int    `json:"version"`
			} `json:"textDocument"`
			ContentChanges []struct {
				Range *lspRange `json:"range"`
				Text  string    `json:"text"`
			} `json:"contentChanges"`
		}
		if !s.decode(method, params, &p) {
			break
		}
		d := s.docs[p.TextDocument.URI]
		if d == nil {
			fmt.Fprintf(s.logw, "jennifer lsp: didChange for a document that is not open: %s\n", p.TextDocument.URI)
			break
		}
		for _, c := range p.ContentChanges {
			if c.Range != nil {
				// The server asks for full-document sync; a ranged change
				// is a client error, and applying a guess would desync.
				fmt.Fprintf(s.logw, "jennifer lsp: a ranged change, but the server syncs whole documents; ignoring it\n")
				continue
			}
			d.setText(c.Text)
		}
		d.version = p.TextDocument.Version
		s.dirty[d.uri] = true
	case "textDocument/didSave", "workspace/didChangeWatchedFiles":
		// A saved file can be a module, an include or the includer of any
		// open document: drop what was read from disk and check every
		// document again.
		s.resetCaches()
		for uri, d := range s.docs {
			d.an = nil
			s.dirty[uri] = true
		}
	case "textDocument/didClose":
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
		}
		if s.decode(method, params, &p) {
			delete(s.docs, p.TextDocument.URI)
			delete(s.dirty, p.TextDocument.URI)
			s.notify("textDocument/publishDiagnostics", map[string]any{"uri": p.TextDocument.URI, "diagnostics": []any{}})
		}
	}
	return false, 0
}

// resetCaches starts the caches of what the analysis reads from disk:
// imported modules and a deck's vendor/ (lintModules), the files lint reads
// beside the source (lintReadFile), and the unit that
// includes a file (includerTypes). They are kept until a file is saved.
func (s *lspServer) resetCaches() {
	lintModuleCache = map[string]*parser.Program{}
	lintIncluderCache = map[string][]string{}
	lintFileCache = map[string][]byte{}
}

// decode unmarshals a notification's params, logging a bad one.
func (s *lspServer) decode(method string, params json.RawMessage, v any) bool {
	if err := json.Unmarshal(params, v); err != nil {
		fmt.Fprintf(s.logw, "jennifer lsp: bad params for %s: %v\n", method, err)
		return false
	}
	return true
}

func (s *lspServer) open(uri string, version int, text string) {
	path, err := uriPath(uri)
	if err != nil {
		fmt.Fprintf(s.logw, "jennifer lsp: %v\n", err)
		return
	}
	d := &lspDoc{uri: uri, path: path, version: version}
	d.setText(text)
	s.docs[uri] = d
	s.dirty[uri] = true
}

// publishDirty publishes the diagnostics of every changed document.
func (s *lspServer) publishDirty() {
	for uri := range s.dirty {
		delete(s.dirty, uri)
		d := s.docs[uri]
		if d == nil {
			continue
		}
		s.publish(d)
	}
}

// publish publishes d's diagnostics. A bug in a check leaves that document's
// last ones standing; the session goes on.
func (s *lspServer) publish(d *lspDoc) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(s.logw, "jennifer lsp: internal error checking %s: %v\n", d.uri, r)
		}
	}()
	s.notify("textDocument/publishDiagnostics", map[string]any{
		"uri":         d.uri,
		"version":     d.version,
		"diagnostics": s.diagnostics(d),
	})
}

// initialize negotiates the position encoding and reads the module
// resolution options.
func (s *lspServer) initialize(params json.RawMessage) (any, *rpcError) {
	var p struct {
		Capabilities struct {
			General struct {
				PositionEncodings []string `json:"positionEncodings"`
			} `json:"general"`
		} `json:"capabilities"`
		InitializationOptions *struct {
			Sysmoddir string   `json:"sysmoddir"`
			Include   []string `json:"include"`
			Vendor    string   `json:"vendor"`
		} `json:"initializationOptions"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, &rpcError{Code: rpcInvalidParams, Message: "initialize: " + err.Error()}
		}
	}
	if o := p.InitializationOptions; o != nil {
		if o.Sysmoddir != "" {
			if err := module.ResolveSysmoddir(o.Sysmoddir, os.Getenv).Validate(os.Stat); err != nil {
				return nil, &rpcError{Code: rpcInvalidParams, Message: "initializationOptions.sysmoddir: " + err.Error()}
			}
			s.opts.sysmoddir = o.Sysmoddir
		}
		s.opts.includes = append(s.opts.includes, o.Include...)
		if o.Vendor != "" {
			s.opts.vendor = o.Vendor
		}
	}
	encoding := "utf-16"
	for _, e := range p.Capabilities.General.PositionEncodings {
		if e == "utf-8" {
			encoding = "utf-8"
			s.utf8 = true
			break
		}
	}
	s.initialized = true
	return map[string]any{
		"capabilities": lspCapabilities(encoding),
		"serverInfo":   map[string]any{"name": "jennifer", "version": version.Version},
	}, nil
}

// lspCapabilities lists what the server answers. Every feature named here
// has its handler in lspRequests and its tests in lsp_test.go.
func lspCapabilities(encoding string) map[string]any {
	return map[string]any{
		"positionEncoding": encoding,
		"textDocumentSync": map[string]any{
			"openClose": true,
			"change":    1, // full
			"save":      map[string]any{"includeText": false},
		},
		"documentFormattingProvider": true,
		"documentSymbolProvider":     true,
		"semanticTokensProvider": map[string]any{
			"legend": map[string]any{"tokenTypes": semTokenTypes, "tokenModifiers": semTokenModifiers},
			"full":   true,
		},
		"hoverProvider": true,
		"signatureHelpProvider": map[string]any{
			"triggerCharacters":   []string{"(", ","},
			"retriggerCharacters": []string{","},
		},
		"completionProvider": map[string]any{
			"triggerCharacters": []string{".", "$"},
		},
		"definitionProvider": true,
		"referencesProvider": true,
		"renameProvider":     map[string]any{"prepareProvider": true},
		"codeActionProvider": map[string]any{
			"codeActionKinds": []string{"quickfix", "source.fixAll"},
		},
	}
}

// lspRequests maps each supported request to its handler.
var lspRequests map[string]func(*lspServer, json.RawMessage) (any, *rpcError)

func init() {
	lspRequests = map[string]func(*lspServer, json.RawMessage) (any, *rpcError){
		"shutdown": func(s *lspServer, _ json.RawMessage) (any, *rpcError) {
			s.shutdown = true
			return nil, nil
		},
		"textDocument/formatting":          (*lspServer).formatting,
		"textDocument/documentSymbol":      (*lspServer).documentSymbol,
		"textDocument/semanticTokens/full": (*lspServer).semanticTokens,
		"textDocument/hover":               (*lspServer).hover,
		"textDocument/signatureHelp":       (*lspServer).signatureHelp,
		"textDocument/completion":          (*lspServer).completion,
		"textDocument/definition":          (*lspServer).definition,
		"textDocument/references":          (*lspServer).references,
		"textDocument/prepareRename":       (*lspServer).prepareRename,
		"textDocument/rename":              (*lspServer).rename,
		"textDocument/codeAction":          (*lspServer).codeAction,
	}
}

// ---- Documents and positions ----

// lspDoc is one open document.
type lspDoc struct {
	uri, path string
	version   int
	text      string
	lines     []int // byte offset of each line's start (after a BOM on line 1)
	marks     lineMarks
	an        *lspAnalysis
}

func (d *lspDoc) setText(text string) {
	d.text = text
	d.lines, d.marks = lineStarts(text), lineMarks{}
	d.an = nil
}

// lineStarts indexes text's lines. A line ends at LF (CRLF counts as its LF);
// a leading BOM is not part of line 1, as the lexer drops it.
func lineStarts(text string) []int {
	lines := []int{0}
	if strings.HasPrefix(text, "\uFEFF") {
		lines[0] = len("\uFEFF")
	}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, i+1)
		}
	}
	return lines
}

// lspPosition is a protocol position: a 0-based line and a character offset
// in the negotiated unit.
type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

type lspLocation struct {
	URI   string   `json:"uri"`
	Range lspRange `json:"range"`
}

// textIndex converts between the parser's positions (1-based line, 1-based
// column in runes) and protocol positions for one text.
type textIndex struct {
	text  string
	lines []int
	marks lineMarks // nil: every conversion walks its line from the start
	utf8  bool
}

// lineMarks holds, per line number, the marks of a long line, made on first
// use: a conversion walks on from the nearest one, so converting every token
// of a line costs one walk over it.
type lineMarks map[int][]lineMark

// lineMark is a position inside a line, counted from its start: in bytes,
// runes and UTF-16 units.
type lineMark struct{ off, runes, units int }

// markEvery is the distance between marks in bytes; a line under four times
// that is walked whole.
const markEvery = 256

// markBefore is the last mark of line ln for which before holds, or the
// line's start. before must hold for a prefix of the marks.
func (ix textIndex) markBefore(ln int, text string, before func(lineMark) bool) lineMark {
	if ix.marks == nil || len(text) < 4*markEvery {
		return lineMark{}
	}
	marks, ok := ix.marks[ln]
	if !ok {
		marks = append(marks, lineMark{})
		runes, units, next := 0, 0, markEvery
		for i, r := range text {
			if i >= next {
				marks, next = append(marks, lineMark{i, runes, units}), i+markEvery
			}
			runes++
			units += utf16.RuneLen(r)
		}
		ix.marks[ln] = marks
	}
	k := sort.Search(len(marks), func(i int) bool { return !before(marks[i]) })
	if k == 0 {
		return lineMark{}
	}
	return marks[k-1]
}

func (s *lspServer) index(d *lspDoc) textIndex {
	return textIndex{text: d.text, lines: d.lines, marks: d.marks, utf8: s.utf8}
}

// lineText is line ln's text (1-based), without its line ending.
func (ix textIndex) lineText(ln int) string {
	if ln < 1 || ln > len(ix.lines) {
		return ""
	}
	start := ix.lines[ln-1]
	end := len(ix.text)
	if ln < len(ix.lines) {
		end = ix.lines[ln] - 1
	}
	if end < start {
		end = start
	}
	line := ix.text[start:end]
	return strings.TrimSuffix(line, "\r")
}

// toLSP converts a parser position. A column past the line's end is clamped.
func (ix textIndex) toLSP(line, col int) lspPosition {
	if line < 1 {
		return lspPosition{}
	}
	if line > len(ix.lines) {
		last := len(ix.lines)
		return lspPosition{Line: last - 1, Character: ix.units(ix.lineText(last))}
	}
	text := ix.lineText(line)
	m := ix.markBefore(line, text, func(m lineMark) bool { return m.runes < col })
	end := m.off + runeOffset(text[m.off:], col-1-m.runes)
	if ix.utf8 {
		return lspPosition{Line: line - 1, Character: end}
	}
	return lspPosition{Line: line - 1, Character: m.units + ix.units(text[m.off:end])}
}

// runeOffset is the byte offset of s's n-th rune, or len(s) when it has no
// such rune.
func runeOffset(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

// units counts s in the negotiated unit.
func (ix textIndex) units(s string) int {
	if ix.utf8 {
		return len(s)
	}
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// fromLSP converts a protocol position to a parser position (1-based line,
// rune column). A character past the line's end is clamped to it; one inside
// a character (between UTF-16 surrogates, or inside a UTF-8 sequence)
// counts as that character's start.
func (ix textIndex) fromLSP(p lspPosition) (line, col int) {
	if p.Line < 0 {
		return 1, 1
	}
	if p.Line >= len(ix.lines) {
		last := len(ix.lines)
		return last, utf8.RuneCountInString(ix.lineText(last)) + 1
	}
	text := ix.lineText(p.Line + 1)
	m := ix.markBefore(p.Line+1, text, func(m lineMark) bool {
		if ix.utf8 {
			return m.off <= p.Character
		}
		return m.units <= p.Character
	})
	units, col := m.units, m.runes+1
	if ix.utf8 {
		units = m.off
	}
	for _, r := range text[m.off:] {
		w := utf16.RuneLen(r)
		if ix.utf8 {
			w = utf8.RuneLen(r)
		}
		if units+w > p.Character {
			break
		}
		units += w
		col++
	}
	return p.Line + 1, col
}

// offset is the byte offset of a parser position in the text.
func (ix textIndex) offset(line, col int) int {
	if line < 1 {
		return 0
	}
	if line > len(ix.lines) {
		return len(ix.text)
	}
	text := ix.lineText(line)
	m := ix.markBefore(line, text, func(m lineMark) bool { return m.runes < col })
	return ix.lines[line-1] + m.off + runeOffset(text[m.off:], col-1-m.runes)
}

// posAt is the parser position of a byte offset.
func (ix textIndex) posAt(off int) (line, col int) {
	lo, hi := 0, len(ix.lines)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if ix.lines[mid] <= off {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	start := ix.lines[lo]
	if off < start {
		off = start
	}
	m := ix.markBefore(lo+1, ix.lineText(lo+1), func(m lineMark) bool { return m.off <= off-start })
	return lo + 1, m.runes + utf8.RuneCountInString(ix.text[start+m.off:off]) + 1
}

// rangeOf converts a parser range [start, end).
func (ix textIndex) rangeOf(sl, sc, el, ec int) lspRange {
	return lspRange{Start: ix.toLSP(sl, sc), End: ix.toLSP(el, ec)}
}

// nodeRange is a node's protocol range.
func (ix textIndex) nodeRange(n parser.Node) lspRange {
	sl, sc := n.Start()
	el, ec := n.End()
	return ix.rangeOf(sl, sc, el, ec)
}

// ---- URIs ----

// uriPath turns a file URI into a clean absolute path.
func uriPath(uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", fmt.Errorf("a bad document URI %q: %v", uri, err)
	}
	if u.Scheme != "file" {
		return "", fmt.Errorf("the server reads file: URIs only, got %q", uri)
	}
	p := u.Path
	if p == "" {
		return "", fmt.Errorf("a file URI without a path: %q", uri)
	}
	return filepath.Clean(filepath.FromSlash(p)), nil
}

// pathURI turns an absolute path into a file URI.
func pathURI(path string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	return u.String()
}

// docParams is the common `textDocument` + `position` shape.
type docParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position lspPosition `json:"position"`
}

// docFor returns the open document a request names.
func (s *lspServer) docFor(params json.RawMessage, into any) (*lspDoc, *rpcError) {
	if err := json.Unmarshal(params, into); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
	}
	var p struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: err.Error()}
	}
	d := s.docs[p.TextDocument.URI]
	if d == nil {
		return nil, reqFailed("the document is not open: %s", p.TextDocument.URI)
	}
	return d, nil
}
