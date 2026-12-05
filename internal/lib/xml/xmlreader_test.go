// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
)

// streamTree reads src through the streaming reader and builds the tree its
// events describe, checking each event's depth on the way.
func streamTree(t *testing.T, src string) (node, error) {
	t.Helper()
	s, err := newStream(src)
	if err != nil {
		return node{}, err
	}
	var stack []*element
	var root node
	for {
		ev, err := s.step()
		if err != nil {
			return node{}, err
		}
		switch ev.kind {
		case evStart:
			e := *ev.el
			stack = append(stack, &e)
			if ev.depth != len(stack) {
				t.Fatalf("%q: start <%s> depth %d, want %d", src, e.name, ev.depth, len(stack))
			}
		case evText:
			if ev.depth != len(stack)+1 {
				t.Fatalf("%q: text depth %d, want %d", src, ev.depth, len(stack)+1)
			}
			top := stack[len(stack)-1]
			top.children = append(top.children, textNode(ev.text))
		case evEnd:
			e := stack[len(stack)-1]
			if ev.depth != len(stack) || ev.text != e.name {
				t.Fatalf("%q: end </%s> depth %d, want </%s> %d", src, ev.text, ev.depth, e.name, len(stack))
			}
			stack = stack[:len(stack)-1]
			n := node{el: newElement(e)}
			if len(stack) == 0 {
				root = n
			} else {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			}
		case evEOF:
			if len(stack) != 0 {
				t.Fatalf("%q: eof with %d open elements", src, len(stack))
			}
			// eof repeats.
			if ev, err := s.step(); err != nil || ev.kind != evEOF {
				t.Fatalf("%q: second step after eof: %v %v", src, ev.kind, err)
			}
			return root, nil
		}
	}
}

// sameTree compares two trees including every element's and attribute's
// namespace (equal compares those only between aware elements).
func sameTree(a, b node) bool {
	if !a.equal(b) {
		return false
	}
	if a.el == nil {
		return true
	}
	if a.el.ns != b.el.ns || a.el.aware != b.el.aware || len(a.el.attrs) != len(b.el.attrs) {
		return false
	}
	for i := range a.el.attrs {
		if a.el.attrs[i] != b.el.attrs[i] {
			return false
		}
	}
	for i := range a.el.children {
		if !sameTree(a.el.children[i], b.el.children[i]) {
			return false
		}
	}
	return true
}

// checkSameAsDecode reads src both ways and fails unless the stream rebuilds
// decode's tree or fails with decode's error.
func checkSameAsDecode(t *testing.T, src string) {
	t.Helper()
	want, werr := decodeXML(src)
	got, gerr := streamTree(t, src)
	switch {
	case werr != nil || gerr != nil:
		if werr == nil || gerr == nil || werr.Error() != gerr.Error() || dataerr.KindOf(werr) != dataerr.KindOf(gerr) {
			t.Errorf("%q:\n decode: %v\n stream: %v", src, werr, gerr)
		}
	case !sameTree(want, got):
		t.Errorf("%q: stream tree differs from decode", src)
	}
}

// corpusFromTests returns every string literal holding '<' in this package's
// test files: the inputs the decode tests feed it, valid and malformed.
func corpusFromTests(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []string
	fset := token.NewFileSet()
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err == nil && strings.Contains(s, "<") && !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
			return true
		})
	}
	return out
}

