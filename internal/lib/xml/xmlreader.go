// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// The streaming reader: `xml.reader(src)` opens a pull parser over a whole
// document held in memory, and `xml.next` / `xml.nextElement` hand it out one
// event (or one element's sub-tree) at a time. It runs the decoder of
// xmldecode.go step by step instead of recursing into a tree: the prolog, the
// start tags, text, CDATA, comments, processing instructions and end tags go
// through the same functions, so a document reads with the same names,
// namespaces, text and errors as `xml.decode`. What it keeps between calls is
// the stack of open elements (name and namespace bindings), so memory is the
// input plus O(depth), not O(document).
//
// A reader is an `xml.Reader{id}` handle into a registry (the `fs.File`
// pattern): the struct is copied by value, the parser state is not. A reader
// that reaches the end of the document or an error drops its input at once;
// `xml.close` removes the entry.
package xmllib

import (
	"fmt"
	"strings"
	"sync"

	"jennifer-lang.dev/jennifer/internal/interpreter"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/parser"
)

// evKind is a stream event's kind.
type evKind uint8

const (
	evStart evKind = iota
	evText
	evEnd
	evEOF
)

// rawEvent is one stream event before it becomes an xml.Event value. el is the
// start tag's element (attributes and namespace bindings, no children yet).
type rawEvent struct {
	kind      evKind
	el        *element
	text      string // text: the character data; end: the element name
	depth     int
	selfClose bool
}

// openElement is an element whose end tag the stream has not reached.
type openElement struct {
	name  string
	scope *nsScope
}

// stream phases.
const (
	stProlog = iota
	stContent
	stDone
)

// stream is a document being read event by event.
type stream struct {
	d          decoder
	open       []openElement
	phase      int
	pendingEnd bool  // a self-closing tag's end event comes next
	err        error // sticky: a failed stream fails the same way again
}

// newStream checks src as decode does before reading anything (UTF-8 and the
// characters XML allows), so a bad byte late in the document fails at once.
func newStream(src string) (*stream, error) {
	s := &stream{d: decoder{s: src, capDepth: maxDepth, capNodes: maxDecodedNodes}}
	if err := s.d.checkRawChars(); err != nil {
		return nil, err
	}
	return s, nil
}

// release drops the input and the open-element stack once the stream can
// produce nothing more.
func (s *stream) release() {
	s.d.s = ""
	s.d.kids, s.d.attrs = nil, nil
	s.open = nil
}

func (s *stream) fail(err error) error {
	s.err = err
	s.release()
	return err
}

// step returns the next event.
func (s *stream) step() (rawEvent, error) {
	if s.err != nil {
		return rawEvent{}, s.err
	}
	ev, err := s.advance()
	if err != nil {
		return rawEvent{}, s.fail(err)
	}
	return ev, nil
}

func (s *stream) advance() (rawEvent, error) {
	d := &s.d
	switch s.phase {
	case stDone:
		return rawEvent{kind: evEOF}, nil
	case stProlog:
		if err := d.parseProlog(); err != nil {
			return rawEvent{}, err
		}
		s.phase = stContent
		return s.startTag()
	}
	if s.pendingEnd {
		s.pendingEnd = false
		return s.popEnd(), nil
	}
	if len(s.open) == 0 {
		// After the root element: only misc may follow (decodeXMLIn).
		if err := d.skipMisc(false); err != nil {
			return rawEvent{}, err
		}
		if !d.eof() {
			return rawEvent{}, d.errf("unexpected content after the root element")
		}
		s.phase = stDone
		s.release()
		return rawEvent{kind: evEOF}, nil
	}
	// Inside an element: parseContent's loop, one event at a time.
	name := s.open[len(s.open)-1].name
	for {
		if d.eof() {
			return rawEvent{}, d.errf("element <%s> is not closed", name)
		}
		if d.peek() != '<' {
			txt, err := d.parseText()
			if err != nil {
				return rawEvent{}, err
			}
			return rawEvent{kind: evText, text: txt, depth: len(s.open) + 1}, nil
		}
		switch {
		case d.startsWith("</"):
			if err := d.parseCloseTag(name); err != nil {
				return rawEvent{}, err
			}
			return s.popEnd(), nil
		case d.startsWith("<!--"):
			if err := d.skipComment(); err != nil {
				return rawEvent{}, err
			}
		case d.startsWith("<![CDATA["):
			txt, err := d.parseCDATA()
			if err != nil {
				return rawEvent{}, err
			}
			return rawEvent{kind: evText, text: txt, depth: len(s.open) + 1}, nil
		case d.startsWith("<?"):
			if err := d.skipPI(false); err != nil {
				return rawEvent{}, err
			}
		case d.startsWith("<!"):
			return rawEvent{}, d.errf("unexpected declaration inside element <%s>", name)
		default:
			return s.startTag()
		}
	}
}

