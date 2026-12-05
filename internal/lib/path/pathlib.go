// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package pathlib implements Jennifer's `path` library: OS-aware filesystem path
// manipulation (base / dir / join / ext / clean / ...), the string-only
// counterpart to what `fs` does for I/O. Every function is a pure string
// transform over Go's `path/filepath` - no call touches the disk, so unlike
// `fs` / `net` the library needs no build-tag split and is TinyGo-clean. Paths
// use the host separator (`/` on Linux, `\` on Windows), so a program that
// builds paths with `path.join` stays portable instead of hardcoding `/`.
//
// Note: `path.base` is path logic, not sanitization - on Linux it does not strip
// a `\` (a legal Unix filename byte), so it is not a safe way to neutralize an
// untrusted filename.
package pathlib

import (
	"fmt"
	"path/filepath"
	"strings"

	"jennifer-lang.dev/jennifer/internal/parser"
	"jennifer-lang.dev/jennifer/internal/runtime"
)

// LibraryName is the Jennifer name programs `use` to enable these functions.
const LibraryName = "path"

// Value type-alias keeps signatures short.
type Value = runtime.Value

// Install registers the path library functions on an interpreter. Namespaced:
// every name lives behind the `path.` prefix.
func Install(in runtime.Registry) {
	in.RegisterNamespaced(LibraryName, "base", baseFn)
	in.RegisterNamespaced(LibraryName, "dir", dirFn)
	in.RegisterNamespaced(LibraryName, "ext", extFn)
	in.RegisterNamespaced(LibraryName, "stem", stemFn)
	in.RegisterNamespaced(LibraryName, "join", joinFn)
	in.RegisterNamespaced(LibraryName, "clean", cleanFn)
	in.RegisterNamespaced(LibraryName, "isAbs", isAbsFn)
	in.RegisterNamespacedOwned(LibraryName, "split", splitFn)
}

// one reads the single string argument of a one-arg path function.
func one(name string, args []Value) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("path.%s expects 1 argument (path), got %d", name, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return "", fmt.Errorf("path.%s: path must be string, got %s", name, args[0].Kind)
	}
	return args[0].Str(), nil
}

// baseFn: path.base(p) - the last element of p (filepath.Base).
func baseFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("base", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(filepath.Base(p)), nil
}

// dirFn: path.dir(p) - all but the last element of p, cleaned (filepath.Dir).
func dirFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("dir", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(filepath.Dir(p)), nil
}

// extFn: path.ext(p) - the file extension incl. the leading dot, or "".
func extFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("ext", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(filepath.Ext(p)), nil
}

// stemFn: path.stem(p) - the base name of p without its extension.
func stemFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("stem", args)
	if err != nil {
		return runtime.Null(), err
	}
	b := filepath.Base(p)
	return runtime.StringVal(strings.TrimSuffix(b, filepath.Ext(b))), nil
}

// cleanFn: path.clean(p) - the shortest equivalent path (filepath.Clean).
func cleanFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("clean", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.StringVal(filepath.Clean(p)), nil
}

// isAbsFn: path.isAbs(p) - whether p is an absolute path (filepath.IsAbs).
func isAbsFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("isAbs", args)
	if err != nil {
		return runtime.Null(), err
	}
	return runtime.BoolVal(filepath.IsAbs(p)), nil
}

// joinFn: path.join(a, b, ...) - join any number of elements into one path,
// cleaned; empty elements are dropped (filepath.Join). At least one argument.
func joinFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	if len(args) < 1 {
		return runtime.Null(), fmt.Errorf("path.join expects at least 1 argument, got 0")
	}
	parts := make([]string, len(args))
	for i, a := range args {
		if a.Kind != runtime.KindString {
			return runtime.Null(), fmt.Errorf("path.join: argument %d must be string, got %s", i+1, a.Kind)
		}
		parts[i] = a.Str()
	}
	return runtime.StringVal(filepath.Join(parts...)), nil
}

// splitFn: path.split(p) - [dir, file], where dir keeps its trailing separator
// (filepath.Split): dir + file == p.
func splitFn(_ runtime.BuiltinCtx, args []Value) (Value, error) {
	p, err := one("split", args)
	if err != nil {
		return runtime.Null(), err
	}
	dir, file := filepath.Split(p)
	out := []Value{runtime.StringVal(dir), runtime.StringVal(file)}
	return runtime.ListVal(parser.PrimitiveType(parser.TypeString), out), nil
}