// Extra inputs: every kind of node and every rule the prolog, content and
// namespace checks apply.
var streamCorpus = []string{
	"<a/>",
	"\xEF\xBB\xBF<?xml version=\"1.0\" encoding=\"UTF-8\" standalone=\"yes\"?>\n<!DOCTYPE a [<!ENTITY x \"]>\"> <!-- ] --> <?pi ]?>]>\n<!--c--><?p x?><a/>\n<!--t-->\n",
	"<a>x<![CDATA[<y>]]>z<!--c-->w<?p?>v</a>",
	"<a>\r\nx\ry</a>",
	"<a b=\"1\r\n2\t3\" c='&lt;&#65;&#x42;'/>",
	"<r xmlns=\"urn:d\" xmlns:p=\"urn:p\"><p:x p:a=\"1\" a=\"2\"><y xmlns=\"\"/></p:x></r>",
	"<r xmlns:a=\"urn:1\" xmlns:b=\"urn:1\"><x a:z=\"1\" b:z=\"2\"/></r>",
	"<r xmlns:a=\"urn:a\" xmlns:b=\"urn:b\" xmlns:c=\"urn:c\" xmlns:d=\"urn:d\" xmlns:e=\"urn:e\" xmlns:f=\"urn:f\" xmlns:g=\"urn:g\" xmlns:h=\"urn:h\" xmlns:i=\"urn:i\"><i:x a:y=\"1\"/></r>",
	"<a><b><c/></b>text<b/></a>",
	"",
	"   ",
	"<a>",
	"<a></b>",
	"<a><b></a>",
	"<a/><b/>",
	"<a/>trailing",
	"<a>&nope;</a>",
	"<a>&#0;</a>",
	"<a>&amp</a>",
	"<a>" + strings.Repeat("&", 1) + strings.Repeat("x", 300) + ";</a>",
	"<a>]]></a>",
	"<a><!-- x -- y --></a>",
	"<a><![CDATA[x</a>",
	"<a><!DOCTYPE a></a>",
	"<!DOCTYPE a><!DOCTYPE a><a/>",
	"<!DOCTYPE><a/>",
	"<!DOCTYPE a [<!ENTITY x \"y\">><a/>",
	"<a/><?xml version=\"1.0\"?>",
	" <?xml version=\"1.0\"?><a/>",
	"<?xml version=\"2.0\"?><a/>",
	"<?xml encoding=\"UTF-8\" version=\"1.0\"?><a/>",
	"<a>\xff</a>",
	"<a>\x01</a>",
	"<a>\uFFFE</a>",
	"<p:a/>",
	"<a p:b=\"1\"/>",
	"<a xmlns:p=\"\"/>",
	"<xmlns:a/>",
	"<a xmlns:xml=\"urn:x\"/>",
	"<a x=\"1\" x=\"2\"/>",
	"<a x=\"1\"y=\"2\"/>",
	"<a x=1/>",
	"<a x=\"<\"/>",
	"<a b:c:d=\"1\"/>",
	"<1a/>",
	"<a></a >",
	"<a></a",
	"<a",
	"<a><b",
	"<a/>",
}

// The stream rebuilds exactly decode's tree, or fails with exactly decode's
// error, on every input of the decode tests and on streamCorpus.
func TestStreamMatchesDecode(t *testing.T) {
	corpus := append(corpusFromTests(t), streamCorpus...)
	if len(corpus) < 150 {
		t.Fatalf("corpus has only %d inputs", len(corpus))
	}
	for _, src := range corpus {
		checkSameAsDecode(t, src)
	}
}

// FuzzStreamMatchesDecode checks the same on arbitrary input.
func FuzzStreamMatchesDecode(f *testing.F) {
	for _, s := range streamCorpus {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		checkSameAsDecode(t, src)
	})
}

// preorder lists the elements of n matching match in document order, not
// descending into a match: what nextElement yields.
func preorder(n node, match func(*element) bool, out *[]node) {
	if n.el == nil {
		return
	}
	if match(n.el) {
		*out = append(*out, n)
		return
	}
	for _, c := range n.el.children {
		preorder(c, match, out)
	}
}

func TestNextElementMatchesDecode(t *testing.T) {
	docs := []string{
		`<gpx xmlns="urn:gpx"><trk><trkseg><trkpt lat="1"><ele>5</ele></trkpt><trkpt lat="2"/></trkseg></trk><wpt lat="3"><trkpt lat="9"/></wpt></gpx>`,
		`<g:gpx xmlns:g="urn:gpx"><g:trk><g:trkpt lat="1"/>x<g:trkpt lat="2"><g:trkpt lat="3"/></g:trkpt></g:trk></g:gpx>`,
		`<a><b/></a>`,
	}
	steps := []string{"trkpt", "g:trkpt", "*:trkpt", "*", "b", "a", "nope"}
	for _, src := range docs {
		root, err := decodeXML(src)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range steps {
			st, err := parsePath("t", name)
			if err != nil {
				t.Fatal(err)
			}
			var want []node
			preorder(root, st[0].matches, &want)
			s, err := newStream(src)
			if err != nil {
				t.Fatal(err)
			}
			var got []node
			for {
				n, _, ok, err := s.nextElement(st[0].matches)
				if err != nil {
					t.Fatalf("%s in %q: %v", name, src, err)
				}
				if !ok {
					break
				}
				got = append(got, n)
			}
			if len(got) != len(want) {
				t.Fatalf("%s in %q: %d elements, want %d", name, src, len(got), len(want))
			}
			for i := range got {
				if !sameTree(got[i], want[i]) {
					t.Errorf("%s in %q: element %d differs", name, src, i)
				}
			}
		}
	}
}

