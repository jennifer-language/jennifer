// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !tinygo

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"jennifer-lang.dev/jennifer/internal/lexer"
	"jennifer-lang.dev/jennifer/internal/lint"
)

// stackTrace refuses a negative startFrame; a map, a struct and a scope are
// paged like a list.
func TestDAPPaging(t *testing.T) {
	c, dir := startDAP(t, map[string]string{"main.j": dapMain})
	main := filepath.Join(dir, "main.j")
	c.launch(map[string]any{"program": main})
	c.do("setBreakpoints", map[string]any{"source": map[string]any{"path": main}, "breakpoints": []any{map[string]any{"line": 14}}})
	c.do("configurationDone", nil)
	c.stopped("breakpoint", 1)
	if msg := c.fails("stackTrace", map[string]any{"threadId": 1, "startFrame": -1}); !strings.Contains(msg, "negative") {
		t.Errorf("startFrame -1: %q", msg)
	}
	if msg := c.fails("stackTrace", map[string]any{"threadId": 9, "startFrame": -1}); !strings.Contains(msg, "negative") {
		t.Errorf("startFrame -1 of another task: %q", msg)
	}
	const huge = int(^uint(0) >> 1)
	if b := c.do("stackTrace", map[string]any{"threadId": 1, "startFrame": 1, "levels": huge}); len(b["stackFrames"].([]any)) != 1 {
		t.Errorf("frames from 1 on: %v", b)
	}
	_, raw := c.frames(1)
	sc := c.scopes(raw[0]["id"])
	globals := c.vars(sc["Globals"])
	if page := c.vars(sc["Globals"], "start", 1, "count", 2); len(page) != 2 || page["$items"] == nil || page["$ages"] == nil {
		t.Errorf("globals[1..3] %v", page)
	}
	if page := c.vars(globals["$ages"]["variablesReference"], "start", 1, "count", 1); len(page) != 1 || page[`"bob"`] == nil {
		t.Errorf("$ages[1..2] %v", page)
	}
	if page := c.vars(globals["$p"]["variablesReference"], "start", 0, "count", 1); len(page) != 1 || page["x"] == nil {
		t.Errorf("$p[0..1] %v", page)
	}
	c.disconnect()
}

// A panic in a request handler fails that request and leaves the session up.
func TestDAPPanicFailsTheRequest(t *testing.T) {
	var out, diag bytes.Buffer
	s := newDAPServer(&out, &diag)
	s.initialized, s.started = true, true // and no debugger: pause dereferences it
	if s.handle(&dapRequest{Seq: 7, Command: "pause", Arguments: []byte(`{"threadId": 1}`)}) {
		t.Error("the session ended")
	}
	if !strings.Contains(out.String(), `"success":false`) || !strings.Contains(diag.String(), "internal error in pause") {
		t.Errorf("sent %q, reported %q", out.String(), diag.String())
	}
	out.Reset() // the same on the stopped task's goroutine
	if _, resume := s.stopped(&dapStop{}, &dapRequest{Seq: 8, Command: "exceptionInfo", Arguments: []byte(`{"threadId": 1}`)}); resume {
		t.Error("the task was resumed")
	}
	if !strings.Contains(out.String(), `"success":false`) || !strings.Contains(diag.String(), "internal error in exceptionInfo") {
		t.Errorf("sent %q, reported %q", out.String(), diag.String())
	}
}

// A panic while a document is checked is reported; the server goes on.
func TestLSPPanicInDiagnostics(t *testing.T) {
	var out, logw bytes.Buffer
	s := newLSPServer(strings.NewReader(""), &out, &logw, lintOptions{})
	bad := &lspDoc{uri: "file:///bad.j", path: "/bad.j"}
	bad.setText("use io;\n")
	bad.an = &lspAnalysis{} // no real analysis: a nil parse error
	bad.an.extra = append(bad.an.extra, nil)
	s.docs[bad.uri], s.dirty[bad.uri] = bad, true
	s.publishDirty()
	if !strings.Contains(logw.String(), "internal error checking file:///bad.j") {
		t.Errorf("log %q", logw.String())
	}
}

