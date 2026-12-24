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
// A reader is an opaque `xml.Reader` object holding its parser state, freed
// by the garbage collector like any value: it holds no operating-system
// resource, so there is no registry and no cap on live readers. Copies of the
// value share the one cursor. A reader that reaches the end of the document
// or an error drops its input at once; `xml.close` drops it early.
package xmllib

import (
	"fmt"
	"strings"
	"sync"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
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
	seed       *nsScope // bindings in scope at the root (readerWith's namespaces)
	open       []openElement
	phase      int
	pendingEnd bool  // a self-closing tag's end event comes next
	err        error // sticky: a failed stream fails the same way again
}

// newStream checks src as decode does before reading anything (UTF-8 and the
// characters XML allows), so a bad byte late in the document fails at once.
func newStream(src string) (*stream, error) {
	return newStreamIn(src, nil, defaultCaps())
}

// newStreamIn is newStream under caps, with seed's bindings in scope at the
// root.
func newStreamIn(src string, seed *nsScope, caps doctree.DecodeCaps) (*stream, error) {
	s := &stream{d: decoder{s: src, capDepth: caps.Depth, capNodes: caps.Nodes}, seed: seed}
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
	s.d.ns, s.d.marks, s.d.uris = outScope{}, nil, nil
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
	scope := s.seed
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

// ---- the reader object ----

// readerBox is the payload of one xml.Reader. The stream is a cursor that
// next / nextElement advance, so every call holds mu; s is nil once closed.
type readerBox struct {
	mu sync.Mutex
	s  *stream
}

// EqualNative: a reader equals only itself (and its copies).
func (r *readerBox) EqualNative(other runtime.NativeObject) bool {
	o, ok := other.(*readerBox)
	return ok && r == o
}

// DisplayNative renders the reader with its state.
func (r *readerBox) DisplayNative() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.s == nil {
		return "<xml.Reader closed>"
	}
	return "<xml.Reader>"
}

func installReader(in runtime.Registry) {
	// No zero payload: an uninitialised `def r as xml.Reader;` is refused by
	// every call.
	in.RegisterNamespacedObject(LibraryName, "Reader", nil)
	in.RegisterNamespacedStruct(LibraryName, "Event", []types.Field{
		{Name: "kind", Type: types.PrimitiveType(types.TypeString)},
		{Name: "tag", Type: types.PrimitiveType(types.TypeString)},
		{Name: "text", Type: types.PrimitiveType(types.TypeString)},
		{Name: "depth", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "node", Type: valueType()},
	})
	in.RegisterNamespaced(LibraryName, "reader", readerFn)
	in.RegisterNamespaced(LibraryName, "readerWith", readerWithFn)
	in.RegisterNamespaced(LibraryName, "next", nextFn)
	in.RegisterNamespaced(LibraryName, "nextElement", nextElementFn)
	in.RegisterNamespaced(LibraryName, "close", closeFn)
}

// readerSource reads the document argument: a string, or bytes copied once
// (the reader outlives the call, and the caller's bytes may be written in
// place afterwards).
func readerSource(fn string, v runtime.Value) (string, error) {
	switch v.Kind {
	case runtime.KindString:
		return v.Str(), nil
	case runtime.KindBytes:
		return string(v.Bytes()), nil
	}
	return "", fmt.Errorf("%s: argument 1 must be string or bytes, got %s", fn, v.Kind)
}

// readerFn: xml.reader(src) -> xml.Reader over a string or bytes document;
// readerWith with zero options.
func readerFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.reader"
	if len(args) == 2 {
		return readerOpts(fn, args)
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 or 2 arguments (string or bytes, xml.DecodeOptions?), got %d", fn, len(args))
	}
	src, err := readerSource(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	return openReader(fn, src, runtime.Null(), defaultCaps())
}

// readerWithFn: xml.readerWith, the deprecated alias of reader with options.
func readerWithFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	return readerOpts("xml.readerWith", args)
}

// readerOpts: xml.reader(src, xml.DecodeOptions) -> xml.Reader under lower
// depth / node caps than reader's, with the options' namespaces in scope at
// the root, as decode reads them; fn names the call.
func readerOpts(fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (string or bytes, xml.DecodeOptions), got %d", fn, len(args))
	}
	src, err := readerSource(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return runtime.Null(), err
	}
	ns := runtime.Null()
	for _, f := range args[1].Fields() {
		if f.Name == "namespaces" {
			ns = f.Value
		}
	}
	return openReader(fn, src, ns, caps)
}