// next and nextElement mix: an element read whole is skipped by next.
func TestNextAndNextElementMix(t *testing.T) {
	s, err := newStream(`<r><a><x/></a><b/>t</r>`)
	if err != nil {
		t.Fatal(err)
	}
	ev, _ := s.step()
	if ev.kind != evStart || ev.el.name != "r" {
		t.Fatalf("first event %v", ev)
	}
	n, depth, ok, err := s.nextElement(func(e *element) bool { return e.name == "a" })
	if err != nil || !ok || n.el.name != "a" || depth != 2 || len(n.el.children) != 1 {
		t.Fatalf("nextElement a: %v %d %v %v", n.el, depth, ok, err)
	}
	var kinds []string
	for {
		ev, err := s.step()
		if err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, kindNames[ev.kind])
		if ev.kind == evEOF {
			break
		}
	}
	if got := strings.Join(kinds, " "); got != "start end text end eof" {
		t.Errorf("events after nextElement: %s", got)
	}
}

// Caps throw kind "limit": nesting depth, a long reference, one element's
// attributes and one nextElement sub-tree over the node budget. The node
// budget is not a cap on the whole stream.
func TestStreamCaps(t *testing.T) {
	drain := func(src string) error {
		s, err := newStream(src)
		if err != nil {
			return err
		}
		for {
			ev, err := s.step()
			if err != nil {
				return err
			}
			if ev.kind == evEOF {
				return nil
			}
		}
	}
	isLimit := func(name string, err error) {
		t.Helper()
		if err == nil || dataerr.KindOf(err) != "limit" {
			t.Errorf("%s: %v, want kind limit", name, err)
		}
		if _, ok := err.(*limits.CapError); !ok {
			t.Errorf("%s: %T, want a plain cap error", name, err)
		}
	}
	isLimit("depth", drain(strings.Repeat("<a>", maxDepth+1)))
	if err := drain(strings.Repeat("<a>", maxDepth) + strings.Repeat("</a>", maxDepth)); err != nil {
		t.Errorf("depth at the cap: %v", err)
	}
	isLimit("reference", drain("<a>&"+strings.Repeat("x", maxReference+10)+";</a>"))

	saved := maxDecodedNodes
	maxDecodedNodes = 20
	defer func() { maxDecodedNodes = saved }()
	var attrs strings.Builder
	for i := range 30 {
		attrs.WriteString(" a" + strconv.Itoa(i) + `="1"`)
	}
	isLimit("attributes", drain("<r"+attrs.String()+"/>"))
	many := "<r>" + strings.Repeat("<p><q/></p>", 1000) + "</r>"
	if err := drain(many); err != nil {
		t.Errorf("stream of many small elements: %v", err)
	}
	s, _ := newStream(many)
	for {
		_, _, ok, err := s.nextElement(func(e *element) bool { return e.name == "p" })
		if err != nil {
			t.Fatalf("nextElement p: %v", err)
		}
		if !ok {
			break
		}
	}
	s, _ = newStream(many)
	_, _, _, err := s.nextElement(func(e *element) bool { return e.name == "r" })
	isLimit("sub-tree", err)
	// A failed stream keeps failing, with its input released.
	if _, err2 := s.step(); err2 != err || s.d.s != "" {
		t.Errorf("after failure: %v, input %d bytes", err2, len(s.d.s))
	}
}