// A header line longer than the read buffer is refused, not collected.
func TestLSPHeaderLineIsBounded(t *testing.T) {
	s := newLSPServer(strings.NewReader(strings.Repeat("x", 1<<20)), &bytes.Buffer{}, &bytes.Buffer{}, lintOptions{})
	if _, err := s.readMessage(); err == nil || !strings.Contains(err.Error(), "header line longer than") {
		t.Errorf("err = %v", err)
	}
}

// lspRename renames the name at needle and applies the edits to the files.
func lspRename(t *testing.T, c *lspClient, uri, src, needle string, off int, name string) (map[string][]lspTextEdit, *rpcError) {
	t.Helper()
	raw, e := c.call("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": lspPos(t, src, needle, 0, off, false), "newName": name})
	if e != nil {
		return nil, e
	}
	return decode[lspWorkspaceEdit](t, raw).Changes, nil
}

// Renaming a struct or an enum reaches its uses inside interpolation slots,
// nested ones too.
func TestLSPRenameTypeInSlots(t *testing.T) {
	dir := t.TempDir()
	c := startLSP(t, nil)
	src := "use io;\ndef struct Point { x as int };\ndef enum Dir { Up, Down };\ndef p as Point init Point{x: 1};\n" +
		"io.printf(\"{Point{x: 2}.x} {\"{Point{x: 3}.x}\"} {Dir.Up}\\n\");\n"
	uri, _ := c.open(filepath.Join(dir, "a.j"), src)
	for _, tc := range []struct{ needle, old, new string }{{"Point {", "Point", "Pos"}, {"Dir {", "Dir", "Way"}} {
		ch, e := lspRename(t, c, uri, src, tc.needle, 0, tc.new)
		if e != nil {
			t.Fatal(e.Message)
		}
		if got, want := applyEdits(t, src, ch[uri]), strings.ReplaceAll(src, tc.old, tc.new); got != want {
			t.Errorf("rename %s:\n%s", tc.old, got)
		}
	}
}

// A rename in a module reaches its `_test.j` overlay, one in an included file
// the file that includes it and that one's overlay; a use that cannot be read
// refuses it.
func TestLSPRenameReachesTheUnitsAround(t *testing.T) {
	part := "func helper(n as int) as int {\n    return $n;\n}\ndef struct Rec { v as int };\n"
	main := "include \"part.j\";\nexport func pub() as int {\n    def r as Rec init Rec{v: helper(1)};\n    return $r.v;\n}\n"
	over := "use testing;\nfunc testH() {\n    testing.assertEqual(helper(2), Rec{v: 2}.v);\n}\n"
	dir := realPathT(t.TempDir())
	writeTemp2(t, dir, map[string]string{"part.j": part, "m.j": main, "m_test.j": over})
	c := startLSP(t, nil)
	uri, _ := c.open(filepath.Join(dir, "part.j"), part)
	file := func(name string) string { return pathURI(filepath.Join(dir, name)) }

	ch, e := lspRename(t, c, uri, part, "helper", 0, "assist")
	if e != nil {
		t.Fatal(e.Message)
	}
	for name, src := range map[string]string{"part.j": part, "m.j": main, "m_test.j": over} {
		if got, want := applyEdits(t, src, ch[file(name)]), strings.ReplaceAll(src, "helper", "assist"); got != want {
			t.Errorf("rename helper in %s:\n%s", name, got)
		}
	}
	if ch, e = lspRename(t, c, uri, part, "v as int", 0, "w"); e != nil || len(ch[file("m.j")]) != 2 || len(ch[file("m_test.j")]) != 2 {
		t.Errorf("rename field v: %v %+v", e, ch)
	}
	// A local name stays in its file.
	if ch, e = lspRename(t, c, uri, part, "$n", 1, "k"); e != nil || len(ch) != 1 {
		t.Errorf("rename the parameter n: %v %+v", e, ch)
	}
	// Taken in the including file.
	if _, e = lspRename(t, c, uri, part, "helper", 0, "testH"); e == nil || !strings.Contains(e.Message, "m_test.j") {
		t.Errorf("rename to a name of the overlay: %+v", e)
	}
	writeTemp2(t, dir, map[string]string{"m_test.j": over + "func {\n"})
	c.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": uri}})
	if _, e = lspRename(t, c, uri, part, "helper", 0, "assist"); e == nil || !strings.Contains(e.Message, "m_test.j uses this file but has errors") {
		t.Errorf("rename with a broken overlay: %+v", e)
	}
}

