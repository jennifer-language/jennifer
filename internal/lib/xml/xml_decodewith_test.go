// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package xmllib

import (
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

func xmlOpts(depth, nodes int64, ns runtime.Value) runtime.Value {
	fields := []runtime.StructField{
		{Name: "maxDepth", Value: runtime.IntVal(depth)},
		{Name: "maxNodes", Value: runtime.IntVal(nodes)},
	}
	if ns.Kind != runtime.KindNull {
		fields = append(fields, runtime.StructField{Name: "namespaces", Value: ns})
	}
	return runtime.NamespacedStructVal(LibraryName, "DecodeOptions", fields)
}

func prefixes(kv ...string) runtime.Value {
	var es []runtime.MapEntry
	for i := 0; i+1 < len(kv); i += 2 {
		es = append(es, runtime.MapEntry{Key: sval(kv[i]), Value: sval(kv[i+1])})
	}
	st := types.PrimitiveType(types.TypeString)
	return runtime.MapVal(st, st, es)
}

// M29.47: decodeWith lowers the caps (a reached one is "limit"), 0 keeps the
// default, a value above the default or a negative one is "runtime".
func TestDecodeWithCaps(t *testing.T) {
	doc := sval(`<a><b><c/></b><d x="1">t</d></a>`)
	plain, err := decodeFn([]runtime.Value{doc})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []runtime.Value{xmlOpts(0, 0, runtime.Null()), xmlOpts(3, 6, prefixes())} {
		got, err := decodeWithFn([]runtime.Value{doc, o})
		if err != nil || !got.Equal(plain) {
			t.Errorf("options %v: %v, want decode's value", o, err)
		}
	}
	for name, o := range map[string]runtime.Value{
		"depth": xmlOpts(2, 0, runtime.Null()),
		"nodes": xmlOpts(0, 5, runtime.Null()),
	} {
		_, err := decodeWithFn([]runtime.Value{doc, o})
		if k := dataerr.KindOf(err); k != "limit" {
			t.Errorf("%s cap: kind %q, want limit (%v)", name, k, err)
		}
	}
	for name, o := range map[string]runtime.Value{
		"depth above the default": xmlOpts(int64(maxDepth)+1, 0, runtime.Null()),
		"nodes above the default": xmlOpts(0, int64(maxDecodedNodes)+1, runtime.Null()),
		"negative depth":          xmlOpts(-1, 0, runtime.Null()),
		"negative nodes":          xmlOpts(0, -1, runtime.Null()),
	} {
		_, err := decodeWithFn([]runtime.Value{doc, o})
		if err == nil || dataerr.KindOf(err) != "" {
			t.Errorf("%s: %v, want a runtime error", name, err)
		}
	}
}

// DecodeOptions.namespaces puts the bindings in scope at the root.
func TestDecodeWithNamespaces(t *testing.T) {
	frag := sval(`<gpx:wpt lat="1"><gpx:name>a</gpx:name><x:ext/></gpx:wpt>`)
	ns := prefixes("gpx", "urn:gpx", "x", "urn:x", "", "urn:d")
	got, err := decodeWithFn([]runtime.Value{frag, xmlOpts(0, 0, ns)})
	if err != nil {
		t.Fatal(err)
	}
	if got := call(t, namespaceFn, got).Str(); got != "urn:gpx" {
		t.Errorf("gpx:wpt namespace = %q", got)
	}
	if got := call(t, namespaceFn, mustGet(t, got, "x:ext")).Str(); got != "urn:x" {
		t.Errorf("x:ext namespace = %q", got)
	}
	// Without the bindings the prefixes are undeclared.
	if _, err := decodeWithFn([]runtime.Value{frag, xmlOpts(0, 0, runtime.Null())}); dataerr.KindOf(err) != "xml" {
		t.Errorf("no namespaces: %v, want kind xml", err)
	}
	// A bad binding is misuse, as with the positional map.
	if _, err := decodeWithFn([]runtime.Value{frag, xmlOpts(0, 0, prefixes("xmlns", "urn:y"))}); err == nil {
		t.Error("binding the xmlns prefix should be refused")
	}
}

// encodeFnFor adapts encodeFn to a Builtin.
func encodeFnFor(pretty bool) runtime.Builtin {
	return func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, pretty)
	}
}

// A two-argument xml.decode takes xml.DecodeOptions: the namespaces map of
// the removed decode(s, ns) is refused with the options type error.
func TestDecodeNamespacesArgumentRemoved(t *testing.T) {
	frag := sval(`<gpx:wpt/>`)
	_, err := decodeFn([]runtime.Value{frag, prefixes("gpx", "urn:gpx")})
	if err == nil || dataerr.KindOf(err) != "" || !strings.Contains(err.Error(), "xml.decode: argument 2 must be a xml.DecodeOptions, got map") {
		t.Errorf("decode(s, ns): %v, want the options type error", err)
	}
}