func TestReaderBuiltins(t *testing.T) {
	in := interpreter.New()
	Install(in)
	fn := func(name string) interpreter.Builtin { return in.LookupNamespacedBuiltin("xml", name) }
	str := interpreter.StringVal
	field := func(v interpreter.Value, name string) interpreter.Value {
		for _, f := range v.Fields() {
			if f.Name == name {
				return f.Value
			}
		}
		t.Fatalf("no field %s", name)
		return interpreter.Null()
	}
	src := []byte(`<g:gpx xmlns:g="urn:gpx"><g:trkpt lat="1.5">a &amp; b</g:trkpt></g:gpx>`)
	r, err := fn("reader")(noCtx, []interpreter.Value{interpreter.BytesVal(src)})
	if err != nil {
		t.Fatal(err)
	}
	// The reader took a copy: writing the caller's bytes changes nothing.
	src[1] = 'X'
	var got []string
	for {
		ev, err := fn("next")(noCtx, []interpreter.Value{r})
		if err != nil {
			t.Fatal(err)
		}
		kind := field(ev, "kind").Str()
		line := kind + " " + field(ev, "tag").Str() + " " + field(ev, "text").Str() + " " + strconv.FormatInt(field(ev, "depth").Int(), 10)
		if kind == "start" && field(ev, "tag").Str() == "g:trkpt" {
			n := field(ev, "node")
			lat, err := attrFn(noCtx, []interpreter.Value{n, str("lat")})
			if err != nil {
				t.Fatal(err)
			}
			ns, _ := namespaceFn(noCtx, []interpreter.Value{n})
			line += " lat=" + lat.Str() + " ns=" + ns.Str()
		}
		got = append(got, line)
		if kind == "eof" {
			break
		}
	}
	want := "start g:gpx  1|start g:trkpt  2 lat=1.5 ns=urn:gpx|text  a & b 3|end g:trkpt  2|end g:gpx  1|eof   0"
	if strings.Join(got, "|") != want {
		t.Errorf("events:\n got %s\nwant %s", strings.Join(got, "|"), want)
	}
	if _, err := fn("close")(noCtx, []interpreter.Value{r}); err != nil {
		t.Fatal(err)
	}
	if _, err := fn("close")(noCtx, []interpreter.Value{r}); err != nil {
		t.Errorf("second close: %v", err)
	}
	// Kind "closed" (a KindedError; the Jennifer-level kind is checked by
	// the example program).
	if _, err := fn("next")(noCtx, []interpreter.Value{r}); err == nil || !strings.Contains(err.Error(), "is not open") {
		t.Errorf("next after close: %v", err)
	}

	// nextElement: a local-name step, and a prefix map.
	doc := str(`<g:gpx xmlns:g="urn:gpx"><g:trkpt lat="1"/><g:wpt/><g:trkpt lat="2"/></g:gpx>`)
	for _, args := range [][]interpreter.Value{{str("*:trkpt")}, {str("k:trkpt"), nsMap("k", "urn:gpx")}} {
		r, err := fn("reader")(noCtx, []interpreter.Value{doc})
		if err != nil {
			t.Fatal(err)
		}
		var lats []string
		for {
			ev, err := fn("nextElement")(noCtx, append([]interpreter.Value{r}, args...))
			if err != nil {
				t.Fatal(err)
			}
			if field(ev, "kind").Str() == "eof" {
				break
			}
			if k := field(ev, "kind").Str(); k != "element" {
				t.Fatalf("kind %q", k)
			}
			lat, _ := attrFn(noCtx, []interpreter.Value{field(ev, "node"), str("lat")})
			lats = append(lats, lat.Str())
		}
		if strings.Join(lats, ",") != "1,2" {
			t.Errorf("%v: lats %v", args, lats)
		}
		_, _ = fn("close")(noCtx, []interpreter.Value{r})
	}

	// Argument and input errors.
	r, _ = fn("reader")(noCtx, []interpreter.Value{doc})
	defer func() { _, _ = fn("close")(noCtx, []interpreter.Value{r}) }()
	for _, bad := range []string{"a/b", "a[1]", "/a", ""} {
		if _, err := fn("nextElement")(noCtx, []interpreter.Value{r, str(bad)}); err == nil || dataerr.KindOf(err) != "" {
			t.Errorf("nextElement %q: %v, want a runtime error", bad, err)
		}
	}
	if _, err := fn("reader")(noCtx, []interpreter.Value{interpreter.IntVal(1)}); err == nil {
		t.Error("reader(1): no error")
	}
	if _, err := fn("reader")(noCtx, []interpreter.Value{str("<a>\xff</a>")}); dataerr.KindOf(err) != "xml" {
		t.Errorf("reader on bad UTF-8: %v, want kind xml", err)
	}
	bad, _ := fn("reader")(noCtx, []interpreter.Value{str("<a></b>")})
	defer func() { _, _ = fn("close")(noCtx, []interpreter.Value{bad}) }()
	_, _ = fn("next")(noCtx, []interpreter.Value{bad})
	_, err = fn("next")(noCtx, []interpreter.Value{bad})
	if dataerr.KindOf(err) != "xml" || !strings.HasPrefix(err.Error(), "xml.next: closing tag </b> does not match <a> at line 1") {
		t.Errorf("mismatched: %v", err)
	}
}

// The registry is bounded like fs's open files.
func TestReaderRegistryCap(t *testing.T) {
	in := interpreter.New()
	Install(in)
	readerB := in.LookupNamespacedBuiltin("xml", "reader")
	closeB := in.LookupNamespacedBuiltin("xml", "close")
	var open []interpreter.Value
	defer func() {
		for _, r := range open {
			_, _ = closeB(noCtx, []interpreter.Value{r})
		}
	}()
	readersMu.Lock()
	live := len(readers)
	readersMu.Unlock()
	for range maxOpenReaders - live {
		r, err := readerB(noCtx, []interpreter.Value{interpreter.StringVal("<a/>")})
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, r)
	}
	if _, err := readerB(noCtx, []interpreter.Value{interpreter.StringVal("<a/>")}); dataerr.KindOf(err) != "limit" {
		t.Errorf("reader past the cap: %v, want kind limit", err)
	}
}
