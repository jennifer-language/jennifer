// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/interpreter"
	jparser "jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

func readerBuiltin(t *testing.T, name string) runtime.Builtin {
	t.Helper()
	in := interpreter.New()
	Install(in)
	b := in.LookupNamespacedBuiltin("xml", name)
	if b == nil {
		t.Fatalf("no xml.%s", name)
	}
	return b
}

// A reader holds no OS resource: it is a GC-freed object, so there is no
// registry and no cap on readers left open (the registry refused the 4097th).
func TestReaderNoOpenCap(t *testing.T) {
	reader := readerBuiltin(t, "reader")
	next := readerBuiltin(t, "next")
	var open []runtime.Value
	for range 5000 {
		r, err := reader(noCtx, []runtime.Value{sval("<a/>")})
		if err != nil {
			t.Fatalf("reader %d: %v", len(open)+1, err)
		}
		open = append(open, r)
	}
	if _, err := next(noCtx, []runtime.Value{open[4999]}); err != nil {
		t.Error(err)
	}
}

// The reader is an opaque object: a struct shaped like the old {id} handle
// is not a reader, so no program can reach another reader's state.
func TestReaderNotForgeable(t *testing.T) {
	reader := readerBuiltin(t, "reader")
	next := readerBuiltin(t, "next")
	r, err := reader(noCtx, []runtime.Value{sval("<a/>")})
	if err != nil {
		t.Fatal(err)
	}
	if r.Kind != runtime.KindObject {
		t.Fatalf("reader is %s, want an object", r.Kind)
	}
	for id := int64(1); id <= 3; id++ {
		forged := runtime.NamespacedStructVal(LibraryName, "Reader", []runtime.StructField{{Name: "id", Value: runtime.IntVal(id)}})
		if _, err := next(noCtx, []runtime.Value{forged}); err == nil || !strings.Contains(err.Error(), "must be an xml.Reader") {
			t.Errorf("next on a forged {id: %d}: %v", id, err)
		}
	}
	runErr := func(src string) error {
		prog, err := jparser.Parse(src)
		if err != nil {
			return err
		}
		in := interpreter.New()
		in.Out = &bytes.Buffer{}
		Install(in)
		return in.Run(prog)
	}
	if err := runErr("use xml;\ndef r as xml.Reader init xml.Reader{id: 1};\nxml.next($r);\n"); err == nil {
		t.Error("xml.Reader{id: 1} ran")
	}
}

// close is an optional early release: a call after it throws "closed", a
// second close does nothing. Copies share the cursor and its closed state.
func TestReaderCloseRule(t *testing.T) {
	reader := readerBuiltin(t, "reader")
	next := readerBuiltin(t, "next")
	nextElement := readerBuiltin(t, "nextElement")
	closeB := readerBuiltin(t, "close")
	r, _ := reader(noCtx, []runtime.Value{sval("<a><b/></a>")})
	if got := r.Display(); got != "<xml.Reader>" {
		t.Errorf("display %q", got)
	}
	cp := r
	if _, err := next(noCtx, []runtime.Value{cp}); err != nil {
		t.Fatal(err)
	}
	ev, err := next(noCtx, []runtime.Value{r})
	if err != nil || !strings.Contains(ev.Display(), `"b"`) {
		t.Errorf("a copy does not share the cursor: %v %v", ev.Display(), err)
	}
	if !r.Equal(cp) {
		t.Error("a copy is not equal to its reader")
	}
	other, _ := reader(noCtx, []runtime.Value{sval("<a><b/></a>")})
	if r.Equal(other) {
		t.Error("two readers are equal")
	}
	for i := range 2 {
		if _, err := closeB(noCtx, []runtime.Value{r}); err != nil {
			t.Errorf("close %d: %v", i+1, err)
		}
	}
	if got := cp.Display(); got != "<xml.Reader closed>" {
		t.Errorf("display after close %q", got)
	}
	if _, err := next(noCtx, []runtime.Value{cp}); kindOf(err) != "closed" {
		t.Errorf("next after close: %v, want kind closed", err)
	}
	if _, err := nextElement(noCtx, []runtime.Value{r, sval("b")}); kindOf(err) != "closed" {
		t.Errorf("nextElement after close: %v, want kind closed", err)
	}
}