// startTag reads the start tag at d.pos and opens its element. The node
// budget restarts per tag: it bounds one element's attributes here (and one
// sub-tree in nextElement), not the whole stream.
func (s *stream) startTag() (rawEvent, error) {
	var scope *nsScope
	if n := len(s.open); n > 0 {
		scope = s.open[n-1].scope
	}
	s.d.nodes = 0
	e, selfClose, err := s.d.parseStartTag(len(s.open), scope)
	if err != nil {
		return rawEvent{}, err
	}
	s.open = append(s.open, openElement{name: e.name, scope: e.scope})
	s.pendingEnd = selfClose
	return rawEvent{kind: evStart, el: e, depth: len(s.open), selfClose: selfClose}, nil
}

// popEnd closes the innermost open element.
func (s *stream) popEnd() rawEvent {
	n := len(s.open)
	ev := rawEvent{kind: evEnd, text: s.open[n-1].name, depth: n}
	s.open = s.open[:n-1]
	return ev
}

// nextElement skips to the next start tag that match accepts and reads that
// element whole, returning it with its depth; ok is false at the end of the
// document.
func (s *stream) nextElement(match func(*element) bool) (node, int, bool, error) {
	for {
		ev, err := s.step()
		if err != nil {
			return node{}, 0, false, err
		}
		if ev.kind == evEOF {
			return node{}, 0, false, nil
		}
		if ev.kind != evStart || !match(ev.el) {
			continue
		}
		e := ev.el
		if ev.selfClose {
			s.pendingEnd = false
		} else {
			// The element and its attributes are already charged to d.nodes,
			// so the sub-tree is held to decode's node cap.
			kids, err := s.d.parseContent(e.name, ev.depth-1, e.scope)
			if err != nil {
				return node{}, 0, false, s.fail(err)
			}
			e.children = kids
		}
		s.open = s.open[:len(s.open)-1]
		return node{el: newElement(e)}, ev.depth, true, nil
	}
}

// ---- the registry ----

// maxOpenReaders bounds the live reader registry, as fs bounds open files: a
// program that never closes its readers gets a catchable error.
const maxOpenReaders = 4096

type readerState struct {
	mu sync.Mutex
	s  *stream
}

var (
	readersMu sync.Mutex
	readers   = map[int64]*readerState{}
	readerID  int64
)

func installReader(in *interpreter.Interpreter) {
	in.RegisterNamespacedStruct(LibraryName, "Reader", []parser.StructField{
		{Name: "id", Type: parser.PrimitiveType(parser.TypeInt)},
	})
	in.RegisterNamespacedStruct(LibraryName, "Event", []parser.StructField{
		{Name: "kind", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "tag", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "text", Type: parser.PrimitiveType(parser.TypeString)},
		{Name: "depth", Type: parser.PrimitiveType(parser.TypeInt)},
		{Name: "node", Type: valueType()},
	})
	in.RegisterNamespaced(LibraryName, "reader", readerFn)
	in.RegisterNamespaced(LibraryName, "next", nextFn)
	in.RegisterNamespaced(LibraryName, "nextElement", nextElementFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
}

// readerFn: xml.reader(src) -> xml.Reader over a string or bytes document.
func readerFn(_ interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "xml.reader"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (string or bytes), got %d", fn, len(args))
	}
	var src string
	switch args[0].Kind {
	case interpreter.KindString:
		src = args[0].Str()
	case interpreter.KindBytes:
		// One copy: the reader outlives this call, and the caller's bytes
		// may be written in place afterwards.
		src = string(args[0].Bytes())
	default:
		return interpreter.Null(), fmt.Errorf("%s: argument must be string or bytes, got %s", fn, args[0].Kind)
	}
	s, err := newStream(src)
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	readersMu.Lock()
	defer readersMu.Unlock()
	if len(readers) >= maxOpenReaders {
		return interpreter.Null(), limits.Capf("%s: too many open readers (limit %d); each xml.reader needs a matching xml.close", fn, maxOpenReaders)
	}
	readerID++
	readers[readerID] = &readerState{s: s}
	return interpreter.NamespacedStructVal(LibraryName, "Reader", []interpreter.StructField{
		{Name: "id", Value: interpreter.IntVal(readerID)},
	}), nil
}

