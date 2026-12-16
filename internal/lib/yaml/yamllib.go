// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package yamllib implements the `yaml` system library: YAML 1.2 decode / encode
// onto the same opaque, library-owned Value that `json` and `toml` use.
// `yaml.decode(text)` returns a `yaml.Value` (a KindObject holding the shared
// compact document tree, internal/lib/doctree); the read accessors (`typeOf` /
// `get` / `has` / `keys` / `length` / `as*` / `isNull`, addressed by JSON
// Pointer) and the non-mutating write surface (`map` / `list` / `set` /
// `insert` / `append` / `remove` / `move`) are doctree's, the same as `json`'s
// and `toml`'s, so the config libraries read the same. `yaml.decodeAll`
// handles a multi-document stream. YAML's timestamp scalar is surfaced through
// `yaml.asDatetime` (a `time.Time`), the way `toml` surfaces its date-times.
//
// Unlike `json` / `toml` / `xml`, the parse is delegated to gopkg.in/yaml.v3:
// full YAML (anchors / aliases, flow and block styles, implicit typing,
// multi-document streams) is impractical to hand-roll and has no Go stdlib
// equivalent. The dependency is verified TinyGo-clean, so the library builds on
// both binaries (`jennifer` and `jennifer-tiny`).
package yamllib

import (
	"fmt"
	stdtime "time"

	"gopkg.in/yaml.v3"

	"jennifer-lang.dev/jennifer/internal/lib/doctree"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the namespace prefix (`yaml.decode`, `yaml.get`, ...).
const LibraryName = "yaml"

// node is a yaml.Value tree node.
type node = doctree.Node

// lib is the yaml library's handle on the shared surface: YAML has null, and
// a stored time.Time becomes a timestamp.
var lib = &doctree.Lib{Name: LibraryName, HasNull: true, Display: display, TimeNode: timeNode, AsTime: asTime}

// display renders a yaml.Value in flow style, for `%v` and the REPL.
func display(n node) (string, error) {
	s, err := encodeNode(n, true)
	if err != nil {
		return "", err
	}
	// yaml.Marshal always terminates with a newline; trim it for a tidy
	// single-line REPL echo / %v rendering.
	for len(s) > 0 && s[len(s)-1] == '\n' {
		s = s[:len(s)-1]
	}
	return s, nil
}

// timeNode stores a time.Time as a timestamp.
func timeNode(v runtime.Value) (node, bool, error) {
	text, ok, err := doctree.TimeRFC3339(v)
	if !ok || err != nil {
		return node{}, ok, err
	}
	return doctree.Datetime(text, 0), true, nil
}

// asTime reparses a timestamp's verbatim text through yaml.v3 (the same
// resolver that tagged it), so every YAML timestamp spelling is accepted.
func asTime(n node) (stdtime.Time, error) {
	var t stdtime.Time
	// Route through the same depth guard as decode. The text is a timestamp
	// scalar (no nesting), so this never rejects a real value; it just keeps
	// every yaml.Unmarshal call behind the guard.
	if err := guardDepth(n.Str()); err != nil {
		return t, err
	}
	err := yaml.Unmarshal([]byte(n.Str()), &t)
	return t, err
}

// Install registers the yaml library on in.
func Install(in runtime.Registry) {
	// The yaml.Value type, its accessors (with isNull, isDatetime /
	// asDatetime) and its write surface (internal/lib/doctree).
	lib.Install(in)

	in.RegisterNamespaced(LibraryName, "decode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) == 2 {
			return decodeOpts("yaml.decode", args)
		}
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("yaml.decode expects 1 or 2 arguments (text, yaml.DecodeOptions?), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("yaml.decode: argument must be string, got %s", args[0].Kind)
		}
		tree, err := decodeYaml(args[0].Str())
		if err != nil {
			return runtime.Null(), err
		}
		return lib.Wrap(tree), nil
	})

	// Options of decode (and its deprecated alias decodeWith): caps, each at most yaml.decode's and 0 for that default.
	in.RegisterNamespacedStruct(LibraryName, "DecodeOptions", doctree.DecodeOptionFields())
	in.RegisterNamespaced(LibraryName, "decodeWith", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return decodeWithFn(args)
	})
	in.RegisterNamespacedOwned(LibraryName, "asBytes", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return asBytesFn(args)
	})

	in.RegisterNamespacedOwned(LibraryName, "decodeAll", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		if len(args) != 1 {
			return runtime.Null(), fmt.Errorf("yaml.decodeAll expects 1 argument (text), got %d", len(args))
		}
		if args[0].Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("yaml.decodeAll: argument must be string, got %s", args[0].Kind)
		}
		docs, err := decodeAllYaml(args[0].Str())
		if err != nil {
			return runtime.Null(), err
		}
		out := make([]runtime.Value, len(docs))
		for i, d := range docs {
			out[i] = lib.Wrap(d)
		}
		return runtime.ListVal(lib.ValueType(), out), nil
	})

	in.RegisterNamespaced(LibraryName, "encode", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, true)
	})
	in.RegisterNamespaced(LibraryName, "encodePretty", func(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
		return encodeFn(args, false)
	})
}

// encodeFn renders args[0] to YAML text (flow = compact vs block = pretty).
func encodeFn(args []runtime.Value, flow bool) (runtime.Value, error) {
	verb := "yaml.encode"
	if !flow {
		verb = "yaml.encodePretty"
	}
	if len(args) != 1 {
		return runtime.Null(), fmt.Errorf("%s expects 1 argument (value), got %d", verb, len(args))
	}
	s, err := encodeYaml(args[0], flow)
	if err != nil {
		return runtime.Null(), fmt.Errorf("%s: %w", verb, err)
	}
	return runtime.StringVal(s), nil
}

// asBytesFn implements `yaml.asBytes(v[, ptr]) -> bytes`: the payload of a
// `!!binary` node (a bytes node; yaml.encode writes one for a `bytes` value).
func asBytesFn(args []runtime.Value) (runtime.Value, error) {
	const fn = "yaml.asBytes"
	n, err := lib.NodeAt(fn, args)
	if err != nil {
		return runtime.Null(), err
	}
	if n.Kind() != doctree.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: node is a %s, not bytes (a !!binary node)", fn, lib.NodeType(n))
	}
	return runtime.BytesVal([]byte(n.Str())), nil
}

// decodeWithFn implements `yaml.decodeWith`, the deprecated alias of
// decode with options.
func decodeWithFn(args []runtime.Value) (runtime.Value, error) {
	return decodeOpts("yaml.decodeWith", args)
}

// decodeOpts implements `yaml.decode(text, yaml.DecodeOptions)` (fn names
// the call): decode under lower caps than yaml.decode's.
func decodeOpts(fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("%s expects 2 arguments (string, yaml.DecodeOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: argument 1 must be string, got %s", fn, args[0].Kind)
	}
	caps, err := doctree.ReadDecodeOptions(fn, LibraryName, args[1], defaultCaps())
	if err != nil {
		return runtime.Null(), err
	}
	tree, err := decodeYamlCaps(fn, args[0].Str(), caps)
	if err != nil {
		return runtime.Null(), err
	}
	return lib.Wrap(tree), nil
}