func openReader(fn, src string, ns runtime.Value, caps doctree.DecodeCaps) (runtime.Value, error) {
	seed, err := seedFrom(fn, ns)
	if err != nil {
		return runtime.Null(), err
	}
	s, err := newStreamIn(src, seed, caps)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	return runtime.NativeObjectVal(LibraryName, "Reader", &readerBox{s: s}), nil
}

// readerArg reads an xml.Reader argument.
func readerArg(fn string, v runtime.Value) (*readerBox, error) {
	if p, ok := v.AsNativeObject(LibraryName, "Reader"); ok {
		if r, ok := p.(*readerBox); ok {
			return r, nil
		}
	}
	return nil, fmt.Errorf("%s: argument 1 must be an xml.Reader, got %s", fn, v.Kind)
}

// errClosed is the error of a call on a closed reader.
func errClosed(fn string) error {
	return runtime.KindedError("closed", fn+": the xml.Reader is closed")
}

var kindNames = [...]string{evStart: "start", evText: "text", evEnd: "end", evEOF: "eof"}

// eventVal builds an xml.Event. Strings are copied out of the input so a kept
// event does not hold the whole document.
func eventVal(kind, tag, text string, depth int, n node) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "Event", []runtime.StructField{
		{Name: "kind", Value: sv(kind)},
		{Name: "tag", Value: own(tag)},
		{Name: "text", Value: own(text)},
		{Name: "depth", Value: runtime.IntVal(int64(depth))},
		{Name: "node", Value: wrap(n)},
	})
}

// nextFn: xml.next(reader) -> the next xml.Event: "start" (tag, depth, node:
// the element with its attributes and no children), "text", "end" (tag,
// depth), then "eof" for every later call.
func nextFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.next"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (xml.Reader), got %d", fn, len(args))
	}
	r, err := readerArg(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	r.mu.Lock()
	if r.s == nil {
		r.mu.Unlock()
		return runtime.Null(), errClosed(fn)
	}
	ev, err := r.s.step()
	r.mu.Unlock()
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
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
func nextElementFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.nextElement"
	if len(args) != 2 && len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 2 or 3 arguments (xml.Reader, name[, ns]), got %d", fn, len(args))
	}
	r, err := readerArg(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	if args[1].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: name must be string, got %s", fn, args[1].Kind)
	}
	steps, err := parsePath(fn, args[1].Str())
	if err != nil {
		return runtime.Null(), err
	}
	if len(steps) != 1 || steps[0].hasIndex || strings.HasPrefix(args[1].Str(), "/") {
		return runtime.Null(), fmt.Errorf("%s: name must be one step (`name`, `*:local` or `*`), got %q", fn, args[1].Str())
	}
	if len(args) == 3 {
		ns, err := prefixMap(fn, args[2])
		if err != nil {
			return runtime.Null(), err
		}
		if err := bindPathPrefixes(fn, steps, ns); err != nil {
			return runtime.Null(), err
		}
	}
	st := steps[0]
	r.mu.Lock()
	if r.s == nil {
		r.mu.Unlock()
		return runtime.Null(), errClosed(fn)
	}
	n, depth, ok, err := r.s.nextElement(st.matches)
	r.mu.Unlock()
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", fn, err)
	}
	if !ok {
		return eventVal("eof", "", "", 0, textNode("")), nil
	}
	return eventVal("element", n.el.name, "", depth, n), nil
}

// closeFn: xml.close(reader) drops the reader's input and state early; the
// garbage collector frees an unclosed reader. Closing it again does nothing,
// so a deferred close and an explicit one can both run; any other call on a
// closed reader throws "closed".
func closeFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	const fn = "xml.close"
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (xml.Reader), got %d", fn, len(args))
	}
	r, err := readerArg(fn, args[0])
	if err != nil {
		return runtime.Null(), err
	}
	r.mu.Lock()
	r.s = nil
	r.mu.Unlock()
	return runtime.Null(), nil
}