// Concurrent calls on one reader hand out every event exactly once.
func TestReaderConcurrentUse(t *testing.T) {
	reader := readerBuiltin(t, "reader")
	next := readerBuiltin(t, "next")
	const n = 2000
	r, _ := reader(noCtx, []runtime.Value{sval("<r>" + strings.Repeat("<i/>", n) + "</r>")})
	var mu sync.Mutex
	starts := 0
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				ev, err := next(noCtx, []runtime.Value{r})
				if err != nil {
					t.Error(err)
					return
				}
				d := ev.Display()
				if strings.Contains(d, `"eof"`) {
					return
				}
				if strings.Contains(d, `"start"`) {
					mu.Lock()
					starts++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if starts != n+1 {
		t.Errorf("%d start events, want %d", starts, n+1)
	}
}

// readerWith lowers the depth and node caps of a stream ("limit" when
// reached), 0 keeps the default, a value above it or a negative one is
// "runtime", and namespaces are in scope at the root. reader is readerWith
// with zero options.
func TestReaderWith(t *testing.T) {
	readerWith := readerBuiltin(t, "readerWith")
	next := readerBuiltin(t, "next")
	nextElement := readerBuiltin(t, "nextElement")
	drain := func(r runtime.Value) error {
		for {
			ev, err := next(noCtx, []runtime.Value{r})
			if err != nil {
				return err
			}
			if strings.Contains(ev.Display(), `"eof"`) {
				return nil
			}
		}
	}
	doc := sval(`<a><b><c/></b><d x="1" y="2" z="3">t</d></a>`)
	for _, o := range []runtime.Value{xmlOpts(0, 0, runtime.Null()), xmlOpts(3, 4, prefixes())} {
		r, err := readerWith(noCtx, []runtime.Value{doc, o})
		if err != nil {
			t.Fatal(err)
		}
		if err := drain(r); err != nil {
			t.Errorf("options %v: %v", o, err)
		}
	}
	r, _ := readerWith(noCtx, []runtime.Value{doc, xmlOpts(2, 0, runtime.Null())})
	if err := drain(r); dataerr.KindOf(err) != "limit" {
		t.Errorf("depth 2: %v, want kind limit", err)
	}
	r, _ = readerWith(noCtx, []runtime.Value{doc, xmlOpts(0, 3, runtime.Null())})
	if err := drain(r); dataerr.KindOf(err) != "limit" {
		t.Errorf("3 nodes, an element with 3 attributes: %v, want kind limit", err)
	}
	r, _ = readerWith(noCtx, []runtime.Value{doc, xmlOpts(0, 1, runtime.Null())})
	if _, err := nextElement(noCtx, []runtime.Value{r, sval("b")}); dataerr.KindOf(err) != "limit" {
		t.Errorf("1 node, a 2-element sub-tree: %v, want kind limit", err)
	}
	for name, o := range map[string]runtime.Value{
		"depth above the default": xmlOpts(int64(maxDepth)+1, 0, runtime.Null()),
		"nodes above the default": xmlOpts(0, int64(maxDecodedNodes)+1, runtime.Null()),
		"negative depth":          xmlOpts(-1, 0, runtime.Null()),
		"negative nodes":          xmlOpts(0, -1, runtime.Null()),
	} {
		if _, err := readerWith(noCtx, []runtime.Value{doc, o}); err == nil || dataerr.KindOf(err) != "" {
			t.Errorf("%s: %v, want a runtime error", name, err)
		}
	}
	r, err := readerWith(noCtx, []runtime.Value{sval(`<p:a/>`), xmlOpts(0, 0, prefixes("p", "urn:p"))})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := next(noCtx, []runtime.Value{r})
	if err != nil {
		t.Fatal(err)
	}
	var n runtime.Value
	for _, f := range ev.Fields() {
		if f.Name == "node" {
			n = f.Value
		}
	}
	if ns, _ := namespaceFn(noCtx, []runtime.Value{n}); ns.Str() != "urn:p" {
		t.Errorf("namespace %q, want urn:p", ns.Str())
	}
	if _, err := readerBuiltin(t, "reader")(noCtx, []runtime.Value{sval(`<p:a/>`)}); err != nil {
		t.Fatal(err)
	}
}

// kindOf is the Jennifer-level kind of a builtin's error: a data error's,
// or a runtime error's own kind ("closed").
func kindOf(err error) string {
	var re *runtime.RuntimeError
	if errors.As(err, &re) && re.Kind != "" {
		return re.Kind
	}
	return dataerr.KindOf(err)
}