// The work for references and semantic tokens grows with the text, not with
// its square: twice the uses allocate about twice as much.
func TestLSPNavigationIsLinear(t *testing.T) {
	alloc := func(n int, what string) uint64 {
		src := "use io;\ndef const X as int init 1;\n" + strings.Repeat("io.printf(\"{X} {X}\\n\");\n", n)
		s := newLSPServer(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}, lintOptions{})
		d := &lspDoc{uri: "file:///a.j", path: "/a.j"}
		d.setText(src)
		s.docs[d.uri] = d
		s.analysis(d).index()
		h := lspRequests[what]
		params := []byte(`{"textDocument":{"uri":"file:///a.j"},"position":{"line":1,"character":10},"context":{"includeDeclaration":true}}`)
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		if _, e := h(s, params); e != nil {
			t.Fatal(e.Message)
		}
		runtime.ReadMemStats(&b)
		return b.TotalAlloc - a.TotalAlloc
	}
	for _, what := range []string{"textDocument/references", "textDocument/semanticTokens/full"} {
		alloc(10, what)
		if small, big := alloc(500, what), alloc(2000, what); big > 8*small {
			t.Errorf("%s: %d bytes for 500 lines, %d for 2000", what, small, big)
		}
	}
}

// `jennifer test` and `jennifer profile` refuse a file, and test a module
// under test, whose requirement header this build does not meet.
func TestRequirementHeaderChecked(t *testing.T) {
	dir := t.TempDir()
	const caps = "# pragma-jennifer-capability: nosuchcap\n"
	writeTemp2(t, dir, map[string]string{
		"a_test.j": caps + "func testA() {}\n",
		"m.j":      caps + "export func f() {}\n",
		"m_test.j": "func testA() {}\n",
		"p.j":      caps + "def x as int init 1;\n",
	})
	if _, code := loadForTest(filepath.Join(dir, "a_test.j")); code != testExitFailure {
		t.Errorf("test of a file with an unknown capability: %d", code)
	}
	if _, code := loadForTest(filepath.Join(dir, "m_test.j")); code != testExitFailure {
		t.Errorf("test of a module with an unknown capability: %d", code)
	}
	out := filepath.Join(dir, "prof")
	if code := runProfile([]string{"--out", out, filepath.Join(dir, "p.j")}); code != 1 {
		t.Errorf("profile: %d", code)
	}
}

// yieldWriter lets another goroutine run in the middle of a line.
type yieldWriter struct{ bytes.Buffer }

func (w *yieldWriter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	runtime.Gosched()
	return n, err
}

// Writers on several goroutines (a spawned task and the prompt) keep their
// lines whole.
func TestCRLFWriterConcurrent(t *testing.T) {
	var raw yieldWriter
	w := &crlfWriter{w: &raw}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				w.Write([]byte("ab\n"))
				w.freshLine()
			}
		})
	}
	wg.Wait()
	if want := strings.Repeat("ab\r\n", 800); raw.String() != want {
		t.Error("the output of concurrent writers is mixed")
	}
}