// readerIDArg reads the id out of an xml.Reader argument.
func readerIDArg(fn string, v interpreter.Value) (int64, error) {
	if v.Kind != interpreter.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Reader" {
		return 0, fmt.Errorf("%s: argument 1 must be an xml.Reader, got %s", fn, v.Kind)
	}
	for _, f := range v.Fields() {
		if f.Name == "id" && f.Value.Kind == interpreter.KindInt {
			return f.Value.Int(), nil
		}
	}
	return 0, fmt.Errorf("%s: xml.Reader has no id", fn)
}

// readerArg resolves an xml.Reader argument to its live state.
func readerArg(fn string, v interpreter.Value) (*readerState, error) {
	id, err := readerIDArg(fn, v)
	if err != nil {
		return nil, err
	}
	readersMu.Lock()
	r, ok := readers[id]
	readersMu.Unlock()
	if !ok {
		return nil, interpreter.KindedError("closed", fmt.Sprintf("%s: xml.Reader id %d is not open (already closed, or never opened)", fn, id))
	}
	return r, nil
}

var kindNames = [...]string{evStart: "start", evText: "text", evEnd: "end", evEOF: "eof"}

// eventVal builds an xml.Event. Strings are copied out of the input so a kept
// event does not hold the whole document.
func eventVal(kind, tag, text string, depth int, n node) interpreter.Value {
	return interpreter.NamespacedStructVal(LibraryName, "Event", []interpreter.StructField{
		{Name: "kind", Value: sv(kind)},
		{Name: "tag", Value: own(tag)},
		{Name: "text", Value: own(text)},
		{Name: "depth", Value: interpreter.IntVal(int64(depth))},
		{Name: "node", Value: wrap(n)},
	})
}

// nextFn: xml.next(reader) -> the next xml.Event: "start" (tag, depth, node:
// the element with its attributes and no children), "text", "end" (tag,
// depth), then "eof" for every later call.
func nextFn(_ interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "xml.next"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (xml.Reader), got %d", fn, len(args))
	}
	r, err := readerArg(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	r.mu.Lock()
	ev, err := r.s.step()
	r.mu.Unlock()
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	switch ev.kind {
	case evStart:
		return eventVal("start", ev.el.name, "", ev.depth, node{el: newElement(ev.el)}), nil
	case evText:
		return eventVal("text", "", ev.text, ev.depth, textNode("")), nil
	case evEnd:
		return eventVal("end", ev.text, "", ev.depth, textNode("")), nil
	}
	return eventVal(kindNames[ev.kind], "", "", 0, textNode("")), nil
}

// nextElementFn: xml.nextElement(reader, name[, ns]) -> an xml.Event of kind
// "element" whose node is the next element matching name (one path step:
// `name`, `*:local` or `*`, by namespace under a prefix map), read whole; or
// kind "eof".
func nextElementFn(_ interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "xml.nextElement"
	if len(args) != 2 && len(args) != 3 {
		return interpreter.Null(), fmt.Errorf("%s expects 2 or 3 arguments (xml.Reader, name[, ns]), got %d", fn, len(args))
	}
	r, err := readerArg(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	if args[1].Kind != interpreter.KindString {
		return interpreter.Null(), fmt.Errorf("%s: name must be string, got %s", fn, args[1].Kind)
	}
	steps, err := parsePath(fn, args[1].Str())
	if err != nil {
		return interpreter.Null(), err
	}
	if len(steps) != 1 || steps[0].hasIndex || strings.HasPrefix(args[1].Str(), "/") {
		return interpreter.Null(), fmt.Errorf("%s: name must be one step (`name`, `*:local` or `*`), got %q", fn, args[1].Str())
	}
	if len(args) == 3 {
		ns, err := prefixMap(fn, args[2])
		if err != nil {
			return interpreter.Null(), err
		}
		if err := bindPathPrefixes(fn, steps, ns); err != nil {
			return interpreter.Null(), err
		}
	}
	st := steps[0]
	r.mu.Lock()
	n, depth, ok, err := r.s.nextElement(st.matches)
	r.mu.Unlock()
	if err != nil {
		return interpreter.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	if !ok {
		return eventVal("eof", "", "", 0, textNode("")), nil
	}
	return eventVal("element", n.el.name, "", depth, n), nil
}

// closeFn: xml.close(reader) releases the reader. Closing it again does
// nothing, so a deferred close and an explicit one can both run.
func closeFn(_ interpreter.BuiltinCtx, args []interpreter.Value) (interpreter.Value, error) {
	const fn = "xml.close"
	if len(args) != 1 {
		return interpreter.Null(), fmt.Errorf("%s expects 1 argument (xml.Reader), got %d", fn, len(args))
	}
	id, err := readerIDArg(fn, args[0])
	if err != nil {
		return interpreter.Null(), err
	}
	readersMu.Lock()
	delete(readers, id)
	readersMu.Unlock()
	return interpreter.Null(), nil
}