// An isolated test's output is kept from its start and its end only.
func TestClippedOutput(t *testing.T) {
	var o clippedOutput
	o.Write([]byte("start "))
	if o.Write([]byte("end")); o.String() != "start end" {
		t.Errorf("short output %q", o.String())
	}
	o = clippedOutput{}
	o.Write([]byte("start"))
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	for range 100 {
		o.Write(chunk)
	}
	o.Write([]byte("end"))
	if cap(o.head)+cap(o.tail) > 8*isolatedOutputKeep {
		t.Errorf("%d bytes held", cap(o.head)+cap(o.tail))
	}
	got := o.String()
	left := 5 + 100*len(chunk) + 3 - 2*isolatedOutputKeep
	if !strings.HasPrefix(got, "startx") || !strings.HasSuffix(got, "xend") || !strings.Contains(got, "... "+itoa(left)+" bytes of output left out ...") {
		t.Errorf("clipped output of %d bytes", len(got))
	}
}

// `version -v` writes through the checked stdout, so a failed write shows.
func TestVersionVerboseIsChecked(t *testing.T) {
	var out bytes.Buffer
	old := stdout
	defer func() { stdout = old }()
	stdout = &checkedWriter{w: &out}
	printVersionVerbose()
	if s := out.String(); !strings.HasPrefix(s, "jennifer ") || !strings.Contains(s, "vendor root:") {
		t.Errorf("version -v wrote %q", s)
	}
}

// A save made while the watched app starts counts as a change.
func TestStartWatchedSeesASaveDuringTheStart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.j")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	last, err := startWatched(file, func() error {
		later := time.Now().Add(time.Hour)
		return os.Chtimes(file, later, later)
	})
	if err != nil || last == fileModTime(file) {
		t.Errorf("the save went unseen (err %v)", err)
	}
}

// --help says that --filter narrows the test functions.
func TestTestHelpDescribesFilter(t *testing.T) {
	var out bytes.Buffer
	testUsage(&out)
	if !strings.Contains(out.String(), "--filter=REGEX     of those, run only") {
		t.Errorf("usage:\n%s", out.String())
	}
}

// Control characters of a source line are shown as escapes, and the caret
// still stands under its column.
func TestErrorContextEscapesControls(t *testing.T) {
	var out bytes.Buffer
	printErrorContextTo(&out, "/* \x1b[2J */ x;\r\n", "ctl.j", &lint.PositionError{File: "ctl.j", Line: 1, Col: 12})
	want := "  /* \\u001b[2J */ x;\n  " + strings.Repeat(" ", 16) + "^\n"
	if out.String() != want {
		t.Errorf("got\n%q\nwant\n%q", out.String(), want)
	}
}

// Many findings on one very long line split it once.
func TestClipToWindowSplitsALineOnce(t *testing.T) {
	line := strings.Repeat("ä", 1<<18)
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	for k := range 200 {
		if s, _ := clipToWindow(line, 1000+k); !strings.HasPrefix(s, "...ä") {
			t.Fatal(s)
		}
	}
	runtime.ReadMemStats(&b)
	if got := b.TotalAlloc - a.TotalAlloc; got > 20<<20 {
		t.Errorf("%d bytes allocated for 200 windows of one line", got)
	}
}

// Leading blank lines go; two dots stay two tokens; a result that is not the
// same program is refused on every path, stdout included.
func TestFmtStdoutAndLeadingBlanks(t *testing.T) {
	for src, want := range map[string]string{
		"\n\nuse io;\n":      "use io;\n",
		"\n\n# note\nx();\n": "# note\nx();\n",
	} {
		if got := fmtSource(t, src); got != want {
			t.Errorf("fmt %q = %q", src, got)
		}
	}
	toks, err := lexer.TokenizeWithFile("f($a . . $b);\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := formatTokens(toks); !sameCodeTokens("f($a . . $b);\n", got) {
		t.Errorf("dots: %q", got)
	}
	file := filepath.Join(t.TempDir(), "a.j")
	if err := os.WriteFile(file, []byte("f(1 . 2);\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	old := stdout
	defer func() { stdout = old }()
	stdout = &checkedWriter{w: &out}
	if code := runFmt([]string{file}); code == 0 || out.Len() > 0 {
		t.Errorf("fmt to stdout: exit %d, wrote %q", code, out.String())
	}
}
